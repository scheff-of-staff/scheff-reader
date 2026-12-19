package web

import (
	"log"
	"net/http"
	"strings"
)

// Sign-in leaves a trail in the log, so "it keeps asking for the
// token" can be answered from the server: was there a cookie, did it
// match, was a sign-in refused, did someone sign out. A line names a
// verdict and two known words about the request. It never copies
// anything the request carried: no token, cookie value, address or
// raw header.

// logAuth writes one sign-in line.
func logAuth(r *http.Request, what string) {
	log.Printf("auth: %s (site=%s, device=%s)", what, fetchSite(r), deviceKind(r.UserAgent()))
}

// fetchSite is how the browser classed the request: its Sec-Fetch-Site
// header, reduced to the four values the header can have. A strict
// session cookie is not sent on a "cross-site" arrival, which shows
// here as "no session cookie" with site=cross-site.
func fetchSite(r *http.Request) string {
	switch v := r.Header.Get("Sec-Fetch-Site"); v {
	case "same-origin", "same-site", "cross-site", "none":
		return v
	case "":
		return "not-sent"
	default:
		return "other"
	}
}

// deviceKind names the kind of device a User-Agent claims, coarsely:
// enough to tell the phone's lines from the laptop's.
func deviceKind(ua string) string {
	for _, k := range []struct{ mark, kind string }{
		{"iPhone", "iphone"},
		{"iPad", "ipad"},
		{"Android", "android"},
		{"Macintosh", "mac"},
		{"Windows", "windows"},
		{"Linux", "linux"},
	} {
		if strings.Contains(ua, k.mark) {
			return k.kind
		}
	}
	return "other"
}

// why says what a turned-away request lacked.
func (a *auth) why(r *http.Request) string {
	if strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		return "bearer token doesn't match"
	}
	cookie := "session cookie doesn't match"
	if _, err := r.Cookie(sessionCookie); err != nil {
		cookie = "no session cookie"
	}
	if a.tailnet != nil {
		_, why := a.tailnet.check(r)
		cookie += ", tailnet=" + why
	}
	return cookie
}

// refusedSignIn says how a refused token differed, without the token:
// a paste that picked up a space, or a different secret altogether.
func (a *auth) refusedSignIn(given string) string {
	if len(given) == len(a.token) {
		return "sign-in refused: right length, wrong value"
	}
	return "sign-in refused: wrong length"
}
