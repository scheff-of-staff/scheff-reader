package web

import (
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/scheff-of-staff/scheff-reader/internal/store"
)

// itemPathRe accepts only files directly in the three reading folders.
// The store re-validates; this keeps the error message specific.
var itemPathRe = regexp.MustCompile(`^07_Reading/(queue|saved|archive)/([A-Za-z0-9._-]+\.md)$`)

type queueItemView struct {
	RelPath  string
	Title    string
	URL      string
	Source   string
	Interest string
	Score    int
	Summary  string
	Bullets  []string
	People   []string
	Added    string // relative time
}

type savedItemView struct {
	RelPath      string
	Title        string
	URL          string
	Interest     string
	Score        int
	SavedAt      string // relative time
	Source       string
	SenderLabel  string
	Reason       string
	SourceDigest string
}

type gatherView struct {
	Added  int
	Aged   int
	Errors []string
}

func (s *server) toQueueView(it store.Item) queueItemView {
	return queueItemView{RelPath: it.RelPath, Title: it.Title, URL: it.URL, Source: it.Source, Interest: it.Interest,
		Score: int(it.Score), Summary: it.Summary, Bullets: it.Bullets, People: it.People, Added: s.relativeTime(it.AddedAt)}
}

func (s *server) toSavedView(it store.Item) savedItemView {
	return savedItemView{RelPath: it.RelPath, Title: it.Title, URL: it.URL, Interest: it.Interest, Score: int(it.Score),
		SavedAt: s.relativeTime(it.SavedAt), Source: it.Source, SenderLabel: it.SenderLabel, Reason: it.Reason,
		SourceDigest: it.SourceDigest}
}

// handleQueue renders the reading queue: "New today" (added in the last
// 24 hours) above "Your queue", plus a glimpse of the library and the
// interests manager.
func (s *server) handleQueue(w http.ResponseWriter, r *http.Request) {
	data := struct {
		Auth       bool
		NewToday   []queueItemView
		Queue      []queueItemView
		Gather     gatherView
		GatherAgo  string
		SavedItems []savedItemView
		SavedTotal int
		Interests  []string
		CanGather  bool
		Gathering  bool
	}{Auth: s.auth.token != "", CanGather: s.cfg.Gather != nil}
	if s.cfg.Gather != nil {
		data.Gathering = s.cfg.Gather.Status().Running
	}

	st := s.cfg.Store
	if interests, err := st.InterestLines(); err != nil {
		log.Printf("interests: %v", err)
	} else {
		data.Interests = interests
	}
	if gs, err := st.GatherState(); err != nil {
		log.Printf("gather state: %v", err)
	} else if t, err := time.Parse(time.RFC3339, gs.LastRun); err == nil {
		data.GatherAgo = s.relativeTime(t)
		if gs.LastStats != nil {
			data.Gather = gatherView{Added: gs.LastStats.Added, Aged: gs.LastStats.Aged, Errors: gs.LastStats.Errors}
		}
	}
	items, err := st.List(store.Queue)
	if err != nil {
		log.Printf("list queue: %v", err)
	}
	cutoff := s.now().Add(-24 * time.Hour)
	for _, it := range items {
		if it.AddedAt.After(cutoff) {
			data.NewToday = append(data.NewToday, s.toQueueView(it))
		} else {
			data.Queue = append(data.Queue, s.toQueueView(it))
		}
	}
	saved, err := st.List(store.Saved)
	if err != nil {
		log.Printf("list saved: %v", err)
	}
	data.SavedTotal = len(saved)
	for i := 0; i < len(saved) && i < 10; i++ {
		data.SavedItems = append(data.SavedItems, s.toSavedView(saved[i]))
	}
	s.render(w, "queue.html", data)
}

// handleSaved renders the whole saved library, newest first.
func (s *server) handleSaved(w http.ResponseWriter, r *http.Request) {
	saved, err := s.cfg.Store.List(store.Saved)
	if err != nil {
		log.Printf("list saved: %v", err)
	}
	rows := make([]savedItemView, 0, len(saved))
	for _, it := range saved {
		rows = append(rows, s.toSavedView(it))
	}
	s.render(w, "saved.html", struct {
		Auth       bool
		SavedItems []savedItemView
		Total      int
	}{s.auth.token != "", rows, len(rows)})
}

var actionVerbs = map[store.Action]string{
	store.Save:    "Saved to your library",
	store.Done:    "Marked done (archived)",
	store.Discard: "Discarded; it won't come back",
	store.Restore: "Back in your queue",
}

