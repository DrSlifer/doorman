// Package server implements doorman's two HTTP handlers: the public gate
// (a reverse proxy that shows announcements) and the admin UI.
package server

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"doorman/internal/store"
)

//go:embed web
var webFS embed.FS

// PathPrefix is reserved on the gate port for doorman's own routes.
const PathPrefix = "/__doorman"

// Config is everything the server needs from the environment.
type Config struct {
	Upstream     *url.URL
	UploadsDir   string
	BypassPaths  []string
	PasswordHash []byte // bcrypt hash of the admin password
	Logger       *slog.Logger
}

// Server holds shared state for both handlers.
type Server struct {
	cfg       Config
	store     *store.Store
	log       *slog.Logger
	now       func() time.Time
	secret    []byte
	templates map[string]*template.Template
	static    http.Handler
	loginMu   sync.Mutex // serialises password checks
}

// New builds a Server. The store must already be open.
func New(ctx context.Context, cfg Config, st *store.Store) (*Server, error) {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if err := os.MkdirAll(cfg.UploadsDir, 0o755); err != nil {
		return nil, fmt.Errorf("create uploads dir: %w", err)
	}
	secret, err := sessionSecret(ctx, st)
	if err != nil {
		return nil, err
	}
	staticFS, _ := fs.Sub(webFS, "web/static")
	s := &Server{
		cfg:    cfg,
		store:  st,
		log:    cfg.Logger,
		now:    time.Now,
		secret: secret,
		static: http.StripPrefix(PathPrefix+"/static/", http.FileServerFS(staticFS)),
	}
	s.templates, err = parseTemplates(template.FuncMap{
		"themeCSS": func() template.CSS { return s.currentTheme().CSS() },
	})
	if err != nil {
		return nil, err
	}
	return s, nil
}

// currentTheme is the theme picked in Settings, or the default if the
// database can't be read, so pages always render with a full palette.
func (s *Server) currentTheme() Theme {
	id, err := s.store.Setting(context.Background(), "theme", defaultSettings.Theme)
	t, ok := themes[id]
	if err != nil || !ok {
		return themes[defaultSettings.Theme]
	}
	return t
}

// sessionSecret loads the HMAC key for admin sessions, creating it on first run.
func sessionSecret(ctx context.Context, st *store.Store) ([]byte, error) {
	v, err := st.Setting(ctx, "session_secret", "")
	if err != nil {
		return nil, err
	}
	if v == "" {
		v = randomHex(32)
		if err := st.SetSetting(ctx, "session_secret", v); err != nil {
			return nil, err
		}
	}
	return hex.DecodeString(v)
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

var templateFuncs = template.FuncMap{
	"fmtDate": func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return t.Local().Format("Jan 2, 2006 15:04")
	},
	"fmtInput": func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return t.Local().Format(inputTimeLayout)
	},
	"labelText":     labelText,
	"deleteConfirm": deleteConfirm,
}

// deleteConfirm is the confirmation shown before deleting an announcement,
// shared by the dashboard's x button and the edit page so they always match.
func deleteConfirm(title string) string {
	return `Delete "` + title + `"? This can't be undone.`
}

// adminPages are rendered inside layout.html; the others stand alone.
var adminPages = []string{"list.html", "edit.html", "settings.html"}
var standalonePages = []string{"gate.html", "login.html", "error.html"}

func parseTemplates(extra template.FuncMap) (map[string]*template.Template, error) {
	funcs := template.FuncMap{}
	for k, v := range templateFuncs {
		funcs[k] = v
	}
	for k, v := range extra {
		funcs[k] = v
	}
	out := map[string]*template.Template{}
	for _, p := range adminPages {
		t, err := template.New(p).Funcs(funcs).ParseFS(webFS, "web/templates/layout.html", "web/templates/"+p)
		if err != nil {
			return nil, err
		}
		out[p] = t
	}
	for _, p := range standalonePages {
		t, err := template.New(p).Funcs(funcs).ParseFS(webFS, "web/templates/"+p)
		if err != nil {
			return nil, err
		}
		out[p] = t
	}
	return out, nil
}

func (s *Server) render(w http.ResponseWriter, status int, page string, data any) {
	t := s.templates[page]
	name := page
	for _, p := range adminPages {
		if p == page {
			name = "layout"
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := t.ExecuteTemplate(w, name, data); err != nil {
		s.log.Error("render template", "page", page, "err", err)
	}
}

func (s *Server) serverError(w http.ResponseWriter, err error) {
	s.log.Error("internal error", "err", err)
	s.render(w, http.StatusInternalServerError, "error.html", map[string]any{
		"Title":   "Something went wrong",
		"Message": "Doorman hit an internal error. Check the container logs.",
	})
}

// Settings are the admin-editable page options.
type Settings struct {
	Heading      string
	Subheading   string
	ButtonLabel  string
	ConfirmLabel string
	Theme        string
}

var defaultSettings = Settings{
	Heading:      "Announcements",
	Subheading:   "Please read before continuing",
	ButtonLabel:  "Got it",
	ConfirmLabel: "I've read this",
	Theme:        "midnight",
}

func (s *Server) loadSettings(ctx context.Context) (Settings, error) {
	var out Settings
	var err error
	get := func(key, def string) string {
		if err != nil {
			return def
		}
		var v string
		v, err = s.store.Setting(ctx, key, def)
		return v
	}
	out.Heading = get("heading", defaultSettings.Heading)
	out.Subheading = get("subheading", defaultSettings.Subheading)
	out.ButtonLabel = get("button_label", defaultSettings.ButtonLabel)
	out.ConfirmLabel = get("confirm_label", defaultSettings.ConfirmLabel)
	out.Theme = get("theme", defaultSettings.Theme)
	if _, ok := themes[out.Theme]; !ok {
		out.Theme = defaultSettings.Theme
	}
	return out, err
}

func (s *Server) saveSettings(ctx context.Context, v Settings) error {
	for k, val := range map[string]string{
		"heading":       v.Heading,
		"subheading":    v.Subheading,
		"button_label":  v.ButtonLabel,
		"confirm_label": v.ConfirmLabel,
		"theme":         v.Theme,
	} {
		if err := s.store.SetSetting(ctx, k, val); err != nil {
			return err
		}
	}
	return nil
}

// isHTTPS reports whether the client connected over HTTPS, directly or via a
// reverse proxy that set X-Forwarded-Proto.
func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

func uploadPath(dir, name string) string { return filepath.Join(dir, name) }

// RandomPassword returns a 20-character password from an unambiguous alphabet.
func RandomPassword() string {
	const alphabet = "abcdefghjkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}
