package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/scheff-of-staff/scheff-reader/internal/forager"
	"github.com/scheff-of-staff/scheff-reader/internal/gather"
	"github.com/scheff-of-staff/scheff-reader/internal/store"
)

const testAPIToken = "api-token-fedcba9876543210"

type gateForager struct {
	release chan struct{}
	once    sync.Once
	calls   int
	mu      sync.Mutex
}

func (g *gateForager) Gather(ctx context.Context, _ forager.Request) (*forager.Result, error) {
	g.mu.Lock()
	g.calls++
	g.mu.Unlock()
	select {
	case <-g.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return &forager.Result{}, nil
}

func newGatherEnv(t *testing.T, apiToken string) (*env, *gather.Runner, *gateForager) {
	t.Helper()
	root := t.TempDir()
	copyTree(t, "../store/testdata/parity/base", root)
	st := store.New(root)
	st.Now = func() time.Time { return testNow }
	gf := &gateForager{release: make(chan struct{})}
	t.Cleanup(func() { gf.once.Do(func() { close(gf.release) }) })
	runner := gather.NewRunner(&gather.Gatherer{Store: st, Forager: gf, Now: func() time.Time { return testNow }}, time.Minute)
	h, err := New(Config{Store: st, Token: testToken, APIToken: apiToken, Gather: runner, Now: func() time.Time { return testNow }})
	if err != nil {
		t.Fatal(err)
	}
	return &env{t: t, root: root, st: st, h: h}, runner, gf
}

func apiReq(e *env, method, path, bearer string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func waitIdle(t *testing.T, r *gather.Runner) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for r.Status().Running {
		if time.Now().After(deadline) {
			t.Fatal("gather never finished")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestGatherAPI(t *testing.T) {
	e, runner, gf := newGatherEnv(t, testAPIToken)
	for name, bearer := range map[string]string{"none": "", "wrong": "nope-nope-nope-nope", "sign-in token": testToken} {
		if rec := apiReq(e, "POST", "/api/v1/gather", bearer); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: %d", name, rec.Code)
		}
	}
	rec := apiReq(e, "POST", "/api/v1/gather", testAPIToken)
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"started"`) {
		t.Fatalf("start: %d %s", rec.Code, rec.Body.String())
	}
	if rec := apiReq(e, "POST", "/api/v1/gather", testAPIToken); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"running"`) {
		t.Fatalf("second start: %d %s", rec.Code, rec.Body.String())
	}
	rec = apiReq(e, "GET", "/api/v1/gather/status", testAPIToken)
	var st map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil || st["running"] != true {
		t.Fatalf("status while running: %s", rec.Body.String())
	}
	gf.once.Do(func() { close(gf.release) })
	waitIdle(t, runner)
	rec = apiReq(e, "GET", "/api/v1/gather/status", testAPIToken)
	_ = json.Unmarshal(rec.Body.Bytes(), &st)
	if st["running"] != false || st["last_run"] == nil || st["last_stats"] == nil {
		t.Fatalf("status after: %s", rec.Body.String())
	}
	if gf.calls == 0 {
		t.Fatal("gather never called forager")
	}
}

func TestAPITokenDoesNotOpenUI(t *testing.T) {
	e, _, _ := newGatherEnv(t, testAPIToken)
	if rec := apiReq(e, "GET", "/", testAPIToken); rec.Code == http.StatusOK {
		t.Fatal("API token opened the queue page")
	}
}

func TestAPIOffWithoutToken(t *testing.T) {
	e, _, _ := newGatherEnv(t, "")
	if rec := apiReq(e, "POST", "/api/v1/gather", testToken); rec.Code != http.StatusNotFound {
		t.Fatalf("api without API token: %d", rec.Code)
	}
}

func TestAPITokenValidation(t *testing.T) {
	st := store.New(t.TempDir())
	for _, tok := range []string{"short", testToken} {
		if _, err := New(Config{Store: st, Token: testToken, APIToken: tok}); err == nil {
			t.Errorf("API token %q accepted", tok)
		}
	}
}

func TestGatherNowButton(t *testing.T) {
	e, runner, gf := newGatherEnv(t, "")
	body := e.do("GET", "/", nil, "").Body.String()
	if !strings.Contains(body, `hx-post="/api/gather"`) {
		t.Fatal("no Gather now button")
	}
	rec := e.form("/api/gather", nil)
	if !strings.Contains(rec.Body.String(), "form-result ok") || !runner.Status().Running {
		t.Fatalf("gather now: %s", rec.Body.String())
	}
	if rec := e.form("/api/gather", nil); !strings.Contains(rec.Body.String(), "already running") {
		t.Fatalf("second gather now: %s", rec.Body.String())
	}
	gf.once.Do(func() { close(gf.release) })
	waitIdle(t, runner)
}

func TestNoGatherConfigured(t *testing.T) {
	e := newEnv(t)
	if strings.Contains(e.do("GET", "/", nil, "").Body.String(), `hx-post="/api/gather"`) {
		t.Fatal("Gather now shown without a gatherer")
	}
	if rec := e.form("/api/gather", nil); !strings.Contains(rec.Body.String(), "form-result err") {
		t.Fatalf("gather without gatherer: %s", rec.Body.String())
	}
}
