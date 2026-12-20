package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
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
	Link     string // the tracked link the page uses for URL
	Opened   string // relative time of the last open; "" if never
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
	Link         string // the tracked link the page uses for URL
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
	v := queueItemView{RelPath: it.RelPath, Title: it.Title, URL: it.URL, Link: s.goLink(it.URL), Source: it.Source, Interest: it.Interest,
		Score: int(it.Score), Summary: it.Summary, Bullets: it.Bullets, People: it.People, Added: s.relativeTime(it.AddedAt)}
	if it.Opens > 0 {
		v.Opened = s.relativeTime(it.LastOpenedAt)
	}
	return v
}

func (s *server) toSavedView(it store.Item) savedItemView {
	return savedItemView{RelPath: it.RelPath, Title: it.Title, URL: it.URL, Link: s.goLink(it.URL), Interest: it.Interest, Score: int(it.Score),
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
		Opened     int // queue items opened at least once, for "Hide opened"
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
		if it.Opens > 0 {
			data.Opened++
		}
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
// card collapses to a one-line note, so the list doesn't jump, and the
// counts update out of band. A failure stays on the card.
func (s *server) handleItem(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		rowErr(w, r, "Bad form.")
		return
	}
	m := itemPathRe.FindStringSubmatch(strings.TrimSpace(r.PostFormValue("item_path")))
	if m == nil {
		rowErr(w, r, "Invalid item.")
		return
	}
	action := store.Action(strings.TrimSpace(r.PostFormValue("action")))
	verb, ok := actionVerbs[action]
	if !ok {
		rowErr(w, r, "Unknown action.")
		return
	}
	if _, err := s.cfg.Store.Act(m[1], m[2], action); err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			// Moved already (another device, another tab): the card
			// collapses to the note instead of offering dead buttons.
			if backToPage(w, r) {
				return
			}
			s.setCounts(w, true, nil)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, `<li class="q-item q-gone" role="status"><span class="form-result err">Already moved (on another device?).</span></li>`)
			return
		case errors.Is(err, store.ErrNotAllowed):
			rowErr(w, r, strings.TrimPrefix(err.Error(), store.ErrNotAllowed.Error()+": "))
			return
		default:
			log.Printf("item %s %s: %v", action, m[2], err)
			rowErr(w, r, "Couldn't update the item.")
			return
		}
	}
	log.Printf("item %s: %s/%s", action, m[1], m[2])
	if backToPage(w, r) {
		return
	}
	s.setCounts(w, true, nil)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = fmt.Fprintf(w, `<li class="q-item q-gone" role="status">%s.</li>`, template.HTMLEscapeString(verb))
}

// handleItemRow renders one queue item's row again. A source link
// opens in a new tab and the open is recorded there (golink.go); the
// queue page asks for the row afterwards, so the tab the operator comes
// back to shows it without a reload. Anything that isn't a queue item
// answers 404, which the page ignores: the row stays as it is.
func (s *server) handleItemRow(w http.ResponseWriter, r *http.Request) {
	m := itemPathRe.FindStringSubmatch(strings.TrimSpace(r.URL.Query().Get("item_path")))
	if m == nil || m[1] != store.Queue {
		http.NotFound(w, r)
		return
	}
	it, err := s.cfg.Store.Get(m[1], m[2])
	if errors.Is(err, store.ErrNotFound) || (err == nil && it.URL == "") {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		log.Printf("item row %s: %v", m[2], err)
		http.Error(w, "the item couldn't be read", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := s.tpl.ExecuteTemplate(w, "queue-item", s.toQueueView(it)); err != nil {
		log.Printf("render queue-item: %v", err)
	}
}

// handleUnsave removes an item from the library; the empty response
// makes htmx drop the row.
func (s *server) handleUnsave(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		rowErr(w, r, "Bad form.")
		return
	}
	m := itemPathRe.FindStringSubmatch(strings.TrimSpace(r.PostFormValue("saved_path")))
	if m == nil || m[1] != store.Saved {
		rowErr(w, r, "Invalid saved item.")
		return
	}
	if _, err := s.cfg.Store.Unsave(m[2]); err != nil {
		log.Printf("unsave %s: %v", m[2], err)
		rowErr(w, r, "Unsave failed.")
		return
	}
	log.Printf("unsave: %s", m[2])
	if backToPage(w, r) {
		return
	}
	s.setCounts(w, false, nil)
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
	before, _ := s.cfg.Store.InterestLines()
	changed, note, err := s.cfg.Store.AddInterest(topic)
	if err != nil {
		fragmentErr(w, interestError(err, "Add"))
		return
	}
	log.Printf("interests: add (%d chars): %s", len(topic), note)
	if backToPage(w, r) {
		return
	}
	after, err := s.cfg.Store.InterestLines()
	if err != nil || !changed {
		fragmentOK(w, fmt.Sprintf("<strong>%s</strong> %s", template.HTMLEscapeString(strings.TrimSpace(topic)), template.HTMLEscapeString(note)))
		return
	}
	// The message goes next to Add; the new chip is appended to the
	// list out of band and the count updates through the header.
	s.setCounts(w, false, map[string]int{"interests-count": len(after)})
	fragmentOK(w, fmt.Sprintf("<strong>%s</strong> %s", template.HTMLEscapeString(strings.TrimSpace(topic)), template.HTMLEscapeString(note)))
	had := make(map[string]bool, len(before))
	for _, l := range before {
		had[l] = true
	}
	_, _ = io.WriteString(w, `<ul hx-swap-oob="beforeend:#interests-list">`)
	for _, l := range after {
		if !had[l] {
			if err := s.tpl.ExecuteTemplate(w, "interest-row", l); err != nil {
				log.Printf("render interest-row: %v", err)
			}
		}
	}
	_, _ = io.WriteString(w, `</ul>`)
}

// handleInterestsRemove removes a topic; the empty response drops the
// row (also on a stale click, when it was already gone).
func (s *server) handleInterestsRemove(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		rowErr(w, r, "Bad form.")
		return
	}
	if _, _, err := s.cfg.Store.RemoveInterest(r.PostFormValue("topic")); err != nil {
		rowErr(w, r, interestError(err, "Remove"))
		return
	}
	log.Print("interests: remove")
	if backToPage(w, r) {
		return
	}
	if lines, err := s.cfg.Store.InterestLines(); err == nil {
		s.setCounts(w, false, map[string]int{"interests-count": len(lines)})
	} else {
		s.setCounts(w, false, nil)
	}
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
	msg := "Gathering… new items show up here when it's done."
	if s.cfg.Gather.Start() {
		log.Print("gather: started (Gather now)")
	} else {
		msg = "A gather is already running; its new items show up here when it's done."
	}
	if backToPage(w, r) {
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, poller(msg))
}

