package web

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/scheff-of-staff/scheff-reader/internal/store"
)

// The front network in these tests: Serve's connections arrive at the
// reader's address on it (10.9.0.2) from its gateway (10.9.0.1). A
// container on the other network sits at 172.18.0.5.
const (
	testLogin   = "operator@example.com"
	testProxy   = "10.9.0.1"
	testFront   = "10.9.0.0/29"
	frontLocal  = "10.9.0.2"
	otherLocal  = "172.18.0.3"
	otherSender = "172.18.0.5"
)

func newTailnetEnv(t *testing.T) *env {
	t.Helper()
	root := t.TempDir()
	copyTree(t, "../store/testdata/parity/base", root)
	st := store.New(root)
	st.Now = func() time.Time { return testNow }
	h, err := New(Config{
		Store: st, Token: testToken, Now: func() time.Time { return testNow },
		APIToken:   "api-token-0123456789abcdef",
		PicksToken: "picks-token-0123456789abcdef",
		Tailnet:    TailnetConfig{Login: testLogin, Proxy: testProxy, Network: testFront},
	})
	if err != nil {
		t.Fatal(err)
	}
	return &env{t: t, root: root, st: st, h: h}
}

// viaServe builds a request as Tailscale Serve hands it on: from the
// front network's gateway to the reader's address on that network,
// carrying the login header.
func viaServe(method, target, login string) *http.Request {
	return fromTo(method, target, login, testProxy, frontLocal)
}

func fromTo(method, target, login, remote, local string) *http.Request {
	req := httptest.NewRequest(method, target, nil)
	req.RemoteAddr = remote + ":51234"
	req = req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey,
		&net.TCPAddr{IP: net.ParseIP(local), Port: 8446}))
	if login != "" {
		req.Header.Set("Tailscale-User-Login", login)
	}
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	return req
}

func serve(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestTailnetConfigChecks(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  TailnetConfig
		ok   bool
	}{
		{"off", TailnetConfig{}, true},
		{"on", TailnetConfig{Login: testLogin, Proxy: testProxy, Network: testFront}, true},
		{"no proxy", TailnetConfig{Login: testLogin, Network: testFront}, false},
		{"no network", TailnetConfig{Login: testLogin, Proxy: testProxy}, false},
		{"bad proxy", TailnetConfig{Login: testLogin, Proxy: "gateway", Network: testFront}, false},
		{"bad network", TailnetConfig{Login: testLogin, Proxy: testProxy, Network: "10.9.0.0"}, false},
		{"proxy outside network", TailnetConfig{Login: testLogin, Proxy: "10.9.1.1", Network: testFront}, false},
		// A host may always pass its front network; the login turns it on.
		{"proxy and network without a login", TailnetConfig{Proxy: testProxy, Network: testFront}, true},
		{"login with spaces", TailnetConfig{Login: "a b@example.com", Proxy: testProxy, Network: testFront}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := New(Config{Store: store.New(t.TempDir()), Token: testToken, Tailnet: tc.cfg})
			if (err == nil) != tc.ok {
				t.Fatalf("err = %v, want ok=%v", err, tc.ok)
			}
		})
	}
}

func TestTailnetLoginOpensPages(t *testing.T) {
	e := newTailnetEnv(t)
	for _, login := range []string{testLogin, "Operator@Example.COM", "=?utf-8?q?operator=40example.com?="} {
		rec := serve(e.h, viaServe("GET", "/saved", login))
		if rec.Code != http.StatusOK {
			t.Fatalf("login %q: status %d, want 200", login, rec.Code)
		}
		if len(rec.Result().Cookies()) != 0 {
			t.Fatalf("login %q: a cookie was set; the tailnet identity needs none", login)
		}
	}
}

func TestTailnetLoginActs(t *testing.T) {
	e := newTailnetEnv(t)
	req := viaServe("POST", "/api/item", testLogin)
	req.Body = ioNop("item_path=07_Reading/queue/2026-11-20-beta.md&action=save")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := serve(e.h, req)
	if rec.Code != http.StatusOK || e.exists("07_Reading/queue/2026-11-20-beta.md") {
		t.Fatalf("save via tailnet login: %d %s", rec.Code, rec.Body.String())
	}
}

