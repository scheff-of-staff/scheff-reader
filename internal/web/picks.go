package web

import (
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/scheff-of-staff/scheff-reader/internal/store"
)

// GET /api/v1/picks: what to read next (store.Picks), for a host that
// shows a short list of its own, such as the Scheff dashboard. Each
// pick carries its tracked link, so the reader stays the only place
// that signs one and the only place that decides what is worth a look.
//
// The endpoint has its own token (Config.PicksToken): it reads this
// one list and opens nothing else, so the host's dashboard never holds
// a token that can start a gather or write to the library.

const picksPath = "/api/v1/picks"

const (
	picksDefault = 3
	picksMax     = 20
)

type pickView struct {
	Title string `json:"title"`
	// Path is the tracked link, relative to the reader's own address:
	// link to <reader>+path, never straight to url.
	Path     string `json:"path"`
	URL      string `json:"url"` // where it leads, for display
	Source   string `json:"source"`
	Interest string `json:"interest"`
	Score    int    `json:"score"`
	Summary  string `json:"summary"`
	AddedAt  string `json:"added_at"`
	New      bool   `json:"new"` // added in the last 24 hours
}

func (s *server) handleAPIPicks(w http.ResponseWriter, r *http.Request) {
	n := picksDefault
	if vals, ok := r.URL.Query()["n"]; ok {
		v, err := strconv.Atoi(vals[0])
		if err != nil || v < 1 || v > picksMax {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "n must be a whole number from 1 to " + strconv.Itoa(picksMax)})
			return
		}
		n = v
	}
	queue, err := s.cfg.Store.List(store.Queue)
	if err != nil {
		log.Printf("picks: list queue: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "the reading list couldn't be read"})
		return
	}
	now := s.now()
	unopened := 0
	for _, it := range queue {
		if it.Opens == 0 {
			unopened++
		}
	}
	picks := []pickView{}
	for _, it := range store.Picks(queue, now, n) {
		picks = append(picks, pickView{
			Title: it.Title, Path: s.goLink(it.URL), URL: it.URL, Source: it.Source, Interest: it.Interest,
			Score: int(it.Score), Summary: it.Summary, AddedAt: isoTime(it.AddedAt),
			New: it.AddedAt.After(now.Add(-store.FreshWindow)),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"generated_at": isoTime(now),
		"queue":        len(queue),
		"unopened":     unopened,
		"picks":        picks,
	})
}

// isoTime is the vault's timestamp shape (JavaScript's toISOString).
func isoTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}
