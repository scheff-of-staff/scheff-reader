package newsletter

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/scheff-of-staff/scheff-reader/internal/store"
)

const parity = "../store/testdata/parity"

var fixedNow = time.Date(2026, 11, 22, 10, 0, 0, 0, time.UTC)

type gmailPart struct {
	MimeType string `json:"mimeType"`
	Body     struct {
		Data string `json:"data"`
	} `json:"body"`
}

type gmailMsg struct {
	ID      string `json:"id"`
	Payload struct {
		Headers []struct{ Name, Value string } `json:"headers"`
		Parts   []gmailPart                    `json:"parts"`
	} `json:"payload"`
}

// toMessage decodes a Gmail payload the way intake's transport does:
// first text/plain and first text/html part.
func toMessage(t *testing.T, g gmailMsg) Message {
	t.Helper()
	m := Message{ID: g.ID}
	for _, h := range g.Payload.Headers {
		switch strings.ToLower(h.Name) {
		case "from":
			m.From = h.Value
		case "subject":
			m.Subject = h.Value
		}
	}
	for _, p := range g.Payload.Parts {
		b, err := base64.RawURLEncoding.DecodeString(p.Body.Data)
		if err != nil {
			t.Fatal(err)
		}
		if p.MimeType == "text/plain" && m.TextPlain == "" {
			m.TextPlain = string(b)
		}
		if p.MimeType == "text/html" && m.TextHTML == "" {
			m.TextHTML = string(b)
		}
	}
	return m
}

type fakeModel struct {
	replies map[string]json.RawMessage
	calls   []struct{ System, User string }
	max     []int
}

var subjRe = regexp.MustCompile(`\nSUBJECT: (.*)\n`)

func (f *fakeModel) JSON(_ context.Context, system, user string, maxTokens int, out any) error {
	f.calls = append(f.calls, struct{ System, User string }{system, user})
	f.max = append(f.max, maxTokens)
	subj := ""
	if m := subjRe.FindStringSubmatch(user); m != nil {
		subj = m[1]
	}
	if subj == "Broken" {
		return errors.New("llm HTTP 500: upstream down")
	}
	r, ok := f.replies[subj]
	if !ok {
		r = json.RawMessage(`{"stories":[]}`)
	}
	return json.Unmarshal(r, out)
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
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func setup(t *testing.T) (*Processor, string, []Message, *fakeModel) {
	t.Helper()
	root := t.TempDir()
	writeTree(t, root, readTree(t, filepath.Join(parity, "base")))
	writeTree(t, root, readTree(t, filepath.Join(parity, "newsletter", "over")))
	var fakes struct {
		Messages []gmailMsg                 `json:"messages"`
		LLM      map[string]json.RawMessage `json:"llm"`
	}
	b, err := os.ReadFile(filepath.Join(parity, "newsletter", "fakes.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &fakes); err != nil {
		t.Fatal(err)
	}
	var msgs []Message
	for _, g := range fakes.Messages {
		msgs = append(msgs, toMessage(t, g))
	}
	st := store.New(root)
	fm := &fakeModel{replies: fakes.LLM}
	return &Processor{Store: st, Model: fm, Now: func() time.Time { return fixedNow }}, root, msgs, fm
}

func TestParityNewsletter(t *testing.T) {
	p, root, msgs, fm := setup(t)
	results, err := p.Process(context.Background(), msgs...)
	if err != nil {
		t.Fatal(err)
	}

	want := readTree(t, filepath.Join(parity, "newsletter", "out"))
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
		Returned []map[string]any `json:"returned"`
		Captured struct {
			LLM []struct{ System, User string } `json:"llm"`
		} `json:"captured"`
	}
	b, _ := os.ReadFile(filepath.Join(parity, "newsletter", "result.json"))
	if err := json.Unmarshal(b, &golden); err != nil {
		t.Fatal(err)
	}
	gotResults, _ := json.Marshal(results)
	var gotList []map[string]any
	_ = json.Unmarshal(gotResults, &gotList)
	wantJSON, _ := json.Marshal(golden.Returned)
	gotJSON, _ := json.Marshal(gotList)
	if string(wantJSON) != string(gotJSON) {
		t.Errorf("results differ\n--- want\n%s\n--- got\n%s", wantJSON, gotJSON)
	}
	if len(fm.calls) != len(golden.Captured.LLM) {
		t.Fatalf("model calls %d, want %d", len(fm.calls), len(golden.Captured.LLM))
	}
	for i := range fm.calls {
		if fm.calls[i] != golden.Captured.LLM[i] {
			t.Errorf("model call %d differs\n--- want\n%+v\n--- got\n%+v", i, golden.Captured.LLM[i], fm.calls[i])
		}
		if fm.max[i] != 2500 {
			t.Errorf("max tokens %d", fm.max[i])
		}
	}
}

func TestSeenIDIsNotReprocessed(t *testing.T) {
	p, _, msgs, fm := setup(t)
	if _, err := p.Process(context.Background(), msgs[0]); err != nil {
		t.Fatal(err)
	}
	seen, err := p.Seen(msgs[0].ID)
	if err != nil || !seen {
		t.Fatalf("seen = %v %v", seen, err)
	}
	if seen, _ := p.Seen("never"); seen {
		t.Fatal("unknown id reported seen")
	}
	if len(fm.calls) != 1 {
		t.Fatalf("calls %d", len(fm.calls))
	}
}

func TestNoModelIsAnError(t *testing.T) {
	p, _, msgs, _ := setup(t)
	p.Model = nil
	if _, err := p.Process(context.Background(), msgs[0]); !errors.Is(err, ErrNoModel) {
		t.Fatalf("err = %v", err)
	}
}

func TestStoryFilesNeverOverwrite(t *testing.T) {
	p, root, msgs, _ := setup(t)
	pre := filepath.Join(root, "07_Reading/queue/2026-11-22-story-one-rewritten.md")
	writeTree(t, root, map[string]string{"07_Reading/queue/2026-11-22-story-one-rewritten.md": "existing"})
	if _, err := p.Process(context.Background(), msgs[0]); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(pre); string(b) != "existing" {
		t.Fatal("an existing queue file was overwritten")
	}
}
