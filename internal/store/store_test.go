package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestListQueueParsesGatherItems(t *testing.T) {
	s, _ := scenarioStore(t, "gather_write_and_age")
	items, err := s.List(Queue)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 {
		t.Fatalf("queue items = %d", len(items))
	}
	// Newest first: gamma (11-21) before beta (11-20) before alpha (11-01).
	if items[0].Name != "2026-11-05-gamma.md" || items[1].Name != "2026-11-20-beta.md" {
		t.Fatalf("order = %s, %s, %s", items[0].Name, items[1].Name, items[2].Name)
	}
	b := items[1]
	if b.URL != "https://example.org/beta" || b.Title != `Beta "quoted"` || b.Source != "rss" ||
		b.Interest != "Security" || b.Score != 9 || b.Validity != 0.81 || b.Via != "direct" ||
		b.PublishedAt != "2026-11-19" || strings.Join(b.People, "|") != "A. Writer" {
		t.Fatalf("beta = %+v", b)
	}
	if b.Summary != "Summary of beta." || strings.Join(b.Bullets, "|") != "point one|point two" {
		t.Fatalf("beta body = %q %q", b.Summary, b.Bullets)
	}
	if b.RelPath != "07_Reading/queue/2026-11-20-beta.md" || b.Folder != Queue {
		t.Fatalf("beta path = %q %q", b.RelPath, b.Folder)
	}
	if !b.AddedAt.Equal(time.Date(2026, 11, 20, 6, 30, 0, 0, time.UTC)) {
		t.Fatalf("beta added = %v", b.AddedAt)
	}
}

func TestListSavedDigestShape(t *testing.T) {
	s, _ := scenarioStore(t, "gather_write_and_age")
	items, err := s.List(Saved)
	if err != nil || len(items) != 1 {
		t.Fatalf("saved = %d, %v", len(items), err)
	}
	g := items[0]
	if g.Title != "Gamma" || g.URL != "https://example.org/gamma" || g.Interest != "Space" || g.Score != 8 ||
		g.Source != "brief" || g.SourceDigest != "07_Reading/2026-11-05.md" || g.Reason != "Looked useful" {
		t.Fatalf("gamma = %+v", g)
	}
	if strings.Join(g.Bullets, "|") != "a bullet" {
		t.Fatalf("gamma bullets = %q", g.Bullets)
	}
	if !g.SavedAt.Equal(time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("gamma saved = %v", g.SavedAt)
	}
}

func TestListSavedFallbacks(t *testing.T) {
	s, root := scenarioStore(t, "gather_write_and_age")
	// A captured link: no title in front matter or heading, a sender.
	writeTree(t, root, map[string]string{
		"07_Reading/saved/2026-11-06-capture.md": "---\nsaved_at: 2026-11-06T09:00:00.000Z\nurl: \"https://example.org/cap\"\nkind: reading-saved\nsource: newsletter\nsource_email_from: \"TLDR <dan@tldr.example>\"\n---\n\nSome text.\n",
		"07_Reading/saved/2026-11-07-nourl.md":   "---\nkind: reading-saved\n---\n\n## No URL here\n",
		"07_Reading/saved/notes.txt":             "not an item",
	})
	items, err := s.List(Saved)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("saved = %d (items without a URL are skipped)", len(items))
	}
	c := items[0]
	if c.Name != "2026-11-06-capture.md" || c.Title != "https://example.org/cap" || c.SenderLabel != "TLDR" {
		t.Fatalf("capture = %+v", c)
	}
}

func TestGetAndPathSafety(t *testing.T) {
	s, _ := scenarioStore(t, "gather_write_and_age")
	if it, err := s.Get(Archive, "2026-11-15-delta.md"); err != nil || it.ArchiveReason != "discarded" ||
		!it.ArchivedAt.Equal(time.Date(2026, 11, 16, 8, 0, 0, 0, time.UTC)) {
		t.Fatalf("delta = %+v %v", it, err)
	}
	if _, err := s.Get(Queue, "2026-01-01-nope.md"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing = %v", err)
	}
	for _, c := range [][2]string{
		{"queue", "../saved/x.md"}, {"queue", "x.txt"}, {"queue", "a/b.md"}, {"queue", ""},
		{"../07_Reading", "x.md"}, {"inbox", "x.md"}, {"queue", "x.md\n"},
	} {
		if _, err := s.Get(c[0], c[1]); err == nil || errors.Is(err, ErrNotFound) {
			t.Errorf("Get(%q, %q) = %v, want a validation error", c[0], c[1], err)
		}
		if _, err := s.Act(c[0], c[1], Save); err == nil {
			t.Errorf("Act(%q, %q) accepted", c[0], c[1])
		}
	}
	if _, err := s.Unsave("../queue/2026-11-20-beta.md"); err == nil {
		t.Error("Unsave accepted a traversal")
	}
}

func TestActUnknownAction(t *testing.T) {
	s, _ := scenarioStore(t, "gather_write_and_age")
	if _, err := s.Act(Queue, "2026-11-20-beta.md", Action("delete")); err == nil {
		t.Fatal("unknown action accepted")
	}
}

