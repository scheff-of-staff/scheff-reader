package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/scheff-of-staff/scheff-reader/internal/newsletter"
	"github.com/scheff-of-staff/scheff-reader/internal/store"
)

func newSavedEnv(t *testing.T) *env {
	t.Helper()
	root := t.TempDir()
	copyTree(t, "../store/testdata/parity/base", root)
	st := store.New(root)
	st.Now = func() time.Time { return testNow }
	h, err := New(Config{Store: st, Token: testToken, APIToken: testAPIToken, IntakeToken: testIntakeToken,
		Newsletter: &newsletter.Processor{Store: st}, Now: func() time.Time { return testNow }})
	if err != nil {
		t.Fatal(err)
	}
	return &env{t: t, root: root, st: st, h: h}
}

func postSaved(e *env, bearer, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/api/v1/saved", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

const goodSave = `{"url":"https://example.org/new-link","title":"A new link","source":"brief","source_brief":"2026-11-22-brief.md","reason":"- A new link https://example.org/new-link"}`

func TestSavedAPITokens(t *testing.T) {
	e := newSavedEnv(t)
	for name, bearer := range map[string]string{"none": "", "sign-in": testToken, "intake": testIntakeToken, "wrong": "nope-nope-nope-nope"} {
		if rec := postSaved(e, bearer, goodSave); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s token: %d", name, rec.Code)
		}
	}
	if e.exists("07_Reading/saved/2026-11-22-brief-a-new-link.md") {
		t.Fatal("written without the API token")
	}
}

func TestSavedAPISavesOnce(t *testing.T) {
	e := newSavedEnv(t)
	rec := postSaved(e, testAPIToken, goodSave)
	var got map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if rec.Code != http.StatusCreated || got["result"] != "saved" || got["path"] != "07_Reading/saved/2026-11-22-brief-a-new-link.md" {
		t.Fatalf("first: %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(e.file("07_Reading/saved/2026-11-22-brief-a-new-link.md"), "kind: reading-saved\nsource: brief\n") {
		t.Fatal("file content")
	}
	rec = postSaved(e, testAPIToken, goodSave)
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if rec.Code != http.StatusOK || got["result"] != "already saved" || got["path"] != "07_Reading/saved/2026-11-22-brief-a-new-link.md" {
		t.Fatalf("second: %d %s", rec.Code, rec.Body)
	}
}

func TestSavedAPIRejectsBadInput(t *testing.T) {
	e := newSavedEnv(t)
	for name, body := range map[string]string{
		"not json":      `nope`,
		"unknown field": `{"url":"https://example.org/x","title":"x","source":"brief","source_brief":"b.md","path":"../x"}`,
		"invalid":       `{"url":"javascript:alert(1)","title":"x","source":"brief","source_brief":"b.md"}`,
		"two objects":   goodSave + goodSave,
	} {
		if rec := postSaved(e, testAPIToken, body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	big := `{"url":"https://example.org/x","title":"x","source":"capture","capture_source":"capture-webhook","original_text":"` + strings.Repeat("x", 70000) + `"}`
	if rec := postSaved(e, testAPIToken, big); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("big body: %d", rec.Code)
	}
}