func TestTailnetLoginRefused(t *testing.T) {
	e := newTailnetEnv(t)
	for _, tc := range []struct {
		name string
		req  *http.Request
	}{
		{"no header", viaServe("GET", "/saved", "")},
		{"someone else's login", viaServe("GET", "/saved", "guest@example.com")},
		{"a longer login", viaServe("GET", "/saved", testLogin+".evil")},
		// Another container on the stack's network can reach the reader
		// and set any header it likes: only Serve's path counts.
		{"from another container", fromTo("GET", "/saved", testLogin, otherSender, otherLocal)},
		{"gateway address, other network", fromTo("GET", "/saved", testLogin, testProxy, otherLocal)},
		{"front network, not the gateway", fromTo("GET", "/saved", testLogin, "10.9.0.3", frontLocal)},
		{"no local address", func() *http.Request {
			r := httptest.NewRequest("GET", "/saved", nil)
			r.RemoteAddr = testProxy + ":51234"
			r.Header.Set("Tailscale-User-Login", testLogin)
			return r
		}()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := serve(e.h, tc.req)
			if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/login") {
				t.Fatalf("status %d %q, want the sign-in page", rec.Code, rec.Header().Get("Location"))
			}
		})
	}
}

func TestTailnetOffIgnoresHeader(t *testing.T) {
	e := newEnv(t) // no tailnet config
	rec := serve(e.h, viaServe("GET", "/saved", testLogin))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status %d, want the sign-in page", rec.Code)
	}
}

func TestTailnetLoginCrossSiteWriteBlocked(t *testing.T) {
	e := newTailnetEnv(t)
	req := viaServe("POST", "/api/item", testLogin)
	req.Body = ioNop("item_path=07_Reading/queue/2026-11-20-beta.md&action=discard")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec := serve(e.h, req)
	if rec.Code != http.StatusForbidden || !e.exists("07_Reading/queue/2026-11-20-beta.md") {
		t.Fatalf("cross-site write with the tailnet login: %d", rec.Code)
	}
}

// The tokens for scripts and services stay the only way into their
// endpoints: the login opens pages, not the APIs.
func TestTailnetLoginDoesNotOpenAPIs(t *testing.T) {
	e := newTailnetEnv(t)
	for _, target := range []string{"/api/v1/gather/status", picksPath} {
		rec := serve(e.h, viaServe("GET", target, testLogin))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s: status %d, want 401", target, rec.Code)
		}
	}
}

func TestTailnetLoginSkipsSignInPage(t *testing.T) {
	e := newTailnetEnv(t)
	rec := serve(e.h, viaServe("GET", "/login?next=/saved", testLogin))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/saved" {
		t.Fatalf("status %d %q, want a redirect to /saved", rec.Code, rec.Header().Get("Location"))
	}
}

// The sign-in log says why the login didn't count, never the login.
func TestTailnetAuthLog(t *testing.T) {
	e := newTailnetEnv(t)
	for _, tc := range []struct {
		req  *http.Request
		want string
	}{
		{viaServe("GET", "/saved", ""), "tailnet=no-login"},
		{viaServe("GET", "/saved", "guest@example.com"), "tailnet=other-login"},
		{fromTo("GET", "/saved", testLogin, otherSender, otherLocal), "tailnet=not-via-serve"},
	} {
		buf := captureLog(t)
		serve(e.h, tc.req)
		lines := authLines(buf)
		if len(lines) != 1 || !strings.Contains(lines[0], tc.want) {
			t.Fatalf("log %q, want one line with %q", lines, tc.want)
		}
		if strings.Contains(buf.String(), "example.com") {
			t.Fatalf("the log names a login: %q", buf.String())
		}
	}
	buf := captureLog(t)
	serve(newEnv(t).h, viaServe("GET", "/saved", testLogin))
	if lines := authLines(buf); len(lines) != 1 || strings.Contains(lines[0], "tailnet=") {
		t.Fatalf("with the tailnet login off the log should not mention it: %q", lines)
	}
}

func ioNop(s string) io.ReadCloser { return io.NopCloser(strings.NewReader(s)) }
