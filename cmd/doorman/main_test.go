package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"doorman/internal/store"
)

func TestAdminPasswordHashIsStableAcrossRestarts(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Setenv("ADMIN_PASSWORD", "first")
	h1, err := adminPasswordHash(ctx, st, log)
	if err != nil {
		t.Fatal(err)
	}
	h2, _ := adminPasswordHash(ctx, st, log)
	if !bytes.Equal(h1, h2) {
		t.Fatal("same ADMIN_PASSWORD produced a different hash on restart, which logs everyone out")
	}

	t.Setenv("ADMIN_PASSWORD", "second")
	h3, _ := adminPasswordHash(ctx, st, log)
	if bytes.Equal(h1, h3) || bcrypt.CompareHashAndPassword(h3, []byte("second")) != nil {
		t.Fatal("changing ADMIN_PASSWORD did not produce a new hash")
	}
}
