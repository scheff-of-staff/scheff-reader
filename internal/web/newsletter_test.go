package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/scheff-of-staff/scheff-reader/internal/newsletter"
	"github.com/scheff-of-staff/scheff-reader/internal/store"
)

const testIntakeToken = "intake-token-0123456789abcd"

type countingModel struct {
	calls atomic.Int32
	fail  bool
}

func (m *countingModel) JSON(_ context.Context, _, _ string, _ int, out any) error {
	m.calls.Add(1)
	if m.fail {
		return errors.New("llm HTTP 500: down")
	}
	return json.Unmarshal([]byte(`{"stories":[{"title":"A real story","highlight":"Something happened.","url":"https://example.org/story","score":8,"interest":""}]}`), out)
}

func newNewsletterEnv(t *testing.T, model newsletter.Model) *env {
	t.Helper()
	root := t.TempDir()
	copyTree(t, "../store/testdata/parity/base", root)
	writeTestFile(t, root, "06_Reference/newsletter_senders.md", "- news.example\n")
	st := store.New(root)
	p := &newsletter.Processor{Store: st, Model: model, Now: func() time.Time { return testNow }}
	h, err := New(Config{Store: st, Token: testToken, APIToken: testAPIToken, IntakeToken: testIntakeToken, Newsletter: p, Now: func() time.Time { return testNow }})
	if err != nil {
		t.Fatal(err)
	}
	return &env{t: t, root: root, st: st, h: h}
}

func postNewsletter(e *env, bearer, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/api/v1/newsletter", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

var goodNewsletter = `{"id":"18c0ffee","from":"Weekly <issue@news.example>","subject":"This week","text_plain":"` + strings.Repeat("Story text. ", 30) + `(https://example.org/story)"}`

func TestNewsletterAPITokens(t *testing.T) {
	e := newNewsletterEnv(t, &countingModel{})
	for name, bearer := range map[string]string{"none": "", "sign-in": testToken, "gather API": testAPIToken, "wrong": "nope-nope-nope-nope"} {
		if rec := postNewsletter(e, bearer, goodNewsletter); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s token: %d", name, rec.Code)
		}
	}
	// The intake token opens nothing else.
	for _, p := range []string{"/api/v1/gather", "/api/v1/gather/status", "/", "/api/item"} {
		req := httptest.NewRequest("POST", p, nil)
		if strings.HasSuffix(p, "status") || p == "/" {
			req = httptest.NewRequest("GET", p, nil)
		}
		req.Header.Set("Authorization", "Bearer "+testIntakeToken)
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		if rec.Code == http.StatusOK || rec.Code == http.StatusAccepted {
			t.Errorf("intake token opened %s (%d)", p, rec.Code)
		}
	}
}

func TestNewsletterAPIProcessesOnce(t *testing.T) {
	m := &countingModel{}
	e := newNewsletterEnv(t, m)
	rec := postNewsletter(e, testIntakeToken, goodNewsletter)
	if rec.Code != http.StatusOK {
		t.Fatalf("first: %d %s", rec.Code, rec.Body)
	}
	var got map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if got["result"] != "included" || got["added"] != float64(1) || got["sender"] != "issue@news.example" {
		t.Fatalf("first result %v", got)
	}
	rec = postNewsletter(e, testIntakeToken, goodNewsletter)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"already seen"`) {
		t.Fatalf("second: %d %s", rec.Code, rec.Body)
	}
	if m.calls.Load() != 1 {
		t.Fatalf("model called %d times", m.calls.Load())
	}
}

func TestNewsletterAPIModelErrorIsRecorded(t *testing.T) {
	e := newNewsletterEnv(t, &countingModel{fail: true})
	rec := postNewsletter(e, testIntakeToken, goodNewsletter)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"error: llm HTTP 500`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestNewsletterAPIRejectsBadInput(t *testing.T) {
	e := newNewsletterEnv(t, &countingModel{})
	for name, body := range map[string]string{
		"not json":      `nope`,
		"no id":         `{"from":"a@news.example","text_plain":"x"}`,
		"bad id":        `{"id":"../../x","from":"a@news.example"}`,
		"unknown field": `{"id":"abc","from":"a@news.example","bcc":"x"}`,
		"huge subject":  `{"id":"abc","from":"a@news.example","subject":"` + strings.Repeat("s", 2001) + `"}`,
		"two objects":   `{"id":"abc"}{"id":"def"}`,
	} {
		if rec := postNewsletter(e, testIntakeToken, body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	big := `{"id":"abc","from":"a@news.example","text_html":"` + strings.Repeat("x", 4<<20) + `"}`
	if rec := postNewsletter(e, testIntakeToken, big); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("4 MB+ body: %d", rec.Code)
	}
}

func TestNewsletterAPINoModel(t *testing.T) {
	e := newNewsletterEnv(t, nil)
	if rec := postNewsletter(e, testIntakeToken, goodNewsletter); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("%d", rec.Code)
	}
}

func TestNewsletterAPIOffWithoutToken(t *testing.T) {
	root := t.TempDir()
	st := store.New(root)
	h, err := New(Config{Store: st, Token: testToken, Newsletter: &newsletter.Processor{Store: st}})
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, root: root, st: st, h: h}
	if rec := postNewsletter(e, testToken, goodNewsletter); rec.Code != http.StatusNotFound && rec.Code != http.StatusUnauthorized {
		t.Fatalf("%d", rec.Code)
	}
}

func TestIntakeTokenMustDiffer(t *testing.T) {
	st := store.New(t.TempDir())
	for _, c := range []Config{
		{Store: st, Token: testToken, IntakeToken: testToken},
		{Store: st, Token: testToken, APIToken: testAPIToken, IntakeToken: testAPIToken},
		{Store: st, Token: testToken, IntakeToken: "short"},
	} {
		if _, err := New(c); err == nil {
			t.Errorf("accepted %+v", c.IntakeToken)
		}
	}
}

func writeTestFile(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
