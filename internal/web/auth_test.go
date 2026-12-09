package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/scheff-of-staff/scheff-reader/internal/store"
)

// sessionFor returns the HMAC-based cookie value that the server derives
// from the given token. It is deterministic and depends only on the token.
func sessionFor(token string) string {
	return newAuth(token, true).session
}

// signedInCookieRequest builds a same-origin request carrying a valid
// session cookie for testToken.
func signedInCookieRequest(method, target string) *http.Request {
	req := httptest.NewRequest(method, target, nil)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: sessionFor(testToken)})
	return req
}

// --- logout ---------------------------------------------------------------

func TestLogoutSignedIn(t *testing.T) {
	e := newEnv(t)
	req := signedInCookieRequest("POST", "/logout")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/login" {
		t.Fatalf("Location = %q, want /login", loc)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("got %d Set-Cookie values, want 1", len(cookies))
	}
	c := cookies[0]
	if c.Name != sessionCookie {
		t.Errorf("cookie name = %q, want %q", c.Name, sessionCookie)
	}
	if c.Value != "" {
		t.Errorf("cookie value = %q, want empty", c.Value)
	}
	if c.MaxAge >= 0 {
		// MaxAge=-1 on the server serialises as Max-Age=0 and parses back as -1.
		t.Errorf("cookie MaxAge = %d, want < 0 (delete)", c.MaxAge)
	}
	if c.Path != "/" {
		t.Errorf("cookie Path = %q, want /", c.Path)
	}
	if !c.HttpOnly {
		t.Error("logout cookie is not HttpOnly")
	}
	if !c.Secure {
		t.Error("logout cookie is not Secure")
	}
	if c.SameSite != http.SameSiteStrictMode {
		t.Errorf("cookie SameSite = %v, want Strict", c.SameSite)
	}
}

func TestLogoutInsecureCookie(t *testing.T) {
	st := store.New(t.TempDir())
	h, err := New(Config{Store: st, Token: testToken, InsecureCookie: true})
	if err != nil {
		t.Fatal(err)
	}
	// Compute session for this server (same token, insecure flag only affects Secure attribute).
	req := httptest.NewRequest("POST", "/logout", nil)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: sessionFor(testToken)})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", rec.Code)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("got %d cookies, want 1", len(cookies))
	}
	if cookies[0].Secure {
		t.Error("InsecureCookie server set the Secure flag on the logout cookie")
	}
}

func TestLogoutNotSignedIn(t *testing.T) {
	e := newEnv(t)
	req := httptest.NewRequest("POST", "/logout", nil)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	// No session cookie, no bearer token.
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if cookies := rec.Result().Cookies(); len(cookies) != 0 {
		t.Fatalf("got %d Set-Cookie values, want 0", len(cookies))
	}
}

func TestLogoutCrossSite(t *testing.T) {
	e := newEnv(t)
	req := httptest.NewRequest("POST", "/logout", nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: sessionFor(testToken)})
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if cookies := rec.Result().Cookies(); len(cookies) != 0 {
		t.Fatalf("cookie was cleared on cross-site request; got %d Set-Cookie values", len(cookies))
	}
}

// --- GET /login -----------------------------------------------------------

func TestLoginPageAlreadySignedIn(t *testing.T) {
	e := newEnv(t)

	t.Run("cookie", func(t *testing.T) {
		req := signedInCookieRequest("GET", "/login?next=/saved")
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("status = %d, want 303", rec.Code)
		}
		if loc := rec.Header().Get("Location"); loc != "/saved" {
			t.Fatalf("Location = %q, want /saved", loc)
		}
	})

	t.Run("bearer", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/login?next=/saved", nil)
		req.Header.Set("Authorization", "Bearer "+testToken)
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("status = %d, want 303", rec.Code)
		}
		if loc := rec.Header().Get("Location"); loc != "/saved" {
			t.Fatalf("Location = %q, want /saved", loc)
		}
	})

	t.Run("offsite-double-slash", func(t *testing.T) {
		// "//evil.example/" must be sanitised to "/" by safeNext.
		req := signedInCookieRequest("GET", "/login?next=//evil.example/")
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("status = %d, want 303", rec.Code)
		}
		if loc := rec.Header().Get("Location"); loc != "/" {
			t.Fatalf("open-redirect via //: Location = %q, want /", loc)
		}
	})

	t.Run("offsite-scheme", func(t *testing.T) {
		// "https://evil.example/" must be sanitised to "/".
		next := url.QueryEscape("https://evil.example/")
		req := signedInCookieRequest("GET", "/login?next="+next)
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("status = %d, want 303", rec.Code)
		}
		if loc := rec.Header().Get("Location"); loc != "/" {
			t.Fatalf("open-redirect via scheme: Location = %q, want /", loc)
		}
	})
}