func TestActRefusalsAreErrNotAllowed(t *testing.T) {
	s, _ := scenarioStore(t, "gather_write_and_age")
	if _, err := s.Act(Saved, "2026-11-05-gamma.md", Discard); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("discard saved = %v", err)
	}
	if _, err := s.Act(Queue, "2026-11-20-beta.md", Restore); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("restore queue = %v", err)
	}
}

func TestAgeOutFallsBackToFileTime(t *testing.T) {
	s, root := scenarioStore(t, "gather_write_and_age")
	writeTree(t, root, map[string]string{
		"07_Reading/queue/2026-10-01-undated.md": "---\nkind: reading-item\nurl: \"https://example.org/u\"\n---\n\n## U\n",
		"07_Reading/queue/2026-11-21-fresh.md":   "---\nkind: reading-item\nurl: \"https://example.org/f\"\n---\n\n## F\n",
	})
	old := parityNow.Add(-30 * 24 * time.Hour)
	if err := os.Chtimes(filepath.Join(root, "07_Reading/queue/2026-10-01-undated.md"), old, old); err != nil {
		t.Fatal(err)
	}
	fresh := parityNow.Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(root, "07_Reading/queue/2026-11-21-fresh.md"), fresh, fresh); err != nil {
		t.Fatal(err)
	}
	n, err := s.AgeOut(14 * 24 * time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 { // alpha (added_at 11-01) and the undated file
		t.Fatalf("aged = %d", n)
	}
	if _, err := s.Get(Archive, "2026-10-01-undated.md"); err != nil {
		t.Fatal("undated item not archived")
	}
	if _, err := s.Get(Queue, "2026-11-21-fresh.md"); err != nil {
		t.Fatal("fresh item archived")
	}
}

func TestEmptyVault(t *testing.T) {
	s := New(t.TempDir())
	if items, err := s.List(Queue); err != nil || items != nil {
		t.Fatalf("list = %v %v", items, err)
	}
	if seen, err := s.Seen(); err != nil || len(seen) != 0 {
		t.Fatalf("seen = %v %v", seen, err)
	}
	if n, err := s.AgeOut(time.Hour); err != nil || n != 0 {
		t.Fatalf("ageout = %d %v", n, err)
	}
	if st, err := s.GatherState(); err != nil || st.LastRun != "" {
		t.Fatalf("state = %+v %v", st, err)
	}
	if v, err := s.Interests(); err != nil || v != nil {
		t.Fatalf("interests = %v %v", v, err)
	}
	if v, err := s.Feeds(); err != nil || v != nil {
		t.Fatalf("feeds = %v %v", v, err)
	}
	if _, _, err := s.AddInterest("x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("add to missing interests.md = %v", err)
	}
	if r, err := s.Unsave("2026-01-01-x.md"); err != nil || r.Removed {
		t.Fatalf("unsave = %+v %v", r, err)
	}
}

func TestGatherStateRoundTrip(t *testing.T) {
	s, root := scenarioStore(t, "gather_write_and_age")
	st, err := s.GatherState()
	if err != nil || st.LegacyImported != "2026-11-16T02:54:51.117Z" {
		t.Fatalf("state = %+v %v", st, err)
	}
	st.LastRun = "2026-11-22T10:00:00.000Z"
	st.LastStats = &GatherStats{Aged: 1, Added: 4, InterestsSearched: 3}
	if err := s.SaveGatherState(st); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(root, "07_Reading/gather_state.json"))
	want := "{\n  \"legacy_imported\": \"2026-11-16T02:54:51.117Z\",\n  \"last_run\": \"2026-11-22T10:00:00.000Z\",\n  \"last_stats\": {\n    \"aged\": 1,\n    \"imported\": 0,\n    \"web_candidates\": 0,\n    \"rss_candidates\": 0,\n    \"rss_matched\": 0,\n    \"added\": 4,\n    \"errors\": [],\n    \"interests_searched\": 3\n  }\n}\n"
	if string(b) != want {
		t.Fatalf("state file:\n%s", b)
	}
}

func TestInterestLinesIncludeURLs(t *testing.T) {
	s, _ := scenarioStore(t, "gather_write_and_age")
	lines, err := s.InterestLines()
	if err != nil {
		t.Fatal(err)
	}
	want := "Security|AI safety|Space|Particle accelerators|https://example.org/not-a-topic"
	if strings.Join(lines, "|") != want {
		t.Fatalf("lines = %q", lines)
	}
	if changed, _, err := s.RemoveInterest("https://example.org/not-a-topic"); err != nil || !changed {
		t.Fatalf("remove URL bullet = %v %v", changed, err)
	}
}

func TestTopicValidation(t *testing.T) {
	s, _ := scenarioStore(t, "gather_write_and_age")
	for _, topic := range []string{"", "   ", strings.Repeat("x", 201), "http://x.example", "WWW.x.example"} {
		if _, _, err := s.AddInterest(topic); !errors.Is(err, ErrInvalidTopic) {
			t.Errorf("AddInterest(%q) = %v", topic, err)
		}
	}
}

func TestNormURL(t *testing.T) {
	for in, want := range map[string]string{
		" https://a.example/x#frag ": "https://a.example/x",
		"https://a.example/#":        "https://a.example/",
		"https://a.example/x":        "https://a.example/x",
	} {
		if got := NormURL(in); got != want {
			t.Errorf("NormURL(%q) = %q", in, got)
		}
	}
}
