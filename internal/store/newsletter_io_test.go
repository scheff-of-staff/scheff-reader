package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Unit tests for newsletter_io.go: the six functions that form the
// newsletter intake's only file access.  Every test builds its own
// vault in t.TempDir() and uses helpers from parity_test.go (writeTree).

// ── QueueNames ───────────────────────────────────────────────────────────────

func TestQueueNamesNoFolder(t *testing.T) {
	s := New(t.TempDir())
	names, err := s.QueueNames()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if names != nil {
		t.Fatalf("expected nil, got %v", names)
	}
}

func TestQueueNamesLists(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"07_Reading/queue/2026-01-01-alpha.md": "content-a",
		"07_Reading/queue/2026-01-02-beta.md":  "content-b",
		"07_Reading/queue/notes.txt":            "not an md",
	})
	s := New(root)
	names, err := s.QueueNames()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(names) != 3 {
		t.Fatalf("got %d names, want 3: %v", len(names), names)
	}
	got := make(map[string]bool, len(names))
	for _, n := range names {
		got[n] = true
	}
	for _, want := range []string{"2026-01-01-alpha.md", "2026-01-02-beta.md", "notes.txt"} {
		if !got[want] {
			t.Errorf("missing %q in %v", want, names)
		}
	}
}

// ── CreateQueueFile ──────────────────────────────────────────────────────────

func TestCreateQueueFileWritesNew(t *testing.T) {
	s := New(t.TempDir())
	name := "2026-01-01-test.md"
	content := "---\nkind: reading-item\n---\n"
	if err := s.CreateQueueFile(name, content); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(s.Root, "07_Reading", "queue", name))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != content {
		t.Fatalf("file content = %q, want %q", got, content)
	}
}

func TestCreateQueueFileCreatesQueueDir(t *testing.T) {
	// CreateQueueFile must create the queue directory when it does not exist.
	s := New(t.TempDir())
	if err := s.CreateQueueFile("2026-01-01-new.md", "hello"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.Root, "07_Reading", "queue")); err != nil {
		t.Fatal("queue dir not created")
	}
}

func TestCreateQueueFileRefusesOverwrite(t *testing.T) {
	root := t.TempDir()
	name := "2026-01-01-dup.md"
	writeTree(t, root, map[string]string{
		"07_Reading/queue/" + name: "original",
	})
	s := New(root)
	err := s.CreateQueueFile(name, "replacement")
	if !errors.Is(err, os.ErrExist) {
		t.Fatalf("want os.ErrExist, got %v", err)
	}
	// Original file must be untouched.
	got, _ := os.ReadFile(filepath.Join(root, "07_Reading", "queue", name))
	if string(got) != "original" {
		t.Fatalf("file was modified: %q", got)
	}
}

func TestCreateQueueFileInvalidNames(t *testing.T) {
	s := New(t.TempDir())
	// Pre-create the queue dir so the test focuses on name validation.
	if err := os.MkdirAll(filepath.Join(s.Root, "07_Reading", "queue"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"../x.md", // path traversal
		"a/b.md",  // subdirectory component
		"",        // empty
		".md",     // no base before extension
		"noext",   // no .md extension
		"x.md\n",  // embedded newline
	} {
		if err := s.CreateQueueFile(name, "content"); err == nil {
			t.Errorf("CreateQueueFile(%q) accepted, want error", name)
		}
	}
}

// ── NewsletterSeen / SaveNewsletterSeen ──────────────────────────────────────

func TestNewsletterSeenAbsent(t *testing.T) {
	s := New(t.TempDir())
	got, err := s.NewsletterSeen()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "" {
		t.Fatalf("got %q, want empty string", got)
	}
}

func TestNewsletterSeenRoundTrip(t *testing.T) {
	s := New(t.TempDir())
	// Use a JSON-like string without shell-special characters.
	content := "seen:id1,id2"
	if err := s.SaveNewsletterSeen(content); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, err := s.NewsletterSeen()
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if got != content {
		t.Fatalf("got %q, want %q", got, content)
	}
}

func TestNewsletterSeenReplace(t *testing.T) {
	s := New(t.TempDir())
	if err := s.SaveNewsletterSeen("first"); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveNewsletterSeen("second"); err != nil {
		t.Fatal(err)
	}
	got, err := s.NewsletterSeen()
	if err != nil {
		t.Fatal(err)
	}
	if got != "second" {
		t.Fatalf("got %q, want %q", got, "second")
	}
}

// ── ReferenceText ─────────────────────────────────────────────────────────────

func TestReferenceTextNewsletterSendersAbsent(t *testing.T) {
	s := New(t.TempDir())
	got, err := s.ReferenceText("newsletter_senders.md")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "" {
		t.Fatalf("got %q, want empty string", got)
	}
}

func TestReferenceTextInterestsAbsent(t *testing.T) {
	s := New(t.TempDir())
	got, err := s.ReferenceText("interests.md")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "" {
		t.Fatalf("got %q, want empty string", got)
	}
}

func TestReferenceTextReadsNewsletterSenders(t *testing.T) {
	root := t.TempDir()
	content := "sender1@example.com\nsender2@example.com\n"
	writeTree(t, root, map[string]string{
		"06_Reference/newsletter_senders.md": content,
	})
	s := New(root)
	got, err := s.ReferenceText("newsletter_senders.md")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != content {
		t.Fatalf("got %q, want %q", got, content)
	}
}

func TestReferenceTextReadsInterests(t *testing.T) {
	root := t.TempDir()
	content := "- Security\n- AI safety\n"
	writeTree(t, root, map[string]string{
		"06_Reference/interests.md": content,
	})
	s := New(root)
	got, err := s.ReferenceText("interests.md")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != content {
		t.Fatalf("got %q, want %q", got, content)
	}
}

func TestReferenceTextRefusesOtherNames(t *testing.T) {
	s := New(t.TempDir())
	for _, name := range []string{
		"reading_sources.md",
		"../07_Reading/x.md",
		"",
		"newsletter_senders.md.bak",
		"interests.md.bak",
	} {
		got, err := s.ReferenceText(name)
		if err == nil {
			t.Errorf("ReferenceText(%q) returned %q, want error", name, got)
		}
	}
}

// ── RawURLs ───────────────────────────────────────────────────────────────────

func TestRawURLsEmptyVault(t *testing.T) {
	s := New(t.TempDir())
	urls, err := s.RawURLs()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(urls) != 0 {
		t.Fatalf("got %v, want empty map", urls)
	}
}

func TestRawURLsCollectsFromAllDirs(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"07_Reading/queue/2026-01-01-q.md":   "---\nurl: \"https://example.org/queue\"\n---\n",
		"07_Reading/saved/2026-01-01-s.md":   "---\nurl: \"https://example.org/saved\"\n---\n",
		"07_Reading/archive/2026-01-01-a.md": "---\nurl: \"https://example.org/archive\"\n---\n",
	})
	s := New(root)
	urls, err := s.RawURLs()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, want := range []string{
		"https://example.org/queue",
		"https://example.org/saved",
		"https://example.org/archive",
	} {
		if !urls[want] {
			t.Errorf("missing URL %q in %v", want, urls)
		}
	}
}

