package store

// Parity with the n8n workflows this package replaces. The goldens in
// testdata/parity were produced by running each workflow's own
// JavaScript (`make parity`) against base/ at a fixed clock. Each test
// copies base/ (plus any over/ files), performs the same operation
// through the Store, and requires the resulting vault to match out/
// byte for byte.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

const parityDir = "testdata/parity"

var parityNow = time.Date(2026, 11, 22, 10, 0, 0, 0, time.UTC)

// readTree returns every file under root, keyed by slash path.
func readTree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		out[filepath.ToSlash(rel)] = string(b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// scenarioStore sets up a vault for one scenario.
func scenarioStore(t *testing.T, name string) (*Store, string) {
	t.Helper()
	root := t.TempDir()
	writeTree(t, root, readTree(t, filepath.Join(parityDir, "base")))
	if over := filepath.Join(parityDir, name, "over"); dirExists(over) {
		writeTree(t, root, readTree(t, over))
	}
	s := New(root)
	s.Now = func() time.Time { return parityNow }
	return s, root
}

func dirExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

func requireTree(t *testing.T, name, root string) {
	t.Helper()
	want := readTree(t, filepath.Join(parityDir, name, "out"))
	got := readTree(t, root)
	var keys []string
	for k := range want {
		keys = append(keys, k)
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		w, inWant := want[k]
		g, inGot := got[k]
		switch {
		case !inGot:
			t.Errorf("%s: missing %s", name, k)
		case !inWant:
			t.Errorf("%s: unexpected %s", name, k)
		case w != g:
			t.Errorf("%s: %s differs\n--- want\n%s\n--- got\n%s", name, k, w, g)
		}
	}
}

func goldenResult(t *testing.T, name string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(parityDir, name, "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	var r map[string]any
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func splitRel(rel string) (folder, name string) {
	rel = strings.TrimPrefix(rel, "07_Reading/")
	folder, name, _ = strings.Cut(rel, "/")
	return
}

func TestParityTriage(t *testing.T) {
	cases := map[string]struct {
		rel    string
		action Action
	}{
		"triage_save_queue":            {"07_Reading/queue/2026-11-20-beta.md", Save},
		"triage_done_queue":            {"07_Reading/queue/2026-11-20-beta.md", Done},
		"triage_discard_queue":         {"07_Reading/queue/2026-11-20-beta.md", Discard},
		"triage_restore_archive":       {"07_Reading/archive/2026-11-15-delta.md", Restore},
		"triage_save_archive":          {"07_Reading/archive/2026-11-15-delta.md", Save},
		"triage_save_name_clash":       {"07_Reading/queue/2026-11-05-gamma.md", Save},
		"triage_save_saved_in_place":   {"07_Reading/saved/2026-11-05-gamma.md", Save},
		"triage_done_saved_refused":    {"07_Reading/saved/2026-11-05-gamma.md", Done},
		"triage_restore_queue_refused": {"07_Reading/queue/2026-11-20-beta.md", Restore},
		"triage_bad_path":              {"07_Reading/queue/../saved/x.md", Save},
		"triage_missing":               {"07_Reading/queue/2026-01-01-nope.md", Save},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s, root := scenarioStore(t, name)
			folder, file := splitRel(c.rel)
			to, err := s.Act(folder, file, c.action)
			golden := goldenResult(t, name)
			if _, wantErr := golden["error"]; wantErr {
				if err == nil {
					t.Fatalf("want error (%v), got none", golden["error"])
				}
			} else {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if to != golden["to"] {
					t.Errorf("to = %q, want %q", to, golden["to"])
				}
			}
			requireTree(t, name, root)
		})
	}
}

func TestParityUnsave(t *testing.T) {
	for _, name := range []string{"untriage_with_digest", "untriage_missing"} {
		t.Run(name, func(t *testing.T) {
			s, root := scenarioStore(t, name)
			golden := goldenResult(t, name)
			_, file := splitRel(golden["saved_path"].(string))
			res, err := s.Unsave(file)
			if err != nil {
				t.Fatal(err)
			}
			if res.Removed != golden["removed"].(bool) {
				t.Errorf("removed = %v, want %v", res.Removed, golden["removed"])
			}
			if du, ok := golden["digest_updated"].(bool); ok && res.DigestUpdated != du {
				t.Errorf("digest_updated = %v, want %v", res.DigestUpdated, du)
			}
			requireTree(t, name, root)
		})
	}
}

func TestParityInterests(t *testing.T) {
	cases := map[string]struct {
		add   bool
		topic string
	}{
		"interests_add_existing_heading": {true, "  Quantum   computing "},
		"interests_add_new_heading":      {true, "Quantum computing"},
		"interests_add_duplicate":        {true, "ai SAFETY"},
		"interests_add_url_refused":      {true, "see www.example.org"},
		"interests_remove":               {false, "particle ACCELERATORS"},
		"interests_remove_missing":       {false, "Knitting"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s, root := scenarioStore(t, name)
			var changed bool
			var err error
			if c.add {
				changed, _, err = s.AddInterest(c.topic)
			} else {
				changed, _, err = s.RemoveInterest(c.topic)
			}
			golden := goldenResult(t, name)
			if _, wantErr := golden["error"]; wantErr {
				if err == nil {
					t.Fatal("want error, got none")
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				if changed != golden["changed"].(bool) {
					t.Errorf("changed = %v, want %v", changed, golden["changed"])
				}
			}
			requireTree(t, name, root)
		})
	}
}

// gatherItems mirrors GATHER_ITEMS in gen.js.
var gatherItems = []NewItem{
	{URL: "https://example.org/new-one", Title: "Café Déjà Vu: \"quotes\" & \\back\\slashes\nnew line", Source: "web", Interest: "AI safety", Score: 8, Validity: 0.73, Summary: "  First line.\nSecond line.  ", PublishedAt: "2026-11-21", People: []string{`Jane "J" Doe`, "Bob"}, Via: "direct"},
	{URL: "https://example.org/new-two", Title: "Café Déjà Vu: \"quotes\" & \\back\\slashes\nnew line", Source: "web", Interest: "AI safety", Score: 7, Validity: 0.5, Via: "wayback"},
	{URL: "https://example.org/new-three", Source: "rss", Score: 9, Validity: 1, Summary: "S", Bullets: []string{"b one", "b two"}, PublishedAt: "Fri, 20 Nov 2026 10:00:00 GMT", People: []string{"A", "B", "C", "D", "E", "F"}, Via: "direct"},
	{URL: "https://example.org/new-four", Title: "A very long title that keeps going well past the sixty character slug limit for files", Source: "newsletter", Interest: "Space", Score: 10, Validity: 0.123456789, Bullets: []string{"only bullet"}, Via: "direct"},
}

func TestParityGatherWriteAndAge(t *testing.T) {
	const name = "gather_write_and_age"
	s, root := scenarioStore(t, name)
	golden := goldenResult(t, name)

	aged, err := s.AgeOut(14 * 24 * time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if float64(aged) != golden["aged"].(float64) {
		t.Errorf("aged = %d, want %v", aged, golden["aged"])
	}
	if _, err := s.AddToQueue(gatherItems); err != nil {
		t.Fatal(err)
	}
	requireTree(t, name, root)

	interests, err := s.Interests()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(interests, "|") != joinAny(golden["interests"]) {
		t.Errorf("interests = %q, want %v", interests, golden["interests"])
	}

	seen, err := s.Seen()
	if err != nil {
		t.Fatal(err)
	}
	var seenList []string
	for u := range seen {
		seenList = append(seenList, u)
	}
	sort.Strings(seenList)
	if strings.Join(seenList, "|") != joinAny(golden["seen"]) {
		t.Errorf("seen = %q\nwant %v", seenList, golden["seen"])
	}

	for _, pair := range golden["slugs"].([]any) {
		p := pair.([]any)
		if got := Slug(p[0].(string)); got != p[1].(string) {
			t.Errorf("Slug(%q) = %q, want %q", p[0], got, p[1])
		}
	}
}

// TestFeedsDeviation documents the one intended difference from the
// workflow: a "# comment" after a feed URL is a comment, not part of
// the URL (the workflow fetched "…?points=250   # trailing comment").
func TestFeedsDeviation(t *testing.T) {
	s, _ := scenarioStore(t, "gather_write_and_age")
	feeds, err := s.Feeds()
	if err != nil {
		t.Fatal(err)
	}
	want := "https://feeds.example.org/a.xml|https://feeds.example.org/b.xml|https://feeds.example.org/c?points=250"
	if strings.Join(feeds, "|") != want {
		t.Fatalf("feeds = %q", feeds)
	}
	js := joinAny(goldenResult(t, "gather_write_and_age")["feeds"])
	if !strings.Contains(js, "# trailing comment") {
		t.Fatal("golden no longer shows the workflow's comment bug; revisit this deviation")
	}
}

func joinAny(v any) string {
	var parts []string
	for _, x := range v.([]any) {
		parts = append(parts, x.(string))
	}
	return strings.Join(parts, "|")
}
