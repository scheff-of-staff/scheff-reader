package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/scheff-of-staff/scheff-reader/internal/store"
)

const testToken = "test-token-0123456789abcdef"

// The fixture vault is the store's parity base: queue alpha (added
// 11-01), beta (11-20), gamma (11-21); saved gamma (from a legacy
// digest); archived delta; interests and feeds.
var testNow = time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC)

type env struct {
	t    *testing.T
	root string
	st   *store.Store
	h    http.Handler
}

func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out := filepath.Join(dst, rel)
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		return os.WriteFile(out, b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func newEnv(t *testing.T) *env {
	t.Helper()
	root := t.TempDir()
	copyTree(t, "../store/testdata/parity/base", root)
	st := store.New(root)
	st.Now = func() time.Time { return testNow }
	h, err := New(Config{Store: st, Token: testToken, HomeURL: "https://dash.example/", Now: func() time.Time { return testNow }})
	if err != nil {
		t.Fatal(err)
	}
	return &env{t: t, root: root, st: st, h: h}
}

// do sends an authenticated same-origin request.
func (e *env) do(method, target string, body io.Reader, contentType string) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(method, target, body)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func (e *env) form(target string, vals url.Values) *httptest.ResponseRecorder {
	return e.do("POST", target, strings.NewReader(vals.Encode()), "application/x-www-form-urlencoded")
}

func (e *env) exists(rel string) bool {
	_, err := os.Stat(filepath.Join(e.root, rel))
	return err == nil
}

func (e *env) file(rel string) string {
	e.t.Helper()
	b, err := os.ReadFile(filepath.Join(e.root, rel))
	if err != nil {
		e.t.Fatalf("read %s: %v", rel, err)
	}
	return string(b)
}

// --- auth and hardening ------------------------------------------

func TestHealthzNeedsNoAuth(t *testing.T) {
	e := newEnv(t)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, httptest.NewRequest("GET", "/healthz", nil))
	if rec.Code != 200 {
		t.Fatalf("healthz = %d", rec.Code)
	}
}

func TestUnauthenticated(t *testing.T) {
	e := newEnv(t)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, httptest.NewRequest("GET", "/saved", nil))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login?next=%2Fsaved" {
		t.Fatalf("page: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	req := httptest.NewRequest("POST", "/api/item", strings.NewReader("item_path=07_Reading/queue/2026-11-20-beta.md&action=save"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized || !e.exists("07_Reading/queue/2026-11-20-beta.md") {
		t.Fatalf("api: %d", rec.Code)
	}
	req = httptest.NewRequest("GET", "/", nil)
	req.Header.Set("Authorization", "Bearer wrong-token-0123456789")
	rec = httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("wrong bearer: %d", rec.Code)
	}
}

func TestLoginFlow(t *testing.T) {
	e := newEnv(t)
	post := func(token, next string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/login", strings.NewReader(url.Values{"token": {token}, "next": {next}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		return rec
	}
	if rec := post("nope", "/saved"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token: %d", rec.Code)
	}
	rec := post(testToken, "//evil.example/")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("open redirect: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie = %+v", cookies)
	}
	if strings.Contains(cookies[0].Value, testToken) {
		t.Fatal("cookie carries the raw token")
	}
	req := httptest.NewRequest("GET", "/saved", nil)
	req.AddCookie(cookies[0])
	got := httptest.NewRecorder()
	e.h.ServeHTTP(got, req)
	if got.Code != 200 {
		t.Fatalf("cookie auth: %d", got.Code)
	}
}

