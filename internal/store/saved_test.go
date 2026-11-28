package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// savedRequests are the requests the n8n code recorded just before it
// wrote each file (capture's link branch, the brief's links): what the
// new workflows send to POST /api/v1/saved.
func savedRequests(t *testing.T, name string) []SaveRequest {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(parityDir, name, "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		Requests []SaveRequest `json:"requests"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	if len(r.Requests) == 0 {
		t.Fatal("no recorded requests")
	}
	return r.Requests
}

func TestParitySavedCapture(t *testing.T) {
	s, root := scenarioStore(t, "saved_capture")
	for _, req := range savedRequests(t, "saved_capture") {
		if _, created, err := s.SaveLink(req); err != nil || !created {
			t.Fatalf("%s: created %v err %v", req.URL, created, err)
		}
	}
	requireTree(t, "saved_capture", root)
}

// The brief named every file after the first with a running -1, -2, …
// whether or not it clashed; the reader adds a suffix only on a clash.
// Contents must match exactly.
func TestParitySavedBrief(t *testing.T) {
	s, root := scenarioStore(t, "saved_brief")
	for _, req := range savedRequests(t, "saved_brief") {
		if _, created, err := s.SaveLink(req); err != nil || !created {
			t.Fatalf("%s: created %v err %v", req.URL, created, err)
		}
	}
	contents := func(tree map[string]string) []string {
		var out []string
		for _, v := range tree {
			out = append(out, v)
		}
		sort.Strings(out)
		return out
	}
	want := contents(readTree(t, filepath.Join(parityDir, "saved_brief", "out")))
	got := contents(readTree(t, root))
	if strings.Join(want, "\x00") != strings.Join(got, "\x00") {
		t.Fatalf("contents differ\nwant %q\ngot  %q", want, got)
	}
	for name := range readTree(t, filepath.Join(root, "07_Reading", "saved")) {
		if name != "2026-11-05-gamma.md" && !strings.HasPrefix(name, "2026-11-22-brief-") {
			t.Errorf("brief file named %s", name)
		}
	}
	if !exists(filepath.Join(root, "07_Reading/saved/2026-11-22-brief-brief-link.md")) {
		t.Error("expected 2026-11-22-brief-brief-link.md (no running suffix)")
	}
}

func TestSaveLinkDedupesByURL(t *testing.T) {
	s, root := scenarioStore(t, "saved_capture")
	name, created, err := s.SaveLink(SaveRequest{URL: "https://example.org/gamma", Title: "Again", Source: "brief", SourceBrief: "b.md", Reason: "r"})
	if err != nil || created || name != "2026-11-05-gamma.md" {
		t.Fatalf("name %q created %v err %v", name, created, err)
	}
	if len(readTree(t, filepath.Join(root, "07_Reading", "saved"))) != 1 {
		t.Fatal("a file was written")
	}
}

func TestSaveLinkNeverOverwrites(t *testing.T) {
	s, root := scenarioStore(t, "saved_capture")
	req := SaveRequest{URL: "https://example.org/one", Title: "Same title", Source: "capture", CaptureSource: "capture-webhook", OriginalText: "x"}
	first, _, err := s.SaveLink(req)
	if err != nil {
		t.Fatal(err)
	}
	req.URL = "https://example.org/two"
	second, created, err := s.SaveLink(req)
	if err != nil || !created || first != "2026-11-22-same-title.md" || second != "2026-11-22-same-title-2.md" {
		t.Fatalf("first %q second %q created %v err %v", first, second, created, err)
	}
	if !strings.Contains(readTree(t, root)["07_Reading/saved/"+first], "https://example.org/one") {
		t.Fatal("first file overwritten")
	}
}

