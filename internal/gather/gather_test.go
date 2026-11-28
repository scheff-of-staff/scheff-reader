package gather

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/scheff-of-staff/scheff-reader/internal/forager"
	"github.com/scheff-of-staff/scheff-reader/internal/store"
)

const parity = "../store/testdata/parity"

var fixedNow = time.Date(2026, 11, 22, 10, 0, 0, 0, time.UTC)

// fakes.json is written by gen.js; the JavaScript run used the same.
type fakeData struct {
	Feeds map[string]string `json:"feeds"`
	Web   map[string]struct {
		forager.Result
		Error string `json:"error"`
	} `json:"web"`
	Seeds forager.Result  `json:"seeds"`
	LLM   json.RawMessage `json:"llm"`
}

type fakeForager struct {
	data  fakeData
	calls []forager.Request
}

func (f *fakeForager) Gather(_ context.Context, req forager.Request) (*forager.Result, error) {
	f.calls = append(f.calls, req)
	if len(req.Seeds) > 0 {
		r := f.data.Seeds
		return &r, nil
	}
	w, ok := f.data.Web[req.Queries[0]]
	if !ok {
		return &forager.Result{}, nil
	}
	if w.Error != "" {
		return nil, errors.New(w.Error)
	}
	r := w.Result
	return &r, nil
}

type llmCall struct {
	System, User string
	MaxTokens    int
}

type fakeModel struct {
	reply json.RawMessage
	err   error
	calls []llmCall
}

func (m *fakeModel) JSON(_ context.Context, system, user string, maxTokens int, out any) error {
	m.calls = append(m.calls, llmCall{system, user, maxTokens})
	if m.err != nil {
		return m.err
	}
	return json.Unmarshal(m.reply, out)
}

type fakeFeeds struct {
	feeds map[string]string
	calls []string
}

func (f *fakeFeeds) Get(_ context.Context, url string) (int, string, error) {
	f.calls = append(f.calls, url)
	if t, ok := f.feeds[url]; ok {
		return 200, t, nil
	}
	return 404, "not found", nil
}

func readTree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, _ := os.ReadFile(p)
		rel, _ := filepath.Rel(root, p)
		out[filepath.ToSlash(rel)] = string(b)
		return nil
	})
	return out
}

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, c := range files {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func loadFakes(t *testing.T) fakeData {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(parity, "gather_full", "fakes.json"))
	if err != nil {
		t.Fatal(err)
	}
	var d fakeData
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

// setup builds a vault from base/ (+ gather_full/over/) and a Gatherer
// wired to the fakes.
func setup(t *testing.T) (*Gatherer, string, *fakeForager, *fakeModel, *fakeFeeds) {
	t.Helper()
	root := t.TempDir()
	writeTree(t, root, readTree(t, filepath.Join(parity, "base")))
	writeTree(t, root, readTree(t, filepath.Join(parity, "gather_full", "over")))
	st := store.New(root)
	st.Now = func() time.Time { return fixedNow }
	d := loadFakes(t)
	ff := &fakeForager{data: d}
	fm := &fakeModel{reply: d.LLM}
	fe := &fakeFeeds{feeds: d.Feeds}
	g := &Gatherer{Store: st, Forager: ff, Model: fm, Feeds: fe, Now: func() time.Time { return fixedNow }}
	return g, root, ff, fm, fe
}

// TestParityFullRun: the same scenario the workflow's own JavaScript
// ran (gen.js gather_full) must leave the same vault, write the same
// state, and send the same requests.
func TestParityFullRun(t *testing.T) {
	g, root, ff, fm, fe := setup(t)
	stats, err := g.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	want := readTree(t, filepath.Join(parity, "gather_full", "out"))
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
		if want[k] != got[k] {
			t.Errorf("%s differs\n--- want\n%s\n--- got\n%s", k, want[k], got[k])
		}
	}

	var golden struct {
		Returned map[string]any `json:"returned"`
		Captured struct {
			Requests []struct{ URL string } `json:"requests"`
			LLM      []llmCall              `json:"llm"`
			Gathers  []json.RawMessage      `json:"gathers"`
		} `json:"captured"`
	}
	b, _ := os.ReadFile(filepath.Join(parity, "gather_full", "result.json"))
	if err := json.Unmarshal(b, &golden); err != nil {
		t.Fatal(err)
	}
	if stats.Added != int(golden.Returned["added"].(float64)) || stats.Aged != int(golden.Returned["aged"].(float64)) {
		t.Errorf("stats = %+v, want %v", stats, golden.Returned)
	}

	var feedURLs []string
	for _, r := range golden.Captured.Requests {
		feedURLs = append(feedURLs, r.URL)
	}
	if !reflect.DeepEqual(fe.calls, feedURLs) {
		t.Errorf("feeds fetched = %v\nwant %v", fe.calls, feedURLs)
	}
	if len(fm.calls) != 1 || len(golden.Captured.LLM) != 1 {
		t.Fatalf("model calls = %d (want 1)", len(fm.calls))
	}
	if fm.calls[0] != golden.Captured.LLM[0] {
		t.Errorf("model call differs\n--- want\n%+v\n--- got\n%+v", golden.Captured.LLM[0], fm.calls[0])
	}
	if len(ff.calls) != len(golden.Captured.Gathers) {
		t.Fatalf("forager calls = %d, want %d", len(ff.calls), len(golden.Captured.Gathers))
	}
	for i, raw := range golden.Captured.Gathers {
		var w, g any
		_ = json.Unmarshal(raw, &w)
		gb, _ := json.Marshal(ff.calls[i])
		_ = json.Unmarshal(gb, &g)
		if !reflect.DeepEqual(w, g) {
			t.Errorf("forager call %d differs\n--- want\n%s\n--- got\n%s", i, raw, gb)
		}
	}
}