// gatherPoller asks for the gather's state every few seconds and
// replaces itself with the answer. hx-target and hx-swap are explicit
// because it sits inside the Gather now form, whose own target would
// otherwise be inherited.
func poller(msg string) string {
	return `<span class="gather-poll" role="status" hx-get="/api/gather-state" hx-trigger="load delay:4s" hx-target="this" hx-swap="outerHTML">` +
		`<span class="form-result ok">` + template.HTMLEscapeString(msg) + `</span></span>`
}

// handleGatherState answers the poller: another poller while the
// gather runs; when it's done, what it found and a button that swaps
// the fresh lists into the page (no reload).
func (s *server) handleGatherState(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if s.cfg.Gather == nil {
		return
	}
	st := s.cfg.Gather.Status()
	if st.Running {
		_, _ = io.WriteString(w, poller("Gathering… new items show up here when it's done."))
		return
	}
	if st.LastErr != "" {
		_, _ = io.WriteString(w, `<span class="form-result err" role="status">The gather failed; see the reader's log.</span>`)
		return
	}
	added := 0
	if st.LastStats != nil {
		added = st.LastStats.Added
	}
	label, note := "Update the list", "Gather done: nothing new."
	if added > 0 {
		label = fmt.Sprintf("Show %d new", added)
		note = "Gather done."
	}
	_, _ = fmt.Fprintf(w, `<span class="form-result ok" role="status">%s</span> <button type="button" class="q-btn" hx-get="/" hx-select="#queue-lists" hx-target="#queue-lists" hx-swap="outerHTML">%s</button>`,
		template.HTMLEscapeString(note), template.HTMLEscapeString(label))
}

// rowErr answers a failed row action. The form swaps its whole row, so
// the message is re-aimed at the status slot inside the form: the row
// stays, the message lands where the operator tapped.
func rowErr(w http.ResponseWriter, r *http.Request, msg string) {
	if isNavigation(r) {
		http.Error(w, msg, http.StatusBadRequest)
		return
	}
	w.Header().Set("HX-Retarget", "find .q-status")
	w.Header().Set("HX-Reswap", "innerHTML")
	fragmentErr(w, msg)
}

// isNavigation is true for a native form submit: a tap before htmx has
// loaded (slow connection). htmx requests are fetches, not navigations.
func isNavigation(r *http.Request) bool {
	return r.Header.Get("Sec-Fetch-Mode") == "navigate"
}

// backToPage sends a native form submit back to its page (303) and
// reports whether it did. The page is the queue unless the form says
// it came from /saved.
func backToPage(w http.ResponseWriter, r *http.Request) bool {
	if !isNavigation(r) {
		return false
	}
	back := "/"
	if r.PostFormValue("back") == "/saved" {
		back = "/saved"
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
	return true
}

// setCounts sends the counts a row action changed in an HX-Trigger
// header ("counts-changed"); a listener on each page writes each value
// into the element with that id, where the page has one. Always the
// saved total; with queue also the two queue headings; plus extra.
// Must be called before the body is written.
func (s *server) setCounts(w http.ResponseWriter, queue bool, extra map[string]int) {
	counts := map[string]int{}
	if queue {
		if items, err := s.cfg.Store.List(store.Queue); err == nil {
			cutoff := s.now().Add(-24 * time.Hour)
			newToday := 0
			for _, it := range items {
				if it.AddedAt.After(cutoff) {
					newToday++
				}
			}
			counts["count-new"], counts["count-queue"] = newToday, len(items)-newToday
		}
	}
	if saved, err := s.cfg.Store.List(store.Saved); err == nil {
		counts["saved-total"] = len(saved)
	}
	for k, v := range extra {
		counts[k] = v
	}
	if b, err := json.Marshal(map[string]any{"counts-changed": counts}); err == nil {
		w.Header().Set("HX-Trigger", string(b))
	}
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
