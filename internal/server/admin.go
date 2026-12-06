package server

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"doorman/internal/store"
)

const inputTimeLayout = "2006-01-02T15:04" // <input type="datetime-local">

// AdminHandler returns the admin UI handler, meant for a port that is not
// exposed publicly.
func (s *Server) AdminHandler() http.Handler {
	auth := http.NewServeMux()
	auth.HandleFunc("GET /{$}", s.handleList)
	auth.HandleFunc("GET /announcements/new", s.handleNew)
	auth.HandleFunc("POST /announcements", s.handleCreate)
	auth.HandleFunc("GET /announcements/{id}/edit", s.handleEdit)
	auth.HandleFunc("POST /announcements/{id}", s.handleUpdate)
	auth.HandleFunc("POST /announcements/{id}/delete", s.handleDelete)
	auth.HandleFunc("POST /render", s.handleRenderPreview)
	auth.HandleFunc("POST /uploads", s.handleUploadCreate)
	auth.HandleFunc("GET /preview", s.handlePreview)
	auth.HandleFunc("GET /settings", s.handleSettingsForm)
	auth.HandleFunc("POST /settings", s.handleSettingsSave)
	auth.HandleFunc("POST /acks/reset", s.handleResetAcks)
	auth.HandleFunc("POST /logout", s.handleLogout)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /login", s.handleLoginForm)
	mux.HandleFunc("POST /login", s.handleLogin)
	mux.HandleFunc("GET "+PathPrefix+"/healthz", s.handleHealthz)
	mux.Handle("GET "+PathPrefix+"/static/", s.static)
	mux.Handle("GET "+PathPrefix+"/uploads/{name}", s.requireAuth(http.HandlerFunc(s.handleUpload)))
	mux.Handle("/", s.requireAuth(auth))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy",
			"default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' https: data: blob:; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		sameOrigin(mux).ServeHTTP(w, r)
	})
}

type listRow struct {
	A      *store.Announcement
	Status string
	Acks   int
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	anns, err := s.store.ListAnnouncements(r.Context())
	if err != nil {
		s.serverError(w, err)
		return
	}
	counts, err := s.store.AckCounts(r.Context())
	if err != nil {
		s.serverError(w, err)
		return
	}
	now := s.now()
	rows := make([]listRow, 0, len(anns))
	for _, a := range anns {
		rows = append(rows, listRow{A: a, Status: a.Status(now), Acks: counts[a.ID]})
	}
	s.render(w, http.StatusOK, "list.html", map[string]any{
		"Nav":   "list",
		"Rows":  rows,
		"Flash": r.URL.Query().Get("flash"),
	})
}

type editPage struct {
	Nav   string
	A     *store.Announcement
	IsNew bool
	Error string
	// SavedTitle is the title as stored, for the delete confirmation. After a
	// failed save, A holds the unsaved form values instead.
	SavedTitle string
	Reack      bool
	Labels     []string
}

func (s *Server) renderEdit(w http.ResponseWriter, status int, p editPage) {
	p.Nav = "list"
	p.Labels = []string{store.LabelInfo, store.LabelImportant, store.LabelUrgent}
	s.render(w, status, "edit.html", p)
}

func (s *Server) handleNew(w http.ResponseWriter, r *http.Request) {
	s.renderEdit(w, http.StatusOK, editPage{
		A:     &store.Announcement{Label: store.LabelInfo, Published: true},
		IsNew: true,
	})
}

// parseAnnouncementForm fills a from the posted form and validates it.
func parseAnnouncementForm(r *http.Request, a *store.Announcement) error {
	a.Title = strings.TrimSpace(r.PostFormValue("title"))
	a.Body = strings.ReplaceAll(r.PostFormValue("body"), "\r\n", "\n")
	a.Label = r.PostFormValue("label")
	a.Published = r.PostFormValue("published") == "on"
	a.RequireConfirm = r.PostFormValue("require_confirm") == "on"

	var err error
	if a.StartsAt, err = parseInputTime(r.PostFormValue("starts_at")); err != nil {
		return errors.New("start date is not a valid date")
	}
	if a.EndsAt, err = parseInputTime(r.PostFormValue("ends_at")); err != nil {
		return errors.New("end date is not a valid date")
	}
	switch {
	case a.Title == "":
		return errors.New("title is required")
	case len(a.Title) > 200:
		return errors.New("title is longer than 200 characters")
	case strings.TrimSpace(a.Body) == "":
		return errors.New("body is required")
	case !store.ValidLabel(a.Label):
		return errors.New("pick a label")
	case a.StartsAt != nil && a.EndsAt != nil && !a.EndsAt.After(*a.StartsAt):
		return errors.New("end date must be after the start date")
	}
	return nil
}

