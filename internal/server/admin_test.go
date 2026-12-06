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
	want := `data-confirm="Delete &#34;Plex &#34;maintenance&#34; &lt;Saturday&gt;&#34;? This can&#39;t be undone."`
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

func TestAdminPagesUseSelectedTheme(t *testing.T) {
	f := newFixture(t)
	r := httptest.NewRequest("POST", "/login", strings.NewReader("password=hunter2"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	cookie := serve(f.admin, r).Result().Cookies()[0]

	get := func(path string) string {
		req := httptest.NewRequest("GET", path, nil)
		req.AddCookie(cookie)
		return serve(f.admin, req).Body.String()
	}
	if body := get("/"); !strings.Contains(body, "color-scheme:dark;") || !strings.Contains(body, "--bg:#0b0f1a;") {
		t.Fatal("admin does not use the default Midnight theme")
	}

	save := httptest.NewRequest("POST", "/settings", strings.NewReader("theme=paper&heading=Hi&button_label=OK"))
	save.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	save.AddCookie(cookie)
	if w := serve(f.admin, save); w.Code != 303 {
		t.Fatalf("save settings = %d", w.Code)
	}

	paper := "color-scheme:light;"
	for _, path := range []string{"/", "/settings", "/announcements/new"} {
		if body := get(path); !strings.Contains(body, paper) || !strings.Contains(body, "--bg:#f4efe6;") {
			t.Fatalf("%s does not use the Paper theme", path)
		}
	}
	// The login page, seen while logged out.
	if body := serve(f.admin, httptest.NewRequest("GET", "/login", nil)).Body.String(); !strings.Contains(body, paper) {
		t.Fatal("login page does not use the Paper theme")
	}
}

func TestDeleteConfirmationMatchesEverywhere(t *testing.T) {
	f := newFixture(t)
	a := f.publish(t, "Plex maintenance")
	r := httptest.NewRequest("POST", "/login", strings.NewReader("password=hunter2"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	cookie := serve(f.admin, r).Result().Cookies()[0]
	id := strconv.FormatInt(a.ID, 10)
	want := `data-confirm="Delete &#34;Plex maintenance&#34;? This can&#39;t be undone."`

	get := func(path string) string {
		req := httptest.NewRequest("GET", path, nil)
		req.AddCookie(cookie)
		return serve(f.admin, req).Body.String()
	}
	if !strings.Contains(get("/"), want) {
		t.Fatal("dashboard delete confirmation differs")
	}
	if !strings.Contains(get("/announcements/"+id+"/edit"), want) {
		t.Fatal("edit page delete confirmation differs")
	}

	// A failed save re-shows the form with the unsaved (empty) title, but the
	// confirmation still names the announcement as stored.
	save := httptest.NewRequest("POST", "/announcements/"+id, strings.NewReader("title=&body=x&label=info"))
	save.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	save.AddCookie(cookie)
	w := serve(f.admin, save)
	if w.Code != 422 || !strings.Contains(w.Body.String(), want) {
		t.Fatalf("after failed save: %d, confirmation differs", w.Code)
	}
}