// handleItem applies Save / Done / Discard / Restore. On success the
// card is replaced by a one-line note, so the list doesn't jump.
func (s *server) handleItem(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		fragmentErr(w, "Bad form.")
		return
	}
	m := itemPathRe.FindStringSubmatch(strings.TrimSpace(r.PostFormValue("item_path")))
	if m == nil {
		fragmentErr(w, "Invalid item.")
		return
	}
	action := store.Action(strings.TrimSpace(r.PostFormValue("action")))
	verb, ok := actionVerbs[action]
	if !ok {
		fragmentErr(w, "Unknown action.")
		return
	}
	if _, err := s.cfg.Store.Act(m[1], m[2], action); err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			fragmentErr(w, "That item is gone (already moved?). Reload the page.")
		case errors.Is(err, store.ErrNotAllowed):
			fragmentErr(w, strings.TrimPrefix(err.Error(), store.ErrNotAllowed.Error()+": "))
		default:
			log.Printf("item %s %s: %v", action, m[2], err)
			fragmentErr(w, "Couldn't update the item.")
		}
		return
	}
	log.Printf("item %s: %s/%s", action, m[1], m[2])
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = fmt.Fprintf(w, `<li class="q-item q-gone" role="status">%s.</li>`, template.HTMLEscapeString(verb))
}

// handleUnsave removes an item from the library; the empty response
// makes htmx drop the row.
func (s *server) handleUnsave(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		fragmentErr(w, "Bad form.")
		return
	}
	m := itemPathRe.FindStringSubmatch(strings.TrimSpace(r.PostFormValue("saved_path")))
	if m == nil || m[1] != store.Saved {
		fragmentErr(w, "Invalid saved item.")
		return
	}
	if _, err := s.cfg.Store.Unsave(m[2]); err != nil {
		log.Printf("unsave %s: %v", m[2], err)
		fragmentErr(w, "Unsave failed.")
		return
	}
	log.Printf("unsave: %s", m[2])
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
}

// handleInterestsAdd adds a topic to 06_Reference/interests.md: an
// explicit operator action, the only way the reader writes there.
func (s *server) handleInterestsAdd(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		fragmentErr(w, "Bad form.")
		return
	}
	topic := r.PostFormValue("topic")
	_, note, err := s.cfg.Store.AddInterest(topic)
	if err != nil {
		fragmentErr(w, interestError(err, "Add"))
		return
	}
	log.Printf("interests: add (%d chars): %s", len(topic), note)
	fragmentOK(w, fmt.Sprintf("<strong>%s</strong> %s", template.HTMLEscapeString(strings.TrimSpace(topic)), template.HTMLEscapeString(note)))
}

// handleInterestsRemove removes a topic; the empty response drops the
// row (also on a stale click, when it was already gone).
func (s *server) handleInterestsRemove(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		fragmentErr(w, "Bad form.")
		return
	}
	if _, _, err := s.cfg.Store.RemoveInterest(r.PostFormValue("topic")); err != nil {
		fragmentErr(w, interestError(err, "Remove"))
		return
	}
	log.Print("interests: remove")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
}

func interestError(err error, verb string) string {
	switch {
	case errors.Is(err, store.ErrInvalidTopic):
		msg := err.Error()
		if i := strings.LastIndex(msg, "\n"); i >= 0 {
			msg = msg[i+1:]
		}
		return strings.ToUpper(msg[:1]) + msg[1:] + "."
	case errors.Is(err, store.ErrNotFound):
		return "interests.md is missing from 06_Reference/."
	default:
		log.Printf("interests %s: %v", strings.ToLower(verb), err)
		return verb + " failed."
	}
}

func (s *server) relativeTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := s.now().Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 48*time.Hour:
		return "yesterday"
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	default:
		return t.Format("Jan 2")
	}
}

// handleGatherNow starts a gather from the queue page.
func (s *server) handleGatherNow(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Gather == nil {
		fragmentErr(w, "Gathering isn't set up on this reader.")
		return
	}
	if !s.cfg.Gather.Start() {
		fragmentErr(w, "A gather is already running. Refresh in a minute or two.")
		return
	}
	log.Print("gather: started (Gather now)")
	fragmentOK(w, "Gathering… new items appear here in a minute or two. Refresh to see them.")
}

// handleAPIGather starts a gather for an orchestrator's schedule:
// 202 started, 409 already running.
func (s *server) handleAPIGather(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Gather == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "gather not configured"})
		return
	}
	if !s.cfg.Gather.Start() {
		writeJSON(w, http.StatusConflict, map[string]string{"status": "running"})
		return
	}
	log.Print("gather: started (API)")
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "started"})
}

// handleAPIGatherStatus reports whether a gather is running and the
// last completed run (from gather_state.json, which survives restarts).
func (s *server) handleAPIGatherStatus(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"running": false}
	if s.cfg.Gather != nil {
		st := s.cfg.Gather.Status()
		out["running"] = st.Running
		if st.LastErr != "" {
			out["last_error"] = st.LastErr
		}
	}
	if gs, err := s.cfg.Store.GatherState(); err == nil && gs.LastRun != "" {
		out["last_run"] = gs.LastRun
		out["last_stats"] = gs.LastStats
	}
	writeJSON(w, http.StatusOK, out)
}
