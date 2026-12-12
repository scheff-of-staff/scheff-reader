package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/scheff-of-staff/scheff-reader/internal/store"
)

// Tracked links: a source link on the reader's pages goes through
// /go/<id>?t=<signature>, which records the open in the item's file and
// forwards to the article. The link is the credential (a mail app's
// browser has no session), so every test below that follows one sends
// no cookie and no bearer token.

const betaURL = "https://example.org/beta"
const betaFile = "07_Reading/queue/2026-11-20-beta.md"

// anon sends a request with no credentials at all.
func (e *env) anon(method, target string) *httptest.ResponseRecorder {
	e.t.Helper()
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

// goLink finds the tracked link for a URL on a page of the reader.
func (e *env) goLink(page, itemURL string) string {
	e.t.Helper()
	body := e.do("GET", page, nil, "").Body.String()
	re := regexp.MustCompile(`href="(/go/` + store.ItemID(itemURL) + `(?:\?t=[A-Za-z0-9_-]+)?)"`)
	m := re.FindStringSubmatch(body)
	if m == nil {
		e.t.Fatalf("no tracked link for %s on %s", itemURL, page)
	}
	return m[1]
}

func TestGo_RecordsTheOpenAndForwards(t *testing.T) {
	e := newEnv(t)
	link := e.goLink("/", betaURL)
	if !regexp.MustCompile(`^/go/[0-9a-f]{16}\?t=[A-Za-z0-9_-]{22}$`).MatchString(link) {
		t.Fatalf("link = %q", link)
	}
	rec := e.anon("GET", link)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != betaURL {
		t.Fatalf("status %d, Location %q", rec.Code, rec.Header().Get("Location"))
	}
	if got := rec.Header().Get("Referrer-Policy"); got != "no-referrer" {
		t.Fatalf("Referrer-Policy = %q: the article's site must not learn the reader's address", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q: a cached redirect would skip the count", got)
	}
	if rec.Header().Get("Set-Cookie") != "" {
		t.Fatal("following a link signs nobody in")
	}
	f := e.file(betaFile)
	for _, want := range []string{"\nopened_at: 2026-11-22T00:00:00.000Z\n", "\nlast_opened_at: 2026-11-22T00:00:00.000Z\n", "\nopens: 1\n"} {
		if !strings.Contains(f, want) {
			t.Fatalf("missing %q in:\n%s", want, f)
		}
	}
	if e.anon("GET", link); !strings.Contains(e.file(betaFile), "\nopens: 2\n") {
		t.Fatal("a second open counts")
	}
}

func TestGo_PagesLinkThroughTheReader(t *testing.T) {
	e := newEnv(t)
	for _, page := range []string{"/", "/saved"} {
		body := e.do("GET", page, nil, "").Body.String()
		if strings.Contains(body, `href="https://example.org/`) {
			t.Fatalf("%s links straight to a source: an open there leaves no trace", page)
		}
		if !strings.Contains(body, `href="/go/`) {
			t.Fatalf("%s has no tracked links", page)
		}
	}
	// The saved library's own item, and the queue's glimpse of it.
	e.goLink("/saved", "https://example.org/gamma")
	e.goLink("/", "https://example.org/gamma")
}

func TestGo_Refusals(t *testing.T) {
	e := newEnv(t)
	link := e.goLink("/", betaURL)
	id := store.ItemID(betaURL)
	sig := strings.TrimPrefix(link, "/go/"+id+"?t=")
	other := strings.TrimPrefix(e.goLink("/", "https://example.org/alpha"), "/go/"+store.ItemID("https://example.org/alpha")+"?t=")
	flipped := sig[:len(sig)-1] + map[bool]string{true: "A", false: "B"}[sig[len(sig)-1] != 'A']
	before := e.file(betaFile)

	for name, target := range map[string]string{
		"no signature":             "/go/" + id,
		"empty signature":          "/go/" + id + "?t=",
		"a changed signature":      "/go/" + id + "?t=" + flipped,
		"another item's signature": "/go/" + id + "?t=" + other,
		"an id that isn't one":     "/go/not-an-id?t=" + sig,
		"an unknown item":          "/go/0000000000000000?t=" + sig,
	} {
		rec := e.anon("GET", target)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s: status %d, want 404", name, rec.Code)
		}
		if rec.Header().Get("Location") != "" {
			t.Fatalf("%s: redirected to %q", name, rec.Header().Get("Location"))
		}
	}
	// Being signed in doesn't stand in for the signature: one rule.
	if rec := e.do("GET", "/go/"+id, nil, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("signed in, no signature: status %d", rec.Code)
	}
	if rec := e.do("POST", link, nil, ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST: status %d", rec.Code)
	}
	if e.file(betaFile) != before {
		t.Fatal("a refused request changed the item")
	}
}

// The destination is the item's stored URL and nothing else: no
// parameter can change it, and only web addresses are followed.
func TestGo_OnlyTheStoredWebAddress(t *testing.T) {
	e := newEnv(t)
	link := e.goLink("/", betaURL)
	for _, extra := range []string{"&url=https://evil.example/", "&next=//evil.example/", "&u=https://evil.example/"} {
		if rec := e.anon("GET", link+extra); rec.Header().Get("Location") != betaURL {
			t.Fatalf("%s: Location %q", extra, rec.Header().Get("Location"))
		}
	}
	for name, bad := range map[string]string{
		"script": "javascript:alert(1)", "file": "file:///etc/passwd", "ftp": "ftp://example.org/x",
		"nohost": "https:///nohost", "relative": "/login",
	} {
		file := "07_Reading/queue/2026-11-21-" + name + ".md"
		content := "---\nkind: reading-item\nurl: \"" + bad + "\"\ntitle: \"Bad " + name + "\"\nadded_at: 2026-11-21T06:30:00.000Z\n---\n\n## Bad\n"
		if err := os.WriteFile(filepath.Join(e.root, file), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		rec := e.anon("GET", e.goLink("/", bad))
		if rec.Code != http.StatusNotFound || rec.Header().Get("Location") != "" {
			t.Fatalf("%s: status %d, Location %q", name, rec.Code, rec.Header().Get("Location"))
		}
		if e.file(file) != content {
			t.Fatalf("%s: an open was recorded for a link that isn't followed", name)
		}
	}
}

func TestGo_HeadForwardsButDoesNotCount(t *testing.T) {
	e := newEnv(t)
	before := e.file(betaFile)
	rec := e.anon("HEAD", e.goLink("/", betaURL))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != betaURL {
		t.Fatalf("status %d, Location %q", rec.Code, rec.Header().Get("Location"))
	}
	if e.file(betaFile) != before {
		t.Fatal("a HEAD request (a link checker) counted as an open")
	}
}

// The id is the URL's, so a link in yesterday's mail still works after
// the item was saved or expired.
func TestGo_LinkSurvivesAMove(t *testing.T) {
	e := newEnv(t)
	link := e.goLink("/", betaURL)
	if _, err := e.st.Act(store.Queue, "2026-11-20-beta.md", store.Save); err != nil {
		t.Fatal(err)
	}
	if rec := e.anon("GET", link); rec.Code != http.StatusFound {
		t.Fatalf("after Save: status %d", rec.Code)
	}
	if f := e.file("07_Reading/saved/2026-11-20-beta.md"); !strings.Contains(f, "\nopens: 1\n") {
		t.Fatalf("the open is recorded where the item now is:\n%s", f)
	}
	if got := e.goLink("/saved", betaURL); got != link {
		t.Fatalf("the saved page's link %q differs from the queue's %q", got, link)
	}
}

func TestGo_OpenedShowsOnTheQueue(t *testing.T) {
	e := newEnv(t)
	if strings.Contains(e.do("GET", "/", nil, "").Body.String(), `class="q-added q-opened"`) {
		t.Fatal("nothing is opened yet")
	}
	e.anon("GET", e.goLink("/", betaURL))
	if n := strings.Count(e.do("GET", "/", nil, "").Body.String(), `class="q-added q-opened"`); n != 1 {
		t.Fatalf("opened markers = %d, want 1", n)
	}
}

// The signing key comes from the sign-in token: a link made under one
// token is worth nothing under another (and dies when it is rotated).
func TestGo_LinksAreBoundToTheToken(t *testing.T) {
	e := newEnv(t)
	link := e.goLink("/", betaURL)
	h2, err := New(Config{Store: e.st, Token: "another-token-0123456789", Now: func() time.Time { return testNow }})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h2.ServeHTTP(rec, httptest.NewRequest("GET", link, nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("a link from another token: status %d", rec.Code)
	}
	if strings.Contains(link, testToken) {
		t.Fatal("the link carries the token")
	}
}

// Without a sign-in token (a reader bound to localhost) there is no key
// and nothing to protect: the link is plain.
func TestGo_WithoutATokenLinksArePlain(t *testing.T) {
	e := newEnv(t)
	h, err := New(Config{Store: e.st, AllowNoAuth: true, Now: func() time.Time { return testNow }})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	want := `href="/go/` + store.ItemID(betaURL) + `"`
	if !strings.Contains(rec.Body.String(), want) {
		t.Fatalf("no plain link %s", want)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/go/"+store.ItemID(betaURL), nil))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != betaURL {
		t.Fatalf("status %d, Location %q", rec.Code, rec.Header().Get("Location"))
	}
}

// Only the link itself skips the sign-in: one path segment under /go/.
// Anything longer or shorter is an ordinary path and needs a session,
// so a later catch-all route can't be reached through this door.
func TestGo_OpensNothingElse(t *testing.T) {
	for path, want := range map[string]bool{
		"/go/6e45250835cc6d0d":  true,
		"/go/":                  false,
		"/go":                   false,
		"/go/6e45250835cc6d0d/": false,
		"/go/x/saved":           false,
		"/go/../saved":          false,
		"/gone":                 false,
	} {
		if got := public(path); got != want {
			t.Errorf("public(%q) = %v, want %v", path, got, want)
		}
	}
	e := newEnv(t)
	id := store.ItemID(betaURL)
	for _, target := range []string{"/go/", "/go/" + id + "/", "/go/" + id + "/saved", "/go/x/saved", "/go/%2e%2e/saved", "/go/..%2fsaved"} {
		rec := e.anon("GET", target)
		if rec.Code == http.StatusOK || strings.Contains(rec.Body.String(), "example.org") {
			t.Errorf("%s without a session: status %d", target, rec.Code)
		}
		if loc := rec.Header().Get("Location"); strings.HasPrefix(loc, "http") {
			t.Errorf("%s: forwarded to %q", target, loc)
		}
	}
}
