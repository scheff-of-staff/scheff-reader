package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const sessionCookie = "reader_session"

// sessionMaxAge: a browser stays signed in this long after the last page
// it opened (every signed-in GET renews the cookie).
const sessionMaxAge = 30 * 24 * 3600

// auth gates every non-public route behind the shared token. Browsers
// sign in once at /login and get an HttpOnly, SameSite=Strict cookie
// holding an HMAC of the token (never the token itself), renewed while
// they use the site; scripts and other services send
// "Authorization: Bearer <token>".
type auth struct {
	token   string
	session string // expected cookie value
	secure  bool
	// apiToken, when set, is the only credential /api/v1/ accepts, and
	// it is accepted nowhere else.
	apiToken string
	// intakeToken, when set, is the only credential the newsletter
	// endpoint accepts, and it opens nothing else.
	intakeToken string
	// picksToken, when set, is the only credential the picks endpoint
	// accepts, and it opens nothing else.
	picksToken string
	// tailnet, when set, lets the operator's tailnet login in where the
	// cookie would (tailnet.go).
	tailnet *tailnetID
}

func newAuth(token string, secure bool) *auth {
	a := &auth{token: token, secure: secure}
	if token != "" {
		m := hmac.New(sha256.New, []byte(token))
		m.Write([]byte("scheff-reader-session-v1"))
		a.session = hex.EncodeToString(m.Sum(nil))
	}
	return a
}

func equal(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func (a *auth) ok(r *http.Request) bool {
	if a.token == "" {
		return true
	}
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return equal(strings.TrimPrefix(h, "Bearer "), a.token)
	}
	return a.cookieOK(r) || a.tailnetOK(r)
}

func (a *auth) tailnetOK(r *http.Request) bool {
	if a.tailnet == nil {
		return false
	}
	ok, _ := a.tailnet.check(r)
	return ok
}

func (a *auth) cookieOK(r *http.Request) bool {
	c, err := r.Cookie(sessionCookie)
	return err == nil && a.session != "" && equal(c.Value, a.session)
}

// setSession sets (or renews) the browser's session cookie.
func (a *auth) setSession(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    a.session,
		Path:     "/",
		MaxAge:   sessionMaxAge,
		HttpOnly: true,
		Secure:   a.secure,
		SameSite: http.SameSiteStrictMode,
	})
}

func bearerIs(r *http.Request, token string) bool {
	h := r.Header.Get("Authorization")
	return strings.HasPrefix(h, "Bearer ") && equal(strings.TrimPrefix(h, "Bearer "), token)
}

// public paths need no session. A tracked link (golink.go) is on the
// list because it carries its own signature, checked by its handler:
// exactly one segment under /go/, so nothing else rides along.
func public(path string) bool {
	if rest, ok := strings.CutPrefix(path, goPrefix); ok {
		return rest != "" && !strings.Contains(rest, "/")
	}
	return path == "/healthz" || path == "/login" || path == "/favicon.ico" || strings.HasPrefix(path, "/static/")
}

func (a *auth) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a.intakeToken != "" && r.URL.Path == newsletterPath {
			if bearerIs(r, a.intakeToken) {
				next.ServeHTTP(w, r)
				return
			}
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "intake token required"})
			return
		}
		if a.picksToken != "" && r.URL.Path == picksPath {
			if bearerIs(r, a.picksToken) {
				next.ServeHTTP(w, r)
				return
			}
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "picks token required"})
			return
		}
		if a.intakeToken != "" && bearerIs(r, a.intakeToken) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "the intake token only opens " + newsletterPath})
			return
		}
		if a.picksToken != "" && bearerIs(r, a.picksToken) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "the picks token only opens " + picksPath})
			return
		}
		if a.apiToken != "" && strings.HasPrefix(r.URL.Path, "/api/v1/") {
			h := r.Header.Get("Authorization")
			if strings.HasPrefix(h, "Bearer ") && equal(strings.TrimPrefix(h, "Bearer "), a.apiToken) {
				next.ServeHTTP(w, r)
				return
			}
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "API token required"})
			return
		}
		if public(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		if a.ok(r) {
			// A page opened with the cookie pushes its expiry out again,
			// so a device in use stays signed in. The value never
			// changes, so this grants nothing a held cookie doesn't.
			if r.Method == http.MethodGet && r.Header.Get("Authorization") == "" && a.cookieOK(r) {
				a.setSession(w)
			}
			next.ServeHTTP(w, r)
			return
		}
		if r.Method == http.MethodGet && !strings.HasPrefix(r.URL.Path, "/api/") {
			logAuth(r, "sign-in asked for: "+a.why(r))
			http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
			return
		}
		logAuth(r, "request refused: "+a.why(r))
		// An htmx action after the session expired: send the page to
		// the sign-in form instead of failing silently.
		if r.Header.Get("HX-Request") == "true" {
			next := "/"
			if u, err := url.Parse(r.Header.Get("HX-Current-URL")); err == nil && u.Path != "" {
				next = safeNext(u.Path)
			}
			w.Header().Set("HX-Redirect", "/login?next="+url.QueryEscape(next))
		}
		http.Error(w, "sign in required", http.StatusUnauthorized)
	})
}

// safeNext keeps post-login redirects on this site: a single leading
// slash, no scheme, no "//" or "/\" host trick.
func safeNext(next string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.HasPrefix(next, "/\\") {
		return "/"
	}
	if u, err := url.Parse(next); err != nil || u.Scheme != "" || u.Host != "" {
		return "/"
	}
	return next
}

func (s *server) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	if s.auth.token == "" || s.auth.ok(r) {
		http.Redirect(w, r, safeNext(r.URL.Query().Get("next")), http.StatusSeeOther)
		return
	}
	s.render(w, "login.html", map[string]any{"Next": safeNext(r.URL.Query().Get("next"))})
}

func (s *server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	next := safeNext(r.PostFormValue("next"))
	if s.auth.token == "" {
		http.Redirect(w, r, next, http.StatusSeeOther)
		return
	}
	if !equal(r.PostFormValue("token"), s.auth.token) {
		logAuth(r, s.auth.refusedSignIn(r.PostFormValue("token")))
		time.Sleep(400 * time.Millisecond) // blunt guessing; tailnet-only anyway
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		s.render(w, "login.html", map[string]any{"Next": next, "Failed": true})
		return
	}
	s.auth.setSession(w)
	logAuth(r, "signed in")
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *server) handleLogout(w http.ResponseWriter, r *http.Request) {
	logAuth(r, "signed out")
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: s.auth.secure, SameSite: http.SameSiteStrictMode,
	})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}