func parseInputTime(v string) (*time.Time, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil, nil
	}
	t, err := time.ParseInLocation(inputTimeLayout, v, time.Local)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func (s *Server) handleCreate(w http.ResponseWriter, r *http.Request) {
	a := &store.Announcement{}
	if err := parseAnnouncementForm(r, a); err != nil {
		s.renderEdit(w, http.StatusUnprocessableEntity, editPage{A: a, IsNew: true, Error: err.Error()})
		return
	}
	if err := s.store.CreateAnnouncement(r.Context(), a, s.now()); err != nil {
		s.serverError(w, err)
		return
	}
	s.log.Info("announcement created", "id", a.ID, "title", a.Title, "published", a.Published)
	http.Redirect(w, r, "/?flash=created", http.StatusSeeOther)
}

func (s *Server) loadForEdit(w http.ResponseWriter, r *http.Request) *store.Announcement {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}
	a, err := s.store.GetAnnouncement(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return nil
	}
	if err != nil {
		s.serverError(w, err)
		return nil
	}
	return a
}

func (s *Server) handleEdit(w http.ResponseWriter, r *http.Request) {
	if a := s.loadForEdit(w, r); a != nil {
		s.renderEdit(w, http.StatusOK, editPage{A: a, SavedTitle: a.Title})
	}
}

func (s *Server) handleUpdate(w http.ResponseWriter, r *http.Request) {
	a := s.loadForEdit(w, r)
	if a == nil {
		return
	}
	oldBody, savedTitle := a.Body, a.Title
	reack := r.PostFormValue("reack") == "on"
	if err := parseAnnouncementForm(r, a); err != nil {
		s.renderEdit(w, http.StatusUnprocessableEntity, editPage{A: a, Error: err.Error(), Reack: reack, SavedTitle: savedTitle})
		return
	}
	if err := s.store.UpdateAnnouncement(r.Context(), a, reack, s.now()); err != nil {
		s.serverError(w, err)
		return
	}
	s.releaseUploads(r.Context(), oldBody)
	s.log.Info("announcement updated", "id", a.ID, "title", a.Title, "reack", reack, "revision", a.Revision)
	http.Redirect(w, r, "/?flash=updated", http.StatusSeeOther)
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	a := s.loadForEdit(w, r)
	if a == nil {
		return
	}
	if err := s.store.DeleteAnnouncement(r.Context(), a.ID); err != nil {
		s.serverError(w, err)
		return
	}
	s.releaseUploads(r.Context(), a.Body)
	s.log.Info("announcement deleted", "id", a.ID, "title", a.Title)
	http.Redirect(w, r, "/?flash=deleted", http.StatusSeeOther)
}

// handleRenderPreview renders Markdown for the editor's live preview, using
// the same renderer as the gate page.
func (s *Server) handleRenderPreview(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write([]byte(renderMarkdown(r.PostFormValue("body"))))
}

// handlePreview shows the gate exactly as a first-time visitor sees it now.
func (s *Server) handlePreview(w http.ResponseWriter, r *http.Request) {
	anns, err := s.store.LiveAnnouncements(r.Context(), s.now())
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.renderGate(w, r, http.StatusOK, anns, "/", gateOptions{preview: true})
}

func (s *Server) handleSettingsForm(w http.ResponseWriter, r *http.Request) {
	settings, err := s.loadSettings(r.Context())
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, http.StatusOK, "settings.html", map[string]any{
		"Nav":      "settings",
		"Settings": settings,
		"Themes":   themeList(),
		"Saved":    r.URL.Query().Get("saved") != "",
	})
}

func (s *Server) handleSettingsSave(w http.ResponseWriter, r *http.Request) {
	v := Settings{
		Heading:      strings.TrimSpace(r.PostFormValue("heading")),
		Subheading:   strings.TrimSpace(r.PostFormValue("subheading")),
		ButtonLabel:  strings.TrimSpace(r.PostFormValue("button_label")),
		ConfirmLabel: strings.TrimSpace(r.PostFormValue("confirm_label")),
		Theme:        r.PostFormValue("theme"),
	}
	if v.Heading == "" {
		v.Heading = defaultSettings.Heading
	}
	if v.ButtonLabel == "" {
		v.ButtonLabel = defaultSettings.ButtonLabel
	}
	if v.ConfirmLabel == "" {
		v.ConfirmLabel = defaultSettings.ConfirmLabel
	}
	if _, ok := themes[v.Theme]; !ok {
		v.Theme = defaultSettings.Theme
	}
	if err := s.saveSettings(r.Context(), v); err != nil {
		s.serverError(w, err)
		return
	}
	s.log.Info("settings saved", "theme", v.Theme)
	http.Redirect(w, r, "/settings?saved=1", http.StatusSeeOther)
}

func (s *Server) handleResetAcks(w http.ResponseWriter, r *http.Request) {
	if err := s.store.ResetAcks(r.Context()); err != nil {
		s.serverError(w, err)
		return
	}
	s.log.Info("all acknowledgements reset")
	http.Redirect(w, r, "/?flash=reset", http.StatusSeeOther)
}
