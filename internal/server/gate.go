package server

import (
	"context"
	"html/template"
	"net"
	"net/http"
	"net/http/httputil"
	"regexp"
	"strconv"
	"strings"
	"time"

	"doorman/internal/store"
)

const (
	visitorCookie = "doorman_vid"
	// Browsers cap cookie lifetime at 400 days.
	visitorMaxAge = 400 * 24 * time.Hour
)

var visitorIDRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

// GateHandler returns the public handler: doorman's own routes under
// PathPrefix, the gate page for unacknowledged page loads, and a reverse
// proxy to the upstream app for everything else.
func (s *Server) GateHandler() http.Handler {
	proxy := s.newProxy()
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+PathPrefix+"/ack", s.handleAck)
	mux.HandleFunc("GET "+PathPrefix+"/healthz", s.handleHealthz)
	mux.HandleFunc("GET "+PathPrefix+"/uploads/{name}", s.handleUpload)
	mux.Handle("GET "+PathPrefix+"/static/", s.static)
	mux.HandleFunc(PathPrefix+"/", http.NotFound)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == PathPrefix || strings.HasPrefix(r.URL.Path, PathPrefix+"/") {
			mux.ServeHTTP(w, r)
			return
		}
		if isNavigation(r) && !s.bypassed(r.URL.Path) {
			pending, err := s.store.PendingAnnouncements(r.Context(), visitorID(r), s.now())
			if err != nil {
				// Fail open: a broken database must not lock users out of the app.
				s.log.Error("load pending announcements; passing request through", "err", err)
			} else if len(pending) > 0 {
				s.log.Debug("gating page load", "path", r.URL.Path, "pending", len(pending))
				s.renderGate(w, r, pending, r.URL.RequestURI(), false)
				return
			}
		}
		proxy.ServeHTTP(w, r)
	})
}

