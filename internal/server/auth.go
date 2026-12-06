package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const (
	sessionCookie = "doorman_admin"
	sessionMaxAge = 30 * 24 * time.Hour
)

// sessionMAC signs an expiry time. The key mixes in the password hash, so
// changing ADMIN_PASSWORD logs out every existing session.
func (s *Server) sessionMAC(expiry string) string {
	key := sha256.Sum256(append(append([]byte{}, s.secret...), s.cfg.PasswordHash...))
	m := hmac.New(sha256.New, key[:])
	m.Write([]byte(expiry))
	return hex.EncodeToString(m.Sum(nil))
}

func (s *Server) newSession(w http.ResponseWriter, r *http.Request) {
	exp := strconv.FormatInt(s.now().Add(sessionMaxAge).Unix(), 10)
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    exp + "." + s.sessionMAC(exp),
		Path:     "/",
		MaxAge:   int(sessionMaxAge.Seconds()),
		HttpOnly: true,
		Secure:   isHTTPS(r),
		SameSite: http.SameSiteStrictMode,
	})
}

func (s *Server) validSession(r *http.Request) bool {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	exp, mac, ok := strings.Cut(c.Value, ".")
	if !ok || !hmac.Equal([]byte(mac), []byte(s.sessionMAC(exp))) {
		return false
	}
	n, err := strconv.ParseInt(exp, 10, 64)
	return err == nil && s.now().Unix() < n
}

func clearSession(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
}

// requireAuth redirects to the login page when there is no valid session.
func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.validSession(r) {
			if r.Method == http.MethodGet {
				http.Redirect(w, r, "/login", http.StatusSeeOther)
			} else {
				http.Error(w, "not logged in", http.StatusUnauthorized)
			}
			return
		}
		next.ServeHTTP(w, r)
	})
}

// sameOrigin blocks form posts made from other sites (CSRF): to the admin,
// including from the gate port on the same host, and to the gate's OK button.
func sameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		// Current browsers all send Sec-Fetch-Site. Prefer it: it doesn't depend
		// on the Host header, which some reverse proxies rewrite.
		if site := r.Header.Get("Sec-Fetch-Site"); site != "" {
			if site != "same-origin" && site != "none" {
				http.Error(w, "cross-origin request blocked", http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		// Older browsers: compare Origin (or Referer) with the host they used.
		for _, h := range []string{"Origin", "Referer"} {
			v := r.Header.Get(h)
			if v == "" || v == "null" {
				continue
			}
			u, err := url.Parse(v)
			if err != nil || !requestHost(r, u.Host) {
				http.Error(w, "cross-origin request blocked", http.StatusForbidden)
				return
			}
			break
		}
		next.ServeHTTP(w, r)
	})
}

// requestHost reports whether host is the one the browser addressed: the
// Host header, or X-Forwarded-Host when a proxy rewrote Host.
func requestHost(r *http.Request, host string) bool {
	if host == r.Host {
		return true
	}
	for _, h := range strings.Split(r.Header.Get("X-Forwarded-Host"), ",") {
		if strings.TrimSpace(h) == host {
			return true
		}
	}
	return false
}

func (s *Server) handleLoginForm(w http.ResponseWriter, r *http.Request) {
	if s.validSession(r) {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.render(w, http.StatusOK, "login.html", map[string]any{})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	pw := r.PostFormValue("password")
	// One check at a time: a flood of guesses then uses one CPU core, not all.
	s.loginMu.Lock()
	err := bcrypt.CompareHashAndPassword(s.cfg.PasswordHash, []byte(pw))
	s.loginMu.Unlock()
	if err != nil {
		s.log.Warn("failed admin login", "remote", r.RemoteAddr)
		time.Sleep(time.Second) // slow down guessing
		s.render(w, http.StatusUnauthorized, "login.html", map[string]any{"Error": "Wrong password."})
		return
	}
	s.log.Info("admin logged in", "remote", r.RemoteAddr)
	s.newSession(w, r)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	clearSession(w)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}
