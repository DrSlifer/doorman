package server

import (
	"context"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func TestNewFormHasRequireConfirm(t *testing.T) {
	f := newFixture(t)
	r := httptest.NewRequest("POST", "/login", strings.NewReader("password=hunter2"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	cookie := serve(f.admin, r).Result().Cookies()[0]

	for _, path := range []string{"/announcements/new"} {
		req := httptest.NewRequest("GET", path, nil)
		req.AddCookie(cookie)
		body := serve(f.admin, req).Body.String()
		if !strings.Contains(body, `name="require_confirm"`) {
			t.Fatalf("%s is missing the Require confirmation checkbox", path)
		}
		if strings.Contains(body, `name="reack"`) {
			t.Fatalf("%s should not show Require re-acknowledgement", path)
		}
	}
}

func TestListHasDeleteButtons(t *testing.T) {
	f := newFixture(t)
	a := f.publish(t, `Plex "maintenance" <Saturday>`)
	r := httptest.NewRequest("POST", "/login", strings.NewReader("password=hunter2"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	cookie := serve(f.admin, r).Result().Cookies()[0]

	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(cookie)
	body := serve(f.admin, req).Body.String()
	action := `action="/announcements/` + strconv.FormatInt(a.ID, 10) + `/delete"`
	if !strings.Contains(body, action) {
		t.Fatalf("list has no delete form for the announcement:\n%s", body)
	}
	// The title is escaped inside the attribute, so quotes can't break out of it.
	want := `data-confirm="Delete &#34;Plex &#34;maintenance&#34; &lt;Saturday&gt;&#34;? This can't be undone."`
	if !strings.Contains(body, want) {
		t.Fatalf("confirm message not found, want %s in:\n%s", want, body)
	}

	del := httptest.NewRequest("POST", "/announcements/"+strconv.FormatInt(a.ID, 10)+"/delete", nil)
	del.AddCookie(cookie)
	w := serve(f.admin, del)
	if w.Code != 303 || w.Header().Get("Location") != "/?flash=deleted" {
		t.Fatalf("delete = %d %q", w.Code, w.Header().Get("Location"))
	}
	if _, err := f.st.GetAnnouncement(context.Background(), a.ID); err == nil {
		t.Fatal("announcement still exists after delete")
	}
}
