package server

import (
	"context"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"doorman/internal/store"
)

func postAckRaw(t *testing.T, f *fixture, form string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("POST", "/__doorman/ack", strings.NewReader(form))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	return serve(f.gate, r)
}

func TestAckRejectsOtherSites(t *testing.T) {
	f := newFixture(t)
	a := f.publish(t, "x")
	form := "ack=" + strconv.FormatInt(a.ID, 10) + ":1&next=/"

	cases := []struct {
		name    string
		headers map[string]string
		want    int
	}{
		{"form on the gate page", map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "http://example.com"}, 303},
		{"other site", map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://attacker.example"}, 403},
		{"other subdomain", map[string]string{"Sec-Fetch-Site": "same-site", "Origin": "https://evil.example.com"}, 403},
		{"old browser, other site", map[string]string{"Origin": "https://attacker.example"}, 403},
		{"old browser, same site", map[string]string{"Origin": "http://example.com"}, 303},
		// nginx's default config sends the upstream's name as Host; the browser
		// still reports same-origin, so the click must work.
		{"proxy rewrote Host", map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "https://requests.example.com"}, 303},
		{"old browser, proxy rewrote Host", map[string]string{"Origin": "https://requests.example.com", "X-Forwarded-Host": "requests.example.com"}, 303},
	}
	for _, c := range cases {
		if w := postAckRaw(t, f, form, c.headers); w.Code != c.want {
			t.Errorf("%s: status %d, want %d", c.name, w.Code, c.want)
		}
	}
}

func TestAckRedirectStaysOnSite(t *testing.T) {
	f := newFixture(t)
	w := postAckRaw(t, f, "next=%2F%09%2Fevil.example", map[string]string{"Sec-Fetch-Site": "same-origin"})
	if loc := w.Header().Get("Location"); loc != "/" {
		t.Fatalf("Location = %q, want /", loc)
	}
}

func TestAckIgnoresAnnouncementsThatAreNotLive(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	draft := &store.Announcement{Title: "draft", Body: "b", Label: store.LabelInfo}
	if err := f.st.CreateAnnouncement(ctx, draft, time.Now()); err != nil {
		t.Fatal(err)
	}
	id := strconv.FormatInt(draft.ID, 10)
	for range 5 {
		postAckRaw(t, f, "ack="+id+":1&ack=999:1", map[string]string{"Sec-Fetch-Site": "same-origin"})
	}
	counts, err := f.st.AckCounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if counts[draft.ID] != 0 {
		t.Fatalf("draft has %d acknowledgements, want 0", counts[draft.ID])
	}
}

func TestAckRejectsHugeForms(t *testing.T) {
	f := newFixture(t)
	big := "next=/&pad=" + strings.Repeat("a", maxAckBytes)
	if w := postAckRaw(t, f, big, map[string]string{"Sec-Fetch-Site": "same-origin"}); w.Code != 400 {
		t.Fatalf("status %d, want 400", w.Code)
	}
}

func TestDoormanCookiesNotSentUpstream(t *testing.T) {
	f := newFixture(t)
	r := httptest.NewRequest("GET", "/api/v1/status", nil)
	r.Header.Set("Cookie", "connect.sid=abc; doorman_admin=123.def; theme=dark; doorman_vid=0123456789abcdef0123456789abcdef")
	serve(f.gate, r)
	if got := f.lastReq.Header.Get("Cookie"); got != "connect.sid=abc; theme=dark" {
		t.Fatalf("upstream got Cookie %q", got)
	}

	r = httptest.NewRequest("GET", "/api/v1/status", nil)
	r.Header.Set("Cookie", "doorman_vid=0123456789abcdef0123456789abcdef")
	serve(f.gate, r)
	if got, ok := f.lastReq.Header["Cookie"]; ok {
		t.Fatalf("upstream got Cookie %q, want none", got)
	}
}