// isNavigation reports whether r is a top-level page load in a browser, as
// opposed to an API call, asset, websocket or app client.
func isNavigation(r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	if r.Header.Get("Upgrade") != "" {
		return false
	}
	if mode := r.Header.Get("Sec-Fetch-Mode"); mode != "" {
		dest := r.Header.Get("Sec-Fetch-Dest")
		return mode == "navigate" && (dest == "" || dest == "document")
	}
	// Older browsers without Fetch Metadata: fall back to the Accept header.
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

// bypassed reports whether path matches BYPASS_PATHS. An entry matches the
// exact path and anything below it ("/login" matches "/login/plex").
func (s *Server) bypassed(path string) bool {
	for _, p := range s.cfg.BypassPaths {
		p = strings.TrimSuffix(p, "/")
		if p == "" {
			continue
		}
		if path == p || strings.HasPrefix(path, p+"/") {
			return true
		}
	}
	return false
}

func visitorID(r *http.Request) string {
	c, err := r.Cookie(visitorCookie)
	if err != nil || !visitorIDRe.MatchString(c.Value) {
		return ""
	}
	return c.Value
}

type gateAnnouncement struct {
	ID        int64
	Revision  int64
	Title     string
	Label     string
	LabelText string
	Date      string
	HTML      template.HTML
}

type gatePage struct {
	Settings      Settings
	Theme         Theme
	Announcements []gateAnnouncement
	Next          string
	Preview       bool
}

func (s *Server) gateView(ctx context.Context, anns []*store.Announcement, next string, preview bool) (gatePage, error) {
	settings, err := s.loadSettings(ctx)
	if err != nil {
		return gatePage{}, err
	}
	page := gatePage{Settings: settings, Theme: themes[settings.Theme], Next: next, Preview: preview}
	for _, a := range anns {
		date := a.CreatedAt
		if a.StartsAt != nil {
			date = *a.StartsAt
		}
		page.Announcements = append(page.Announcements, gateAnnouncement{
			ID:        a.ID,
			Revision:  a.Revision,
			Title:     a.Title,
			Label:     a.Label,
			LabelText: labelText(a.Label),
			Date:      date.Local().Format("January 2, 2006"),
			HTML:      renderMarkdown(a.Body),
		})
	}
	return page, nil
}

func (s *Server) renderGate(w http.ResponseWriter, r *http.Request, anns []*store.Announcement, next string, preview bool) {
	page, err := s.gateView(r.Context(), anns, next, preview)
	if err != nil {
		s.serverError(w, err)
		return
	}
	w.Header().Set("Content-Security-Policy",
		"default-src 'none'; style-src 'self' 'unsafe-inline'; img-src 'self' https: data:; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "same-origin")
	s.render(w, http.StatusOK, "gate.html", page)
}

// handleAck records the acknowledgement and sends the visitor on to the page
// they originally asked for.
func (s *Server) handleAck(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	var acks []store.Ack
	for _, v := range r.PostForm["ack"] {
		idStr, revStr, ok := strings.Cut(v, ":")
		if !ok {
			continue
		}
		id, err1 := strconv.ParseInt(idStr, 10, 64)
		rev, err2 := strconv.ParseInt(revStr, 10, 64)
		if err1 != nil || err2 != nil || len(acks) >= 100 {
			continue
		}
		acks = append(acks, store.Ack{AnnouncementID: id, Revision: rev})
	}

	vid := visitorID(r)
	if vid == "" {
		vid = randomHex(16)
	}
	// Refresh the cookie on every ack so active visitors never hit the 400-day cap.
	http.SetCookie(w, &http.Cookie{
		Name:     visitorCookie,
		Value:    vid,
		Path:     "/",
		MaxAge:   int(visitorMaxAge.Seconds()),
		HttpOnly: true,
		Secure:   isHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})

	if err := s.store.Acknowledge(r.Context(), vid, acks, s.now()); err != nil {
		s.serverError(w, err)
		return
	}
	s.log.Info("announcements acknowledged", "visitor", vid[:8], "count", len(acks))
	http.Redirect(w, r, safeNext(r.PostForm.Get("next")), http.StatusSeeOther)
}

// safeNext keeps the post-ack redirect on this site.
func safeNext(next string) string {
	if next == "" || next[0] != '/' || strings.HasPrefix(next, "//") || strings.HasPrefix(next, "/\\") ||
		strings.ContainsAny(next, "\r\n") || strings.HasPrefix(next, PathPrefix) {
		return "/"
	}
	return next
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	if _, err := s.store.Setting(r.Context(), "session_secret", ""); err != nil {
		http.Error(w, "database unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Write([]byte("ok"))
}

func (s *Server) newProxy() *httputil.ReverseProxy {
	up := s.cfg.Upstream
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(up)
			// Behave like a transparent hop: keep the Host the browser used and
			// extend the X-Forwarded-* headers set by any proxy in front of us.
			pr.Out.Host = pr.In.Host
			clientIP, _, err := net.SplitHostPort(pr.In.RemoteAddr)
			if err != nil {
				clientIP = pr.In.RemoteAddr
			}
			if prior := pr.In.Header.Get("X-Forwarded-For"); prior != "" {
				pr.Out.Header.Set("X-Forwarded-For", prior+", "+clientIP)
			} else {
				pr.Out.Header.Set("X-Forwarded-For", clientIP)
			}
			if h := pr.In.Header.Get("X-Forwarded-Host"); h != "" {
				pr.Out.Header.Set("X-Forwarded-Host", h)
			} else {
				pr.Out.Header.Set("X-Forwarded-Host", pr.In.Host)
			}
			if p := pr.In.Header.Get("X-Forwarded-Proto"); p != "" {
				pr.Out.Header.Set("X-Forwarded-Proto", p)
			} else if pr.In.TLS != nil {
				pr.Out.Header.Set("X-Forwarded-Proto", "https")
			} else {
				pr.Out.Header.Set("X-Forwarded-Proto", "http")
			}
		},
		FlushInterval: -1, // stream responses (server-sent events, long polls) immediately
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			s.log.Warn("upstream request failed", "upstream", up.String(), "path", r.URL.Path, "err", err)
			if isNavigation(r) {
				s.render(w, http.StatusBadGateway, "error.html", map[string]any{
					"Title":   "The app is not responding",
					"Message": "Doorman couldn't reach the app it sits in front of. Try again in a minute.",
				})
				return
			}
			w.WriteHeader(http.StatusBadGateway)
		},
	}
}