func TestRotationOverTwentyInterests(t *testing.T) {
	g, root, ff, _, _ := setup(t)
	var b strings.Builder
	b.WriteString("---\ntype: reference\n---\n\n")
	for i := 1; i <= 25; i++ {
		fmt.Fprintf(&b, "- Topic %02d\n", i)
	}
	writeTree(t, root, map[string]string{"06_Reference/interests.md": b.String(), "06_Reference/reading_sources.md": ""})
	stats, err := g.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// day = floor(now/86400000); start = day*20 % 25.
	day := fixedNow.UnixMilli() / 86400000
	start := int((day * 20) % 25)
	if stats.InterestsSearched != 20 || len(ff.calls) != 20 {
		t.Fatalf("searched %d, calls %d", stats.InterestsSearched, len(ff.calls))
	}
	if want := fmt.Sprintf("Topic %02d", start+1); ff.calls[0].Queries[0] != want {
		t.Fatalf("first query %q, want %q", ff.calls[0].Queries[0], want)
	}
}

func TestCapsTwelveNewAndThreePerInterest(t *testing.T) {
	g, root, ff, _, _ := setup(t)
	writeTree(t, root, map[string]string{"06_Reference/reading_sources.md": ""})
	ff.data.Web = map[string]struct {
		forager.Result
		Error string `json:"error"`
	}{}
	for _, interest := range []string{"Security", "AI safety", "Space", "Particle accelerators"} {
		var docs []forager.Doc
		for i := 0; i < 6; i++ {
			d := forager.Doc{Title: fmt.Sprintf("%s %d", interest, i), Weight: 0.9}
			d.Source.URL = fmt.Sprintf("https://x.example/%s/%d", strings.ReplaceAll(interest, " ", "-"), i)
			docs = append(docs, d)
		}
		ff.data.Web[interest] = struct {
			forager.Result
			Error string `json:"error"`
		}{Result: forager.Result{Docs: docs}}
	}
	stats, err := g.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats.Added != 12 {
		t.Fatalf("added %d, want 12 (3 per interest x 4)", stats.Added)
	}
}

func TestWithoutModelRSSIsSkippedWebStillRuns(t *testing.T) {
	g, _, ff, _, _ := setup(t)
	g.Model = nil
	stats, err := g.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats.RSSMatched != 0 || len(ff.calls) != 4 {
		t.Fatalf("rss matched %d, forager calls %d", stats.RSSMatched, len(ff.calls))
	}
	if !containsPrefix(stats.Errors, "rss classify: no model configured") {
		t.Fatalf("errors = %q", stats.Errors)
	}
}

func TestWithoutForagerWebIsSkippedRSSStillClassifies(t *testing.T) {
	g, _, _, fm, _ := setup(t)
	g.Forager = nil
	stats, err := g.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats.WebCandidates != 0 || len(fm.calls) != 1 || stats.Added != 2 {
		t.Fatalf("web %d, model calls %d, added %d", stats.WebCandidates, len(fm.calls), stats.Added)
	}
	if !containsPrefix(stats.Errors, "web: no forager configured") {
		t.Fatalf("errors = %q", stats.Errors)
	}
}

func TestModelErrorRecorded(t *testing.T) {
	g, _, _, fm, _ := setup(t)
	fm.err = errors.New("llm HTTP 500: down")
	stats, err := g.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !containsPrefix(stats.Errors, "rss classify: llm HTTP 500: down") {
		t.Fatalf("errors = %q", stats.Errors)
	}
}

func TestTitlesWithNewlinesAreFolded(t *testing.T) {
	g, root, ff, _, _ := setup(t)
	writeTree(t, root, map[string]string{"06_Reference/reading_sources.md": ""})
	d := forager.Doc{Title: "Line one\n  line two", Weight: 0.9}
	d.Source.URL = "https://x.example/nl"
	ff.data.Web = map[string]struct {
		forager.Result
		Error string `json:"error"`
	}{"Security": {Result: forager.Result{Docs: []forager.Doc{d}}}}
	if _, err := g.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(root, "07_Reading/queue/2026-11-22-line-one-line-two.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "\n## Line one line two\n") {
		t.Fatalf("heading not folded:\n%s", b)
	}
}

func TestStateWritten(t *testing.T) {
	g, _, _, _, _ := setup(t)
	if _, err := g.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	st, err := g.Store.GatherState()
	if err != nil || st.LastRun != "2026-11-22T10:00:00.000Z" || st.LegacyImported != "2026-11-16T02:54:51.117Z" || st.LastStats == nil {
		t.Fatalf("state = %+v %v", st, err)
	}
}

func TestRunRespectsCancellation(t *testing.T) {
	g, _, _, _, _ := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := g.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

func containsPrefix(list []string, p string) bool {
	for _, s := range list {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}
