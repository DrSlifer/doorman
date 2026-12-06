package server

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"doorman/internal/store"
)

type fixture struct {
	srv      *Server
	st       *store.Store
	gate     http.Handler
	admin    http.Handler
	upstream *httptest.Server
	lastReq  *http.Request
	logs     *bytes.Buffer
}

func newFixture(t *testing.T, bypass ...string) *fixture {
	t.Helper()
	f := &fixture{logs: &bytes.Buffer{}}
	f.upstream = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.lastReq = r
		if r.URL.Path == "/slow" {
			<-r.Context().Done() // never answers; the client gives up first
			return
		}
		w.Write([]byte("UPSTREAM " + r.URL.Path))
	}))
	t.Cleanup(f.upstream.Close)

	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	hash, _ := bcrypt.GenerateFromPassword([]byte("hunter2"), bcrypt.MinCost)
	up, _ := url.Parse(f.upstream.URL)
	srv, err := New(context.Background(), Config{
		Upstream:     up,
		UploadsDir:   filepath.Join(dir, "uploads"),
		BypassPaths:  bypass,
		PasswordHash: hash,
		Logger:       slog.New(slog.NewTextHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	}, st)
	if err != nil {
		t.Fatal(err)
	}
	f.srv, f.st, f.gate, f.admin = srv, st, srv.GateHandler(), srv.AdminHandler()
	return f
}

