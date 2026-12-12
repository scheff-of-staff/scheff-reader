package web

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const (
	uaPhone  = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/131.0.0.0 Mobile/15E148 Safari/604.1"
	uaLaptop = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

// captureLog collects what the server logs during a test.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	out, flags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(out)
		log.SetFlags(flags)
	})
	return &buf
}

// authLines returns the sign-in lines of a captured log.
func authLines(buf *bytes.Buffer) []string {
	var out []string
	for _, l := range strings.Split(buf.String(), "\n") {
		if strings.HasPrefix(l, "auth: ") {
			out = append(out, l)
		}
	}
	return out
}

func wantOneAuthLine(t *testing.T, buf *bytes.Buffer, want string) {
	t.Helper()
	got := authLines(buf)
	if len(got) != 1 || got[0] != want {
		t.Fatalf("log:\n got  %q\n want [%q]", got, want)
	}
}

func signIn(e *env, token, ua string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/login", strings.NewReader(url.Values{"token": {token}, "next": {"/"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("User-Agent", ua)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

// A browser sent to the sign-in page is the thing an operator asks
// about ("it keeps asking for the token"). The log has to say which
// of the possible reasons it was.
func TestAuthLog_APageWithoutASessionSaysWhy(t *testing.T) {
	e := newEnv(t)
	buf := captureLog(t)
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("Sec-Fetch-Site", "same-site")
	req.Header.Set("User-Agent", uaPhone)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", rec.Code)
	}
	wantOneAuthLine(t, buf, "auth: sign-in asked for: no session cookie (site=same-site, device=iphone)")
}

func TestAuthLog_ACookieFromAnotherTokenSaysSo(t *testing.T) {
	e := newEnv(t)
	buf := captureLog(t)
	stale := sessionFor("another-token-0123456789abcdef")
	req := httptest.NewRequest("GET", "/saved", nil)
	req.Header.Set("User-Agent", uaLaptop)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: stale})
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", rec.Code)
	}
	wantOneAuthLine(t, buf, "auth: sign-in asked for: session cookie doesn't match (site=not-sent, device=mac)")
	if strings.Contains(buf.String(), stale) {
		t.Fatal("the cookie's value reached the log")
	}
}

func TestAuthLog_SignInSaysHowItWent(t *testing.T) {
	t.Run("accepted", func(t *testing.T) {
		e := newEnv(t)
		buf := captureLog(t)
		if rec := signIn(e, testToken, uaPhone); rec.Code != http.StatusSeeOther {
			t.Fatalf("status = %d, want 303", rec.Code)
		}
		wantOneAuthLine(t, buf, "auth: signed in (site=same-origin, device=iphone)")
	})
	t.Run("another value of the right length", func(t *testing.T) {
		e := newEnv(t)
		buf := captureLog(t)
		guess := strings.Repeat("x", len(testToken))
		if rec := signIn(e, guess, uaPhone); rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
		wantOneAuthLine(t, buf, "auth: sign-in refused: right length, wrong value (site=same-origin, device=iphone)")
	})
	t.Run("a value of another length", func(t *testing.T) {
		e := newEnv(t)
		buf := captureLog(t)
		if rec := signIn(e, testToken+" ", uaLaptop); rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
		wantOneAuthLine(t, buf, "auth: sign-in refused: wrong length (site=same-origin, device=mac)")
	})
}

func TestAuthLog_SigningOutIsLogged(t *testing.T) {
	e := newEnv(t)
	buf := captureLog(t)
	req := signedInCookieRequest("POST", "/logout")
	req.Header.Set("User-Agent", uaPhone)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", rec.Code)
	}
	wantOneAuthLine(t, buf, "auth: signed out (site=same-origin, device=iphone)")
}