func TestRawURLsKeepsFragment(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"07_Reading/queue/2026-01-01-frag.md": "---\nurl: \"https://example.org/story#section-2\"\n---\n",
	})
	s := New(root)
	urls, err := s.RawURLs()
	if err != nil {
		t.Fatal(err)
	}
	if !urls["https://example.org/story#section-2"] {
		t.Fatalf("fragment not kept; got %v", urls)
	}
	// NormURL (used by Seen) strips the fragment; RawURLs must not.
	if urls["https://example.org/story"] {
		t.Fatal("fragment was stripped unexpectedly")
	}
}

func TestRawURLsIgnoresDirectories(t *testing.T) {
	root := t.TempDir()
	// A directory whose name ends in .md must be skipped.
	subdir := filepath.Join(root, "07_Reading", "queue", "2026-01-01-dir.md")
	if err := os.MkdirAll(subdir, 0o755); err != nil {
		t.Fatal(err)
	}
	s := New(root)
	urls, err := s.RawURLs()
	if err != nil {
		t.Fatal(err)
	}
	if len(urls) != 0 {
		t.Fatalf("directory was treated as a file; got %v", urls)
	}
}

func TestRawURLsIgnoresNonMDFiles(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"07_Reading/queue/notes.txt": "url: \"https://example.org/txt\"\n",
		"07_Reading/queue/item.json": "url: \"https://example.org/json\"\n",
	})
	s := New(root)
	urls, err := s.RawURLs()
	if err != nil {
		t.Fatal(err)
	}
	if urls["https://example.org/txt"] || urls["https://example.org/json"] {
		t.Fatal("non-.md files were included")
	}
}

func TestRawURLsIgnoresURLPast2048Bytes(t *testing.T) {
	root := t.TempDir()
	// Place the url: line just past the 2048-byte truncation point.
	padding := strings.Repeat("x", 2048) + "\n"
	content := padding + "url: \"https://example.org/toolate\"\n"
	writeTree(t, root, map[string]string{
		"07_Reading/queue/2026-01-01-long.md": content,
	})
	s := New(root)
	urls, err := s.RawURLs()
	if err != nil {
		t.Fatal(err)
	}
	if urls["https://example.org/toolate"] {
		t.Fatal("url: line past 2048 bytes was included")
	}
}

func TestRawURLsURLWithin2048Bytes(t *testing.T) {
	root := t.TempDir()
	// url: line near the top; long body afterwards.
	content := "---\nurl: \"https://example.org/early\"\n---\n" + strings.Repeat("y", 3000)
	writeTree(t, root, map[string]string{
		"07_Reading/queue/2026-01-01-within.md": content,
	})
	s := New(root)
	urls, err := s.RawURLs()
	if err != nil {
		t.Fatal(err)
	}
	if !urls["https://example.org/early"] {
		t.Fatal("url: line within first 2048 bytes was missed")
	}
}

func TestRawURLsAddsDiscardedURLs(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"07_Reading/discarded_urls.txt": "https://example.org/disc1\nhttps://example.org/disc2\n\n",
	})
	s := New(root)
	urls, err := s.RawURLs()
	if err != nil {
		t.Fatal(err)
	}
	if !urls["https://example.org/disc1"] || !urls["https://example.org/disc2"] {
		t.Fatalf("discarded URLs missing; got %v", urls)
	}
	// Empty lines must not be inserted as keys.
	if urls[""] {
		t.Fatal("empty string added from discarded_urls.txt")
	}
}

func TestRawURLsMissingDiscardedURLs(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"07_Reading/queue/2026-01-01-q.md": "---\nurl: \"https://example.org/q\"\n---\n",
	})
	// discarded_urls.txt intentionally absent; must not cause an error.
	s := New(root)
	urls, err := s.RawURLs()
	if err != nil {
		t.Fatalf("unexpected error when discarded_urls.txt is absent: %v", err)
	}
	if !urls["https://example.org/q"] {
		t.Fatal("queue URL missing when discarded_urls.txt absent")
	}
}

func TestRawURLsMissingAllFolders(t *testing.T) {
	// Completely empty vault (no 07_Reading at all).
	s := New(t.TempDir())
	urls, err := s.RawURLs()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(urls) != 0 {
		t.Fatalf("want empty map, got %v", urls)
	}
}