func TestUsingTheSiteKeepsYouSignedIn(t *testing.T) {
	// The cookie lasts 30 days from the last page you opened, not from
	// sign-in: a phone in use never meets the sign-in page again.
	e := newEnv(t)
	req := httptest.NewRequest("POST", "/login", strings.NewReader(url.Values{"token": {testToken}, "next": {"/"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	signed := rec.Result().Cookies()[0]
	get := func(path string, prep func(*http.Request)) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		prep(req)
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		return rec
	}
	rec = get("/saved", func(r *http.Request) { r.AddCookie(signed) })
	cookies := rec.Result().Cookies()
	if rec.Code != 200 || len(cookies) != 1 {
		t.Fatalf("page = %d, cookies %v", rec.Code, cookies)
	}
	c := cookies[0]
	if c.Name != signed.Name || c.Value != signed.Value || c.MaxAge != 30*24*3600 {
		t.Fatalf("renewed cookie = %+v", c)
	}
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || !c.Secure || c.Path != "/" {
		t.Fatalf("renewed cookie flags wrong: %+v", c)
	}
	for name, prep := range map[string]func(*http.Request){
		"no cookie":    func(*http.Request) {},
		"wrong cookie": func(r *http.Request) { r.AddCookie(&http.Cookie{Name: signed.Name, Value: "nope"}) },
		"bearer":       func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+testToken) },
	} {
		if got := get("/saved", prep).Result().Cookies(); len(got) != 0 {
			t.Errorf("%s: set %v", name, got)
		}
	}
	if got := get("/static/htmx.min.js", func(r *http.Request) { r.AddCookie(signed) }).Result().Cookies(); len(got) != 0 {
		t.Errorf("a static file renewed the cookie: %v", got)
	}
}

func TestNoTokenRequiresExplicitOptOut(t *testing.T) {
	st := store.New(t.TempDir())
	if _, err := New(Config{Store: st}); err == nil {
		t.Fatal("no token and no opt-out accepted")
	}
	if _, err := New(Config{Store: st, Token: "short"}); err == nil {
		t.Fatal("short token accepted")
	}
	h, err := New(Config{Store: st, AllowNoAuth: true})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != 200 {
		t.Fatalf("no-auth page: %d", rec.Code)
	}
}

func TestCrossSiteWriteBlocked(t *testing.T) {
	e := newEnv(t)
	req := httptest.NewRequest("POST", "/api/item", strings.NewReader("item_path=07_Reading/queue/2026-11-20-beta.md&action=discard"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || !e.exists("07_Reading/queue/2026-11-20-beta.md") {
		t.Fatalf("cross-site: %d", rec.Code)
	}
}

func TestSecurityHeaders(t *testing.T) {
	e := newEnv(t)
	rec := e.do("GET", "/", nil, "")
	for k, v := range map[string]string{"X-Content-Type-Options": "nosniff", "X-Frame-Options": "DENY", "Referrer-Policy": "same-origin", "Cache-Control": "no-store"} {
		if rec.Header().Get(k) != v {
			t.Errorf("%s = %q", k, rec.Header().Get(k))
		}
	}
}

// --- pages ------------------------------------------------------------

func TestQueuePage(t *testing.T) {
	e := newEnv(t)
	rec := e.do("GET", "/", nil, "")
	body := rec.Body.String()
	if rec.Code != 200 {
		t.Fatalf("status %d", rec.Code)
	}
	newToday := body[strings.Index(body, "New today"):strings.Index(body, "Your queue")]
	if !strings.Contains(newToday, "Gamma (queue copy)") || strings.Contains(newToday, "Beta") {
		t.Fatalf("New today section wrong:\n%s", newToday)
	}
	queue := body[strings.Index(body, "Your queue"):]
	if !strings.Contains(queue, "Beta &#34;quoted&#34;") || !strings.Contains(queue, "Alpha old") {
		t.Fatal("queue section wrong")
	}
	for _, want := range []string{
		`hx-post="/api/item"`, `value="07_Reading/queue/2026-11-20-beta.md"`,
		"Security", "Particle accelerators", // interests
		`hx-post="/api/interests-add"`, `hx-post="/api/interests-remove"`,
		`href="https://dash.example/"`, // back to Scheff
		"Saved bucket", "Gamma",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
}

func TestSavedPage(t *testing.T) {
	e := newEnv(t)
	rec := e.do("GET", "/saved", nil, "")
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, "https://example.org/gamma") || !strings.Contains(body, `hx-post="/api/unsave"`) {
		t.Fatalf("saved page: %d", rec.Code)
	}
}

func TestPagesEscapeItemText(t *testing.T) {
	e := newEnv(t)
	evil := "---\nkind: reading-item\nurl: \"javascript:alert(1)\"\ntitle: \"<script>x()</script>\"\nsource: web\nadded_at: 2026-11-21T12:00:00.000Z\n---\n\n## <img src=x onerror=y()>\n\n<b>summary</b>\n\n[Read the source ↗](javascript:alert(1))\n"
	if err := os.WriteFile(filepath.Join(e.root, "07_Reading/queue/2026-11-21-evil.md"), []byte(evil), 0o644); err != nil {
		t.Fatal(err)
	}
	body := e.do("GET", "/", nil, "").Body.String()
	if strings.Contains(body, "<script>x()") || strings.Contains(body, "<b>summary") || strings.Contains(body, `href="javascript:`) {
		t.Fatal("item text not escaped")
	}
}

// --- actions ----------------------------------------------------------

func item(e *env, path, action string) *httptest.ResponseRecorder {
	return e.form("/api/item", url.Values{"item_path": {path}, "action": {action}})
}

func TestItemSave(t *testing.T) {
	e := newEnv(t)
	rec := item(e, "07_Reading/queue/2026-11-20-beta.md", "save")
	if !strings.Contains(rec.Body.String(), "q-gone") || !strings.Contains(rec.Body.String(), "Saved to your library") {
		t.Fatalf("save: %s", rec.Body.String())
	}
	if e.exists("07_Reading/queue/2026-11-20-beta.md") || !strings.Contains(e.file("07_Reading/saved/2026-11-20-beta.md"), "kind: reading-saved") {
		t.Fatal("item not moved to saved")
	}
}

func TestItemDiscard(t *testing.T) {
	e := newEnv(t)
	rec := item(e, "07_Reading/queue/2026-11-20-beta.md", "discard")
	if !strings.Contains(rec.Body.String(), "won&#39;t come back") {
		t.Fatalf("discard: %s", rec.Body.String())
	}
	if !strings.Contains(e.file("07_Reading/discarded_urls.txt"), "https://example.org/beta") ||
		!strings.Contains(e.file("07_Reading/archive/2026-11-20-beta.md"), "archive_reason: discarded") {
		t.Fatal("discard not recorded")
	}
}

func TestItemRefusals(t *testing.T) {
	e := newEnv(t)
	cases := map[string][2]string{
		"done on saved":  {"07_Reading/saved/2026-11-05-gamma.md", "done"},
		"restore queue":  {"07_Reading/queue/2026-11-20-beta.md", "restore"},
		"unknown action": {"07_Reading/queue/2026-11-20-beta.md", "delete"},
		"traversal":      {"07_Reading/queue/../saved/2026-11-05-gamma.md", "save"},
		"other folder":   {"06_Reference/interests.md", "save"},
		"absolute":       {"/etc/passwd", "save"},
		"missing":        {"07_Reading/queue/2026-01-01-nope.md", "save"},
	}
	for name, c := range cases {
		rec := item(e, c[0], c[1])
		if !strings.Contains(rec.Body.String(), "form-result err") {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	if !e.exists("07_Reading/queue/2026-11-20-beta.md") || !e.exists("07_Reading/saved/2026-11-05-gamma.md") {
		t.Fatal("a refused action moved a file")
	}
}

func TestUnsave(t *testing.T) {
	e := newEnv(t)
	rec := e.form("/api/unsave", url.Values{"saved_path": {"07_Reading/saved/2026-11-05-gamma.md"}})
	if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != "" {
		t.Fatalf("unsave: %d %q", rec.Code, rec.Body.String())
	}
	if e.exists("07_Reading/saved/2026-11-05-gamma.md") {
		t.Fatal("saved file still there")
	}
	if strings.Contains(e.file("07_Reading/2026-11-05.md"), "example.org/gamma") {
		t.Fatal("legacy digest not updated")
	}
	if rec := e.form("/api/unsave", url.Values{"saved_path": {"07_Reading/queue/2026-11-20-beta.md"}}); !strings.Contains(rec.Body.String(), "form-result err") {
		t.Fatal("unsave outside saved/ accepted")
	}
}

func TestInterests(t *testing.T) {
	e := newEnv(t)
	rec := e.form("/api/interests-add", url.Values{"topic": {"Quantum computing"}})
	if !strings.Contains(rec.Body.String(), "form-result ok") || !strings.Contains(e.file("06_Reference/interests.md"), "- Quantum computing") {
		t.Fatalf("add: %s", rec.Body.String())
	}
	rec = e.form("/api/interests-add", url.Values{"topic": {"security"}})
	if !strings.Contains(rec.Body.String(), "Already tracked") {
		t.Fatalf("duplicate: %s", rec.Body.String())
	}
	for _, bad := range []string{"", "https://x.example", strings.Repeat("x", 201)} {
		if rec := e.form("/api/interests-add", url.Values{"topic": {bad}}); !strings.Contains(rec.Body.String(), "form-result err") {
			t.Errorf("add %q accepted", bad)
		}
	}
	rec = e.form("/api/interests-remove", url.Values{"topic": {"Particle accelerators"}})
	if rec.Code != 200 || strings.Contains(e.file("06_Reference/interests.md"), "Particle accelerators") {
		t.Fatalf("remove: %d", rec.Code)
	}
}

func TestStaticAndLoginServed(t *testing.T) {
	e := newEnv(t)
	for _, p := range []string{"/static/tokens.css", "/static/htmx.min.js", "/static/logo.png", "/static/fonts/Vollkorn-variable-latin.woff2"} {
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, httptest.NewRequest("GET", p, nil))
		if rec.Code != 200 || rec.Body.Len() == 0 {
			t.Errorf("%s: %d (%d bytes)", p, rec.Code, rec.Body.Len())
		}
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, httptest.NewRequest("GET", "/login?next=/saved", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Scheff Reader") || !strings.Contains(rec.Body.String(), `value="/saved"`) {
		t.Fatalf("login page: %d", rec.Code)
	}
}
