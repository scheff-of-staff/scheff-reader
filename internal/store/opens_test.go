package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// An item's id is its URL's, not its file's: the same file name can sit
// in two folders with different articles (the base fixture's two
// "gamma" files), and a file is renamed when it moves onto a taken name.
func TestItemID_IsTheURLsNotTheFiles(t *testing.T) {
	id := ItemID("https://example.org/beta")
	if len(id) != 16 || strings.Trim(id, "0123456789abcdef") != "" {
		t.Fatalf("id = %q, want 16 hex characters", id)
	}
	if ItemID("  https://example.org/beta#section ") != id {
		t.Fatal("the id ignores surrounding space and a #fragment, like the gather's URL identity")
	}
	if ItemID("https://example.org/beta?x=1") == id || ItemID("https://example.org/gamma") == id {
		t.Fatal("different URLs share an id")
	}
	if ItemID("") != "" {
		t.Fatal("an item without a URL has no id")
	}
}

func TestFindByID_LooksInEveryFolder(t *testing.T) {
	s, _ := scenarioStore(t, "gather_write_and_age")
	for _, c := range []struct{ url, folder, name string }{
		{"https://example.org/beta", Queue, "2026-11-20-beta.md"},
		{"https://example.org/gamma-queue", Queue, "2026-11-05-gamma.md"},
		{"https://example.org/gamma", Saved, "2026-11-05-gamma.md"},
		{"https://example.org/delta", Archive, "2026-11-15-delta.md"},
	} {
		it, err := s.FindByID(ItemID(c.url))
		if err != nil {
			t.Fatalf("%s: %v", c.url, err)
		}
		if it.Folder != c.folder || it.Name != c.name || it.URL != c.url {
			t.Fatalf("%s: found %s/%s (%s)", c.url, it.Folder, it.Name, it.URL)
		}
	}
	for _, id := range []string{ItemID("https://example.org/never-added"), "", "../../etc/passwd", "ZZZZZZZZZZZZZZZZ", "abc"} {
		if _, err := s.FindByID(id); !errors.Is(err, ErrNotFound) {
			t.Fatalf("id %q: err = %v, want ErrNotFound", id, err)
		}
	}
}

func TestRecordOpen_WritesOnlyItsThreeFields(t *testing.T) {
	s, root := scenarioStore(t, "gather_write_and_age")
	p := filepath.Join(root, "07_Reading/queue/2026-11-20-beta.md")
	before, _ := os.ReadFile(p)

	first := time.Date(2026, 11, 22, 7, 15, 0, 0, time.UTC)
	s.Now = func() time.Time { return first }
	if err := s.RecordOpen(Queue, "2026-11-20-beta.md"); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(p)
	want := strings.Replace(string(before), "\n---\n\n## Beta",
		"\nopened_at: 2026-11-22T07:15:00.000Z\nlast_opened_at: 2026-11-22T07:15:00.000Z\nopens: 1\n---\n\n## Beta", 1)
	if string(after) != want {
		t.Fatalf("after the first open:\n%s\nwant:\n%s", after, want)
	}

	s.Now = func() time.Time { return first.Add(26 * time.Hour) }
	if err := s.RecordOpen(Queue, "2026-11-20-beta.md"); err != nil {
		t.Fatal(err)
	}
	it, err := s.Get(Queue, "2026-11-20-beta.md")
	if err != nil {
		t.Fatal(err)
	}
	if !it.OpenedAt.Equal(first) || !it.LastOpenedAt.Equal(first.Add(26*time.Hour)) || it.Opens != 2 {
		t.Fatalf("after the second open: opened %v, last %v, opens %d", it.OpenedAt, it.LastOpenedAt, it.Opens)
	}
	again, _ := os.ReadFile(p)
	if !strings.Contains(string(again), "extra_unknown: keep me\n") || !strings.HasSuffix(string(again), "[Read the source ↗](https://example.org/beta)\n") {
		t.Fatalf("unknown fields and the body are kept:\n%s", again)
	}
}

func TestRecordOpen_Refusals(t *testing.T) {
	s, root := scenarioStore(t, "gather_write_and_age")
	if err := s.RecordOpen(Queue, "2026-11-99-missing.md"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing item: %v", err)
	}
	if err := s.RecordOpen(Queue, "../saved/2026-11-05-gamma.md"); err == nil {
		t.Fatal("a path outside the folder is refused")
	}
	if err := s.RecordOpen("elsewhere", "2026-11-20-beta.md"); err == nil {
		t.Fatal("an unknown folder is refused")
	}
	// A file without front matter is left exactly as it is.
	bare := filepath.Join(root, "07_Reading/queue/2026-11-21-bare.md")
	if err := os.WriteFile(bare, []byte("## Bare\n\n[Read the source ↗](https://example.org/bare)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordOpen(Queue, "2026-11-21-bare.md"); err == nil {
		t.Fatal("an item without front matter can't record an open")
	}
	if b, _ := os.ReadFile(bare); string(b) != "## Bare\n\n[Read the source ↗](https://example.org/bare)\n" {
		t.Fatalf("the bare file changed: %q", b)
	}
}

// The signal has to outlive the queue: an item that was opened and then
// expired, saved or marked done still says so.
func TestOpens_SurviveTriageAndExpiry(t *testing.T) {
	s, _ := scenarioStore(t, "gather_write_and_age")
	opened := time.Date(2026, 11, 22, 7, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return opened }
	for _, n := range []string{"2026-11-20-beta.md", "2026-11-01-alpha-old.md"} {
		if err := s.RecordOpen(Queue, n); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Act(Queue, "2026-11-20-beta.md", Save); err != nil {
		t.Fatal(err)
	}
	if it, err := s.Get(Saved, "2026-11-20-beta.md"); err != nil || it.Opens != 1 || !it.OpenedAt.Equal(opened) {
		t.Fatalf("saved after an open: %+v, %v", it, err)
	}
	s.Now = func() time.Time { return opened.Add(48 * time.Hour) }
	if n, err := s.AgeOut(14 * 24 * time.Hour); err != nil || n == 0 {
		t.Fatalf("age out: %d, %v", n, err)
	}
	it, err := s.Get(Archive, "2026-11-01-alpha-old.md")
	if err != nil || it.ArchiveReason != "expired" || it.Opens != 1 {
		t.Fatalf("expired after an open: %+v, %v", it, err)
	}
}