func TestLoginPageNoToken(t *testing.T) {
	// A server configured with AllowNoAuth (no token) should redirect
	// immediately from GET /login, just as it would if the user were
	// already signed in.
	st := store.New(t.TempDir())
	h, err := New(Config{Store: st, AllowNoAuth: true})
	if err != nil {
		t.Fatal(err)
	}

	t.Run("redirects-to-safe-next", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/login?next=/saved", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("status = %d, want 303", rec.Code)
		}
		if loc := rec.Header().Get("Location"); loc != "/saved" {
			t.Fatalf("Location = %q, want /saved", loc)
		}
	})

	t.Run("offsite-next-becomes-root", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/login?next="+url.QueryEscape("//evil.example/"), nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("status = %d, want 303", rec.Code)
		}
		if loc := rec.Header().Get("Location"); loc != "/" {
			t.Fatalf("open-redirect on no-token server: Location = %q, want /", loc)
		}
	})
}

// --- POST /login ----------------------------------------------------------

func TestLoginWrongToken(t *testing.T) {
	e := newEnv(t)
	body := url.Values{"token": {"definitely-wrong-token"}, "next": {"/saved"}}.Encode()
	req := httptest.NewRequest("POST", "/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req) // handler sleeps 400 ms by design

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if cookies := rec.Result().Cookies(); len(cookies) != 0 {
		t.Fatalf("got %d cookies after wrong token, want 0", len(cookies))
	}
	// The login form should be rendered again.
	if !strings.Contains(rec.Body.String(), "Scheff Reader") {
		t.Error("response body does not look like the login form")
	}
	if !strings.Contains(rec.Body.String(), "That token didn&#39;t match") &&
		!strings.Contains(rec.Body.String(), "That token didn't match") {
		t.Error("failure message not present in response")
	}
}

func TestLoginMalformedBody(t *testing.T) {
	e := newEnv(t)
	// "%zz" is an invalid percent-encoded sequence; ParseForm must reject it.
	req := httptest.NewRequest("POST", "/login", strings.NewReader("token=%zz"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestLoginNoToken(t *testing.T) {
	// A server with AllowNoAuth should redirect to next without setting a cookie.
	st := store.New(t.TempDir())
	h, err := New(Config{Store: st, AllowNoAuth: true})
	if err != nil {
		t.Fatal(err)
	}
	body := url.Values{"next": {"/saved"}}.Encode()
	req := httptest.NewRequest("POST", "/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/saved" {
		t.Fatalf("Location = %q, want /saved", loc)
	}
	if cookies := rec.Result().Cookies(); len(cookies) != 0 {
		t.Fatalf("got %d cookies on no-token POST /login, want 0", len(cookies))
	}
}

func TestLoginInsecureCookie(t *testing.T) {
	// InsecureCookie must drop the Secure flag on the login cookie.
	st := store.New(t.TempDir())
	h, err := New(Config{Store: st, Token: testToken, InsecureCookie: true})
	if err != nil {
		t.Fatal(err)
	}
	body := url.Values{"token": {testToken}, "next": {"/"}}.Encode()
	req := httptest.NewRequest("POST", "/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", rec.Code)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("got %d cookies, want 1", len(cookies))
	}
	if cookies[0].Secure {
		t.Error("InsecureCookie server set the Secure flag on the login cookie")
	}
}

// --- safeNext (unit table) ------------------------------------------------

func TestSafeNext(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"/saved", "/saved"},           // plain path: kept
		{"/saved?x=1", "/saved?x=1"},   // path with query: kept
		{"", "/"},                      // empty: becomes /
		{"saved", "/"},                 // no leading slash: becomes /
		{"//evil.example", "/"},        // double-slash host trick: becomes /
		{"/\\evil.example", "/"},       // slash-backslash host trick: becomes /
		{"https://evil.example/", "/"}, // absolute URL: becomes /
		{"/%zz", "/"},                  // invalid percent-encoding: becomes /
	}
	for _, tc := range cases {
		got := safeNext(tc.input)
		if got != tc.want {
			t.Errorf("safeNext(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

// --- htmx session expiry --------------------------------------------------

func TestHtmxNoSessionNoCurrentURL(t *testing.T) {
	// An htmx POST after the session has expired with no HX-Current-URL
	// should get 401 and an HX-Redirect to /login?next=%2F.
	e := newEnv(t)
	req := httptest.NewRequest("POST", "/api/item",
		strings.NewReader("item_path=x&action=save"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("HX-Request", "true")
	// Deliberately omit HX-Current-URL.
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if got := rec.Header().Get("HX-Redirect"); got != "/login?next=%2F" {
		t.Fatalf("HX-Redirect = %q, want /login?next=%%2F", got)
	}
}
