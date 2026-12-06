// Command doorman shows announcements in front of another web app.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // honour TZ without needing zoneinfo in the image

	"golang.org/x/crypto/bcrypt"

	"doorman/internal/server"
	"doorman/internal/store"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "doorman:", err)
		os.Exit(1)
	}
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func run() error {
	log := newLogger(env("LOG_LEVEL", "info"))
	slog.SetDefault(log)

	upstreamRaw := env("UPSTREAM_URL", "")
	if upstreamRaw == "" {
		return errors.New("UPSTREAM_URL is required, e.g. UPSTREAM_URL=http://seerr:5055")
	}
	upstream, err := url.Parse(upstreamRaw)
	if err != nil || (upstream.Scheme != "http" && upstream.Scheme != "https") || upstream.Host == "" {
		return fmt.Errorf("UPSTREAM_URL %q must be an http:// or https:// URL", upstreamRaw)
	}

	configDir := env("CONFIG_DIR", "/config")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	st, err := store.Open(filepath.Join(configDir, "doorman.db"))
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer st.Close()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	hash, err := adminPasswordHash(ctx, st, log)
	if err != nil {
		return err
	}

	var bypass []string
	for _, p := range strings.Split(env("BYPASS_PATHS", ""), ",") {
		if p = strings.TrimSpace(p); p != "" {
			bypass = append(bypass, p)
		}
	}

	srv, err := server.New(ctx, server.Config{
		Upstream:     upstream,
		UploadsDir:   filepath.Join(configDir, "uploads"),
		BypassPaths:  bypass,
		PasswordHash: hash,
		Logger:       log,
	}, st)
	if err != nil {
		return err
	}

	gate := &http.Server{
		Addr:              ":" + env("GATE_PORT", "8080"),
		Handler:           srv.GateHandler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	admin := &http.Server{
		Addr:              ":" + env("ADMIN_PORT", "8081"),
		Handler:           srv.AdminHandler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		srv.SweepUploads(ctx)
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				srv.SweepUploads(ctx)
			}
		}
	}()

	errc := make(chan error, 2)
	for _, s := range []*http.Server{gate, admin} {
		go func() {
			if err := s.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errc <- err
			}
		}()
	}
	log.Info("doorman started", "gate", gate.Addr, "admin", admin.Addr, "upstream", upstream.String(),
		"bypass_paths", bypass, "tz", time.Local.String())

	select {
	case <-ctx.Done():
	case err := <-errc:
		return err
	}
	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	gate.Shutdown(shutdownCtx)
	admin.Shutdown(shutdownCtx)
	return nil
}

func newLogger(level string) *slog.Logger {
	var l slog.Level
	if err := l.UnmarshalText([]byte(level)); err != nil {
		l = slog.LevelInfo
	}
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: l}))
}

// adminPasswordHash returns the bcrypt hash of the admin password. Admin
// sessions are signed with a key derived from this hash, so it must stay the
// same across restarts and change only when the password does.
//
// With ADMIN_PASSWORD set, the stored hash is reused while it still matches.
// When it is unset, doorman generates a password on first start, logs it once
// and keeps its hash in the database.
func adminPasswordHash(ctx context.Context, st *store.Store, log *slog.Logger) ([]byte, error) {
	if pw := os.Getenv("ADMIN_PASSWORD"); pw != "" {
		saved, err := st.Setting(ctx, "env_password_hash", "")
		if err != nil {
			return nil, err
		}
		if saved != "" && bcrypt.CompareHashAndPassword([]byte(saved), []byte(pw)) == nil {
			return []byte(saved), nil
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
		if err != nil {
			return nil, err
		}
		return hash, st.SetSetting(ctx, "env_password_hash", string(hash))
	}
	saved, err := st.Setting(ctx, "generated_password_hash", "")
	if err != nil {
		return nil, err
	}
	if saved != "" {
		log.Info("ADMIN_PASSWORD not set; using the password generated on first start. Set ADMIN_PASSWORD to replace it.")
		return []byte(saved), nil
	}
	pw := server.RandomPassword()
	hash, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}
	if err := st.SetSetting(ctx, "generated_password_hash", string(hash)); err != nil {
		return nil, err
	}
	log.Warn("ADMIN_PASSWORD not set; generated an admin password. It is shown only this once.", "password", pw)
	return hash, nil
}