func (f *fixture) publish(t *testing.T, title string) *store.Announcement {
	t.Helper()
	a := &store.Announcement{Title: title, Body: "Body of " + title, Label: store.LabelImportant, Published: true}
	if err := f.st.CreateAnnouncement(context.Background(), a, time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	return a
}

func navigate(path string) *http.Request {
	r := httptest.NewRequest("GET", path, nil)
	r.Header.Set("Sec-Fetch-Mode", "navigate")
	r.Header.Set("Sec-Fetch-Dest", "document")
	r.Header.Set("Accept", "text/html,application/xhtml+xml")
	return r
}

func serve(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestIsNavigation(t *testing.T) {
	cases := []struct {
		name    string
		method  string
		headers map[string]string
		want    bool
	}{
		{"browser page load", "GET", map[string]string{"Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}, true},
		{"fetch API call", "GET", map[string]string{"Sec-Fetch-Mode": "cors", "Sec-Fetch-Dest": "empty", "Accept": "application/json"}, false},
		{"iframe", "GET", map[string]string{"Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "iframe"}, false},
		{"image", "GET", map[string]string{"Sec-Fetch-Mode": "no-cors", "Sec-Fetch-Dest": "image"}, false},
		{"old browser page", "GET", map[string]string{"Accept": "text/html,*/*"}, true},
		{"mobile app with API key", "GET", map[string]string{"Accept": "application/json", "X-Api-Key": "k"}, false},
		{"curl", "GET", map[string]string{"Accept": "*/*"}, false},
		{"form post", "POST", map[string]string{"Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}, false},
		{"websocket", "GET", map[string]string{"Upgrade": "websocket", "Accept": "text/html"}, false},
	}
	for _, c := range cases {
		r := httptest.NewRequest(c.method, "/", nil)
		for k, v := range c.headers {
			r.Header.Set(k, v)
		}
		if got := isNavigation(r); got != c.want {
			t.Errorf("%s: isNavigation = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestSafeNext(t *testing.T) {
	cases := map[string]string{
		"/movie/603?x=1":       "/movie/603?x=1",
		"":                     "/",
		"https://evil.example": "/",
		"//evil.example":       "/",
		"/\\evil.example":      "/",
		"/__doorman/ack":       "/",
		"/ok\r\nSet-Cookie: x": "/",
		"/\t/evil.example":     "/", // browsers drop the tab: "//evil.example"
		"/\x7f":                "/",
		"/search?q=a b":        "/search?q=a b",
	}
	for in, want := range cases {
		if got := safeNext(in); got != want {
			t.Errorf("safeNext(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPassThroughWithNoAnnouncements(t *testing.T) {
	f := newFixture(t)
	w := serve(f.gate, navigate("/discover"))
	if w.Body.String() != "UPSTREAM /discover" {
		t.Fatalf("got %q", w.Body.String())
	}
}

func TestGateFlow(t *testing.T) {
	f := newFixture(t)
	a := f.publish(t, "Server maintenance Friday")

	// A page load shows the gate instead of the app.
	w := serve(f.gate, navigate("/movie/603?lang=en"))
	if !strings.Contains(w.Body.String(), "Server maintenance Friday") {
		t.Fatalf("expected gate page, got %q", w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("gate page must not be cached")
	}
	if !strings.Contains(w.Body.String(), `value="/movie/603?lang=en"`) {
		t.Errorf("gate should carry the original URL in the form")
	}

	// API calls and assets still reach the app.
	api := httptest.NewRequest("GET", "/api/v1/status", nil)
	api.Header.Set("Sec-Fetch-Mode", "cors")
	if body := serve(f.gate, api).Body.String(); body != "UPSTREAM /api/v1/status" {
		t.Fatalf("API call was not proxied: %q", body)
	}

	// Clicking OK sets the visitor cookie and redirects to the original URL.
	form := url.Values{"ack": {itoa(a.ID) + ":" + itoa(a.Revision)}, "next": {"/movie/603?lang=en"}}
	req := httptest.NewRequest("POST", "/__doorman/ack", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Forwarded-Proto", "https")
	w = serve(f.gate, req)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/movie/603?lang=en" {
		t.Fatalf("ack response = %d %q", w.Code, w.Header().Get("Location"))
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != visitorCookie || !cookies[0].Secure || !cookies[0].HttpOnly {
		t.Fatalf("unexpected cookies %+v", cookies)
	}

	// With the cookie, page loads go straight to the app.
	r := navigate("/movie/603")
	r.AddCookie(cookies[0])
	if body := serve(f.gate, r).Body.String(); body != "UPSTREAM /movie/603" {
		t.Fatalf("acknowledged visitor was gated again: %q", body)
	}

	// A new announcement gates them again, showing only the new one.
	f.publish(t, "New 4K library")
	r = navigate("/")
	r.AddCookie(cookies[0])
	body := serve(f.gate, r).Body.String()
	if !strings.Contains(body, "New 4K library") || strings.Contains(body, "Server maintenance Friday") {
		t.Fatalf("expected only the new announcement, got %q", body)
	}
}

func TestBypassPaths(t *testing.T) {
	f := newFixture(t, "/login", "/setup/")
	f.publish(t, "Hello")
	for path, gated := range map[string]bool{"/login": false, "/login/plex": false, "/setup": false, "/loginx": true, "/": true} {
		body := serve(f.gate, navigate(path)).Body.String()
		if got := !strings.HasPrefix(body, "UPSTREAM"); got != gated {
			t.Errorf("%s: gated = %v, want %v", path, got, gated)
		}
	}
}

func TestProxyHeaders(t *testing.T) {
	f := newFixture(t)
	r := httptest.NewRequest("GET", "http://requests.example.com/api/v1/x", nil)
	r.RemoteAddr = "172.18.0.5:5000"
	r.Header.Set("X-Forwarded-For", "203.0.113.9")
	r.Header.Set("X-Forwarded-Proto", "https")
	serve(f.gate, r)
	got := f.lastReq
	if got.Host != "requests.example.com" {
		t.Errorf("Host = %q, want original host", got.Host)
	}
	if v := got.Header.Get("X-Forwarded-For"); v != "203.0.113.9, 172.18.0.5" {
		t.Errorf("X-Forwarded-For = %q", v)
	}
	if v := got.Header.Get("X-Forwarded-Proto"); v != "https" {
		t.Errorf("X-Forwarded-Proto = %q", v)
	}
}

func TestUpstreamDown(t *testing.T) {
	f := newFixture(t)
	f.upstream.Close()
	w := serve(f.gate, navigate("/"))
	if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "not responding") {
		t.Fatalf("got %d %q", w.Code, w.Body.String())
	}
}

func TestAdminRequiresLogin(t *testing.T) {
	f := newFixture(t)
	w := serve(f.admin, httptest.NewRequest("GET", "/", nil))
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/login" {
		t.Fatalf("unauthenticated admin = %d %q", w.Code, w.Header().Get("Location"))
	}

	login := func(pw string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/login", strings.NewReader("password="+pw))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return serve(f.admin, r)
	}
	if w := login("hunter2"); w.Code != http.StatusSeeOther {
		t.Fatalf("login failed: %d", w.Code)
	} else {
		r := httptest.NewRequest("GET", "/", nil)
		r.AddCookie(w.Result().Cookies()[0])
		if w := serve(f.admin, r); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Announcements") {
			t.Fatalf("admin list after login = %d", w.Code)
		}
	}
}

func TestAdminBlocksCrossOriginPost(t *testing.T) {
	f := newFixture(t)
	r := httptest.NewRequest("POST", "http://nas:8081/acks/reset", nil)
	r.Header.Set("Origin", "http://nas:8080") // the gate port is a different origin
	if w := serve(f.admin, r); w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin post = %d, want 403", w.Code)
	}
}

func pngBytes(t *testing.T) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSaveUpload(t *testing.T) {
	dir := t.TempDir()
	name, err := saveUpload(dir, bytes.NewReader(pngBytes(t)))
	if err != nil || !uploadNameRe.MatchString(name) || !strings.HasSuffix(name, ".png") {
		t.Fatalf("png upload: %q %v", name, err)
	}
	svg := `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`
	if _, err := saveUpload(dir, strings.NewReader(svg)); err != errBadImage {
		t.Fatalf("svg upload err = %v, want errBadImage", err)
	}
	if _, err := saveUpload(dir, strings.NewReader("")); err != errBadImage {
		t.Fatalf("empty upload err = %v, want errBadImage", err)
	}
	big := append(pngBytes(t), make([]byte, maxUploadBytes)...)
	if _, err := saveUpload(dir, bytes.NewReader(big)); err != errTooLarge {
		t.Fatalf("big upload err = %v, want errTooLarge", err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("rejected uploads left files behind: %d entries", len(entries))
	}
}

func TestReleaseUploadsKeepsSharedImages(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	name, err := saveUpload(f.srv.cfg.UploadsDir, bytes.NewReader(pngBytes(t)))
	if err != nil {
		t.Fatal(err)
	}
	ref := "![](" + PathPrefix + "/uploads/" + name + ")"
	a := &store.Announcement{Title: "a", Body: ref, Label: store.LabelInfo}
	b := &store.Announcement{Title: "b", Body: ref, Label: store.LabelInfo}
	f.st.CreateAnnouncement(ctx, a, time.Now())
	f.st.CreateAnnouncement(ctx, b, time.Now())
	path := filepath.Join(f.srv.cfg.UploadsDir, name)

	f.st.DeleteAnnouncement(ctx, a.ID)
	f.srv.releaseUploads(ctx, a.Body)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("image still used by b was deleted")
	}
	f.st.DeleteAnnouncement(ctx, b.ID)
	f.srv.releaseUploads(ctx, b.Body)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("unused image was kept")
	}
}

func TestMarkdownStripsHTML(t *testing.T) {
	out := string(renderMarkdown("Hi <script>alert(1)</script> [x](javascript:alert(1)) [ok](https://example.com)"))
	if strings.Contains(out, "<script") || strings.Contains(out, "javascript:") {
		t.Fatalf("unsafe output: %s", out)
	}
	if !strings.Contains(out, `target="_blank"`) {
		t.Fatalf("links should open in a new tab: %s", out)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func postAck(f *fixture, form url.Values, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/__doorman/ack", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	return serve(f.gate, req)
}

func TestRequireConfirmation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	plain := f.publish(t, "New 4K library")
	strict := &store.Announcement{Title: "Rules changed", Body: "Read this", Label: store.LabelUrgent, Published: true, RequireConfirm: true}
	if err := f.st.CreateAnnouncement(ctx, strict, time.Now()); err != nil {
		t.Fatal(err)
	}
	acks := []string{itoa(plain.ID) + ":1", itoa(strict.ID) + ":1"}

	body := serve(f.gate, navigate("/")).Body.String()
	if strings.Count(body, `class="req"`) != 1 || !strings.Contains(body, "I&#39;ve read this") {
		t.Fatalf("expected one confirmation checkbox, got %s", body)
	}

	// Submitting without ticking the box records nothing and re-shows the gate.
	w := postAck(f, url.Values{"ack": acks, "next": {"/movie/1"}})
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "Please confirm") {
		t.Fatalf("unconfirmed submit = %d", w.Code)
	}
	if len(w.Result().Cookies()) != 0 {
		t.Fatalf("unconfirmed submit should not set a cookie")
	}
	if !strings.Contains(w.Body.String(), `value="/movie/1"`) {
		t.Fatalf("re-shown gate lost the original URL")
	}
	if counts, _ := f.st.AckCounts(ctx); counts[plain.ID] != 0 || counts[strict.ID] != 0 {
		t.Fatalf("acks recorded despite missing confirmation: %v", counts)
	}

	// Ticking it lets the visitor through.
	w = postAck(f, url.Values{"ack": acks, "confirm": {itoa(strict.ID)}, "next": {"/movie/1"}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/movie/1" {
		t.Fatalf("confirmed submit = %d %q", w.Code, w.Header().Get("Location"))
	}
	r := navigate("/")
	r.AddCookie(w.Result().Cookies()[0])
	if got := serve(f.gate, r).Body.String(); got != "UPSTREAM /" {
		t.Fatalf("confirmed visitor still gated: %q", got)
	}
}

func TestCancelledRequestIsNotAWarning(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	r := httptest.NewRequest("GET", "/slow", nil).WithContext(ctx)
	go func() { time.Sleep(50 * time.Millisecond); cancel() }()
	w := serve(f.gate, r)

	logs := f.logs.String()
	if strings.Contains(logs, "level=WARN") {
		t.Fatalf("cancelled request logged as warning:\n%s", logs)
	}
	if !strings.Contains(logs, "client cancelled request") {
		t.Fatalf("expected a debug line for the cancelled request:\n%s", logs)
	}
	if w.Code == http.StatusBadGateway {
		t.Fatalf("cancelled request should not produce a 502")
	}
}

func TestUpstreamDownIsAWarning(t *testing.T) {
	f := newFixture(t)
	f.upstream.Close()
	serve(f.gate, httptest.NewRequest("GET", "/api/x", nil))
	if !strings.Contains(f.logs.String(), "level=WARN") {
		t.Fatalf("real upstream failure should be a warning:\n%s", f.logs.String())
	}
}
