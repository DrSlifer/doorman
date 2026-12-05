package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func ptr(t time.Time) *time.Time { return &t }

func ids(as []*Announcement) []int64 {
	var out []int64
	for _, a := range as {
		out = append(out, a.ID)
	}
	return out
}

func equalIDs(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestPendingRespectsScheduleDraftAndAcks(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)

	live := &Announcement{Title: "live", Body: "b", Label: LabelInfo, Published: true}
	draft := &Announcement{Title: "draft", Body: "b", Label: LabelInfo, Published: false}
	future := &Announcement{Title: "future", Body: "b", Label: LabelInfo, Published: true, StartsAt: ptr(now.Add(time.Hour))}
	expired := &Announcement{Title: "expired", Body: "b", Label: LabelInfo, Published: true, EndsAt: ptr(now.Add(-time.Hour))}
	newer := &Announcement{Title: "newer", Body: "b", Label: LabelUrgent, Published: true, StartsAt: ptr(now.Add(-time.Minute))}
	for i, a := range []*Announcement{live, draft, future, expired, newer} {
		if err := s.CreateAnnouncement(ctx, a, now.Add(time.Duration(i-10)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}

	got, err := s.PendingAnnouncements(ctx, "", now)
	if err != nil {
		t.Fatal(err)
	}
	if want := []int64{newer.ID, live.ID}; !equalIDs(ids(got), want) {
		t.Fatalf("pending for new visitor = %v, want %v", ids(got), want)
	}

	if err := s.Acknowledge(ctx, "v1", []Ack{{newer.ID, newer.Revision}}, now); err != nil {
		t.Fatal(err)
	}
	got, _ = s.PendingAnnouncements(ctx, "v1", now)
	if want := []int64{live.ID}; !equalIDs(ids(got), want) {
		t.Fatalf("pending after one ack = %v, want %v", ids(got), want)
	}

	// The future announcement appears once its start time passes.
	got, _ = s.PendingAnnouncements(ctx, "v1", now.Add(2*time.Hour))
	if want := []int64{future.ID, live.ID}; !equalIDs(ids(got), want) {
		t.Fatalf("pending later = %v, want %v", ids(got), want)
	}
}

func TestReackOnlyWhenRequested(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	now := time.Now()

	a := &Announcement{Title: "t", Body: "b", Label: LabelInfo, Published: true}
	if err := s.CreateAnnouncement(ctx, a, now); err != nil {
		t.Fatal(err)
	}
	if err := s.Acknowledge(ctx, "v1", []Ack{{a.ID, a.Revision}}, now); err != nil {
		t.Fatal(err)
	}

	a.Title = "typo fixed"
	if err := s.UpdateAnnouncement(ctx, a, false, now); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.PendingAnnouncements(ctx, "v1", now); len(got) != 0 {
		t.Fatalf("edit without reack should not re-gate, got %v", ids(got))
	}

	if err := s.UpdateAnnouncement(ctx, a, true, now); err != nil {
		t.Fatal(err)
	}
	if a.Revision != 2 {
		t.Fatalf("revision = %d, want 2", a.Revision)
	}
	if got, _ := s.PendingAnnouncements(ctx, "v1", now); len(got) != 1 {
		t.Fatalf("edit with reack should re-gate, got %v", ids(got))
	}
	counts, _ := s.AckCounts(ctx)
	if counts[a.ID] != 0 {
		t.Fatalf("ack count after reack = %d, want 0", counts[a.ID])
	}

	if err := s.Acknowledge(ctx, "v1", []Ack{{a.ID, 2}}, now); err != nil {
		t.Fatal(err)
	}
	counts, _ = s.AckCounts(ctx)
	if counts[a.ID] != 1 {
		t.Fatalf("ack count = %d, want 1", counts[a.ID])
	}
}

func TestAcknowledgeCannotClaimFutureRevision(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	now := time.Now()
	a := &Announcement{Title: "t", Body: "b", Label: LabelInfo, Published: true}
	s.CreateAnnouncement(ctx, a, now)

	// A forged ack for revision 99 is clamped to the current revision (1),
	// so a later re-ack edit still re-gates the visitor.
	if err := s.Acknowledge(ctx, "v1", []Ack{{a.ID, 99}, {12345, 1}}, now); err != nil {
		t.Fatal(err)
	}
	s.UpdateAnnouncement(ctx, a, true, now)
	if got, _ := s.PendingAnnouncements(ctx, "v1", now); len(got) != 1 {
		t.Fatalf("forged future revision bypassed re-ack")
	}
}

func TestDeleteAndReset(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	now := time.Now()
	a := &Announcement{Title: "t", Body: "b", Label: LabelInfo, Published: true}
	b := &Announcement{Title: "t2", Body: "b", Label: LabelInfo, Published: true}
	s.CreateAnnouncement(ctx, a, now)
	s.CreateAnnouncement(ctx, b, now)
	s.Acknowledge(ctx, "v1", []Ack{{a.ID, 1}, {b.ID, 1}}, now)

	if err := s.DeleteAnnouncement(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetAnnouncement(ctx, a.ID); err != ErrNotFound {
		t.Fatalf("get deleted = %v, want ErrNotFound", err)
	}
	if err := s.ResetAcks(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.PendingAnnouncements(ctx, "v1", now); !equalIDs(ids(got), []int64{b.ID}) {
		t.Fatalf("pending after reset = %v", ids(got))
	}
}

func TestSettings(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	if v, _ := s.Setting(ctx, "k", "def"); v != "def" {
		t.Fatalf("default = %q", v)
	}
	s.SetSetting(ctx, "k", "one")
	s.SetSetting(ctx, "k", "two")
	if v, _ := s.Setting(ctx, "k", "def"); v != "two" {
		t.Fatalf("value = %q", v)
	}
}
