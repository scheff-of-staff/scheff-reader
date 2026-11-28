package web

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"regexp"

	"github.com/scheff-of-staff/scheff-reader/internal/newsletter"
)

const newsletterPath = "/api/v1/newsletter"

const maxNewsletterBytes = 4 << 20

// Gmail ids are hex; other transports may use more, but never path
// characters.
var messageIDRe = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,200}$`)

// handleAPINewsletter takes one newsletter email from scheff-intake:
//
//	200 {"result": …}     processed and recorded (including a model that
//	                      answered badly, which is not retried)
//	200 "already seen"    this id was processed before; nothing to do
//	400 / 413             bad request (intake: don't retry)
//	503                   no model configured, or the model is down
//	                      (unreachable, timeout, 408/429/5xx): nothing
//	                      was recorded (intake: retry later, P5c)
//	500                   couldn't read or write the vault (retry later)
//
// Only metadata is logged, never the email's content.
func (s *server) handleAPINewsletter(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxNewsletterBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var msg newsletter.Message
	if err := dec.Decode(&msg); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "message too large"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	if _, err := dec.Token(); err != io.EOF {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "one JSON object expected"})
		return
	}
	switch {
	case !messageIDRe.MatchString(msg.ID):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "id is required ([A-Za-z0-9_.:-], up to 200)"})
		return
	case len(msg.From) > 1000, len(msg.Subject) > 2000:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "from or subject too long"})
		return
	}

	s.newsletterMu.Lock()
	defer s.newsletterMu.Unlock()
	p := s.cfg.Newsletter
	if p.Model == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "no model configured"})
		return
	}
	seen, err := p.Seen(msg.ID)
	if err != nil {
		log.Printf("newsletter %s: seen: %v", msg.ID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "couldn't read newsletter_seen.json"})
		return
	}
	if seen {
		log.Printf("newsletter %s: already seen", msg.ID)
		writeJSON(w, http.StatusOK, map[string]string{"id": msg.ID, "result": "already seen"})
		return
	}
	results, err := p.Process(r.Context(), msg)
	if err != nil || len(results) != 1 {
		log.Printf("newsletter %s: %v", msg.ID, err)
		switch {
		case errors.Is(err, newsletter.ErrModelUnavailable):
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "model unavailable; not recorded, retry later"})
		case errors.Is(err, newsletter.ErrNoModel):
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "newsletter not processed"})
		default:
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "newsletter not processed"})
		}
		return
	}
	res := results[0]
	added := 0
	if res.Added != nil {
		added = *res.Added
	}
	log.Printf("newsletter %s: %s (added %d)", msg.ID, res.Result, added)
	writeJSON(w, http.StatusOK, res)
}