// Capture text can come from email (untrusted). Folding newlines keeps a
// crafted text from planting front-matter lines a line-based reader
// would take as keys, and keeps the heading on one line.
func TestSaveLinkFoldsMultiLineText(t *testing.T) {
	s, root := scenarioStore(t, "saved_capture")
	name, _, err := s.SaveLink(SaveRequest{URL: "https://example.org/m", Title: "From: a\nSubject: b\n\n — c",
		Source: "capture", CaptureSource: "capture-email", SourceEmailID: "18c0ffee",
		OriginalText: "From: a\nkind: reading-item\nurl: \"https://evil.example\"\n\nhttps://example.org/m"})
	if err != nil {
		t.Fatal(err)
	}
	got := readTree(t, root)["07_Reading/saved/"+name]
	fm, rest, _ := strings.Cut(strings.TrimPrefix(got, "---\n"), "\n---\n")
	if strings.Count(fm, "\n") != 9 || strings.Contains(fm, "\nkind: reading-item") || strings.Contains(fm, "\nurl: \"https://evil") {
		t.Fatalf("front matter:\n%s", fm)
	}
	if !strings.HasPrefix(rest, "\n## From: a Subject: b — c\n") {
		t.Fatalf("heading: %q", rest)
	}
	if fmGet(fm, "url") != "https://example.org/m" {
		t.Fatalf("url %q", fmGet(fm, "url"))
	}
}

func TestSaveLinkValidation(t *testing.T) {
	s, _ := scenarioStore(t, "saved_capture")
	ok := SaveRequest{URL: "https://example.org/v", Title: "T", Source: "capture", CaptureSource: "capture-webhook", OriginalText: "t"}
	okBrief := SaveRequest{URL: "https://example.org/v", Title: "T", Source: "brief", SourceBrief: "2026-11-22-brief.md", Reason: "r"}
	bad := map[string]SaveRequest{}
	with := func(base SaveRequest, f func(*SaveRequest)) SaveRequest { f(&base); return base }
	bad["no url"] = with(ok, func(r *SaveRequest) { r.URL = "" })
	bad["ftp url"] = with(ok, func(r *SaveRequest) { r.URL = "ftp://example.org/x" })
	bad["javascript url"] = with(ok, func(r *SaveRequest) { r.URL = "javascript:alert(1)" })
	bad["space in url"] = with(ok, func(r *SaveRequest) { r.URL = "https://example.org/a b" })
	bad["long url"] = with(ok, func(r *SaveRequest) { r.URL = "https://example.org/" + strings.Repeat("a", 2100) })
	bad["no title"] = with(ok, func(r *SaveRequest) { r.Title = " \n " })
	bad["long title"] = with(ok, func(r *SaveRequest) { r.Title = strings.Repeat("t", 301) })
	bad["unknown source"] = with(ok, func(r *SaveRequest) { r.Source = "web" })
	bad["bad capture source"] = with(ok, func(r *SaveRequest) { r.CaptureSource = "capture-evil\nkind: x" })
	bad["bad email id"] = with(ok, func(r *SaveRequest) { r.SourceEmailID = "../x" })
	bad["huge text"] = with(ok, func(r *SaveRequest) { r.OriginalText = strings.Repeat("x", 20001) })
	bad["capture with brief field"] = with(ok, func(r *SaveRequest) { r.Reason = "r" })
	bad["brief with capture field"] = with(okBrief, func(r *SaveRequest) { r.OriginalText = "t" })
	bad["bad brief name"] = with(okBrief, func(r *SaveRequest) { r.SourceBrief = "../../etc/passwd" })
	bad["long reason"] = with(okBrief, func(r *SaveRequest) { r.Reason = strings.Repeat("r", 401) })
	for name, req := range bad {
		if _, _, err := s.SaveLink(req); !errors.Is(err, ErrInvalidSave) {
			t.Errorf("%s: err %v", name, err)
		}
	}
	for _, req := range []SaveRequest{ok, with(okBrief, func(r *SaveRequest) { r.URL = "https://example.org/w" })} {
		if _, _, err := s.SaveLink(req); err != nil {
			t.Errorf("valid request refused: %v", err)
		}
	}
}
