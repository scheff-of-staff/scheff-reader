package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log"
	"net/http"
	"net/url"

	"github.com/scheff-of-staff/scheff-reader/internal/store"
)

// Tracked links. A source link on the reader's pages (and, later, in a
// mailed brief) is /go/<id>?t=<signature>: the reader records the open
// in the item's file and forwards to the article.
//
// The link is its own credential, because the place it is followed from
// (a mail app's browser) has no session. What it grants is small: count
// one open of one item and learn that item's address. So:
//
//   - the signature is an HMAC over the id, keyed from the sign-in token
//     (never the token itself); a link from another token, or after a
//     rotation, is worth nothing;
//   - the destination is the item's stored URL, never a parameter, and
//     only http(s) with a host: this cannot be used to redirect anywhere
//     the reading list doesn't already point;
//   - every refusal is the same 404, so a guess learns nothing;
//   - the redirect sends no referrer, so the article's site never sees
//     the reader's address, and is never cached.

const goPrefix = "/go/"

// newLinkKey derives the signing key from the sign-in token. Empty
// token (a reader bound to localhost, no auth): no key, plain links.
func newLinkKey(token string) []byte {
	if token == "" {
		return nil
	}
	m := hmac.New(sha256.New, []byte(token))
	m.Write([]byte("scheff-reader-go-key-v1"))
	return m.Sum(nil)
}

// linkSig is the signature for an item id: 128 bits, URL-safe.
func (s *server) linkSig(id string) string {
	m := hmac.New(sha256.New, s.linkKey)
	m.Write([]byte("go-v1\n" + id))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil)[:16])
}

// goLink is the tracked link for an item's URL: what the pages put in
// place of the source address.
func (s *server) goLink(itemURL string) string {
	id := store.ItemID(itemURL)
	if id == "" {
		return itemURL
	}
	if s.linkKey == nil {
		return goPrefix + id
	}
	return goPrefix + id + "?t=" + s.linkSig(id)
}

// webAddress reports whether u is an absolute http(s) URL with a host:
// the only kind of destination a tracked link forwards to.
func webAddress(u string) bool {
	p, err := url.Parse(u)
	return err == nil && (p.Scheme == "http" || p.Scheme == "https") && p.Host != ""
}

// handleGo records the open and forwards to the item's source. It runs
// without a session (see public); the signature is checked here.
func (s *server) handleGo(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.linkKey != nil && !equal(r.URL.Query().Get("t"), s.linkSig(id)) {
		http.NotFound(w, r)
		return
	}
	it, err := s.cfg.Store.FindByID(id)
	if errors.Is(err, store.ErrNotFound) || (err == nil && !webAddress(it.URL)) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		log.Printf("go: find %s: %v", id, err)
		http.Error(w, "the reading list couldn't be read", http.StatusInternalServerError)
		return
	}
	// A HEAD is a link checker, not a reader. A failed write must not
	// keep the operator from the article.
	if r.Method == http.MethodGet {
		if err := s.cfg.Store.RecordOpen(it.Folder, it.Name); err != nil {
			log.Printf("go: record open %s: %v", id, err)
		}
	}
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, it.URL, http.StatusFound)
}