// An action (not a page) that arrives without a session is refused,
// not redirected; the log says that too.
func TestAuthLog_ARefusedActionSaysWhy(t *testing.T) {
	post := func(set func(*http.Request)) (*httptest.ResponseRecorder, *bytes.Buffer, *env) {
		e := newEnv(t)
		buf := captureLog(t)
		req := httptest.NewRequest("POST", "/api/item", strings.NewReader("item_path=07_Reading/queue/2026-11-20-beta.md&action=discard"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		set(req)
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		return rec, buf, e
	}
	t.Run("no session", func(t *testing.T) {
		rec, buf, e := post(func(r *http.Request) { r.Header.Set("HX-Request", "true") })
		if rec.Code != http.StatusUnauthorized || !e.exists("07_Reading/queue/2026-11-20-beta.md") {
			t.Fatalf("status = %d", rec.Code)
		}
		wantOneAuthLine(t, buf, "auth: request refused: no session cookie (site=same-origin, device=other)")
	})
	t.Run("a bearer token that isn't the token", func(t *testing.T) {
		rec, buf, e := post(func(r *http.Request) { r.Header.Set("Authorization", "Bearer not-the-token-0123456789") })
		if rec.Code != http.StatusUnauthorized || !e.exists("07_Reading/queue/2026-11-20-beta.md") {
			t.Fatalf("status = %d", rec.Code)
		}
		wantOneAuthLine(t, buf, "auth: request refused: bearer token doesn't match (site=same-origin, device=other)")
		if strings.Contains(buf.String(), "not-the-token") {
			t.Fatal("the bearer token reached the log")
		}
	})
}

// The log is for an operator; nothing a request carries may be copied
// into it. Headers are reduced to a known word, credentials to a
// verdict.
func TestAuthLog_NothingARequestCarriesReachesTheLog(t *testing.T) {
	e := newEnv(t)
	buf := captureLog(t)

	guess := "guess-" + strings.Repeat("Z", len(testToken)-len("guess-"))
	signIn(e, guess, "agent-with\nauth: signed in (site=none, device=mac)")

	req := httptest.NewRequest("GET", "/?probe=query-text", nil)
	req.Header.Set("Sec-Fetch-Site", "made-up\nauth: signed in")
	req.Header.Set("User-Agent", "probe-agent/1.0")
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: "cookie-probe-value"})
	e.h.ServeHTTP(httptest.NewRecorder(), req)

	signIn(e, testToken, uaLaptop)

	got := authLines(buf)
	want := []string{
		"auth: sign-in refused: right length, wrong value (site=same-origin, device=other)",
		"auth: sign-in asked for: session cookie doesn't match (site=other, device=other)",
		"auth: signed in (site=same-origin, device=mac)",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("log:\n got  %q\n want %q", got, want)
	}
	for _, secret := range []string{testToken, sessionFor(testToken), guess, "cookie-probe-value", "probe-agent", "made-up", "agent-with", "query-text"} {
		if strings.Contains(buf.String(), secret) {
			t.Fatalf("%q reached the log", secret)
		}
	}
}

// A browser that is signed in, and the pages anyone may open, add
// nothing: the log stays readable.
func TestAuthLog_SignedInUseLogsNothing(t *testing.T) {
	e := newEnv(t)
	buf := captureLog(t)
	for _, target := range []string{"/", "/saved", "/api/gather-state"} {
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, signedInCookieRequest("GET", target))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", target, rec.Code)
		}
	}
	if rec := e.do("GET", "/", nil, ""); rec.Code != http.StatusOK {
		t.Fatalf("bearer GET / = %d", rec.Code)
	}
	for _, target := range []string{"/healthz", "/login", "/static/favicon.png"} {
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, httptest.NewRequest("GET", target, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", target, rec.Code)
		}
	}
	if got := authLines(buf); len(got) != 0 {
		t.Fatalf("log: %q, want nothing", got)
	}
}

func TestDeviceKind(t *testing.T) {
	cases := map[string]string{
		uaPhone:  "iphone",
		uaLaptop: "mac",
		"Mozilla/5.0 (iPad; CPU OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1": "ipad",
		"Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36":          "android",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36":                "windows",
		"Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0":                                                         "linux",
		"curl/8.7.1": "other",
		"":           "other",
	}
	for ua, want := range cases {
		if got := deviceKind(ua); got != want {
			t.Errorf("deviceKind(%q) = %q, want %q", ua, got, want)
		}
	}
}
