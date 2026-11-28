package store

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
)

// Action is a triage action on one item.
type Action string

// The four triage actions (docs/reading.md "Model").
const (
	Save    Action = "save"    // → saved/ (from any folder)
	Done    Action = "done"    // → archive/, reason "done" (not from saved/)
	Discard Action = "discard" // → archive/, reason "discarded", URL on the skip list (not from saved/)
	Restore Action = "restore" // archive/ → queue/
)

// Act applies a triage action and returns the item's new vault-relative
// path. Ported from reading_triage.json (item mode): front matter is
// edited in place, unknown fields are kept, and a name already taken in
// the destination gets a "-2", "-3", … suffix.
func (s *Store) Act(folder, name string, action Action) (string, error) {
	src, err := s.itemPath(folder, name)
	if err != nil {
		return "", err
	}
	switch action {
	case Save, Done, Discard, Restore:
	default:
		return "", fmt.Errorf("unknown action %q", action)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	raw, err := readFile(src)
	if err != nil {
		return "", err
	}
	fm, rest, ok := splitItem(raw)
	if !ok {
		return "", fmt.Errorf("item has no front matter: %s", s.RelPath(folder, name))
	}
	now := iso(s.now())
	url := fmGet(fm, "url")

	var toDir string
	switch action {
	case Save:
		toDir = Saved
		fm = fmSet(fm, "kind", "reading-saved")
		fm = fmSet(fm, "saved_at", now)
		fm = fmDel(fm, "archived_at")
		fm = fmDel(fm, "archive_reason")
	case Done, Discard:
		if folder == Saved {
			return "", fmt.Errorf("%w: saved items stay in the library", ErrNotAllowed)
		}
		toDir = Archive
		reason := "done"
		if action == Discard {
			reason = "discarded"
		}
		fm = fmSet(fm, "archived_at", now)
		fm = fmSet(fm, "archive_reason", reason)
	case Restore:
		if folder != Archive {
			return "", fmt.Errorf("%w: only archived items can be restored", ErrNotAllowed)
		}
		toDir = Queue
		fm = fmDel(fm, "archived_at")
		fm = fmDel(fm, "archive_reason")
		fm = fmSet(fm, "kind", "reading-item")
		fm = fmSet(fm, "added_at", now)
	}

	if action == Discard && url != "" {
		if err := s.appendDiscarded(url); err != nil {
			return "", err
		}
	}

	dst, err := s.freeName(toDir, name, src)
	if err != nil {
		return "", err
	}
	out := "---\n" + strings.TrimRight(fm, "\n") + "\n---" + rest
	if err := atomicWrite(dst, []byte(out)); err != nil {
		return "", err
	}
	if dst != src {
		if err := os.Remove(src); err != nil {
			return "", err
		}
	}
	return s.RelPath(toDir, nameOf(dst)), nil
}

// freeName picks <dir>/<name>, or <stem>-2.md, -3, … if taken (the item
// itself may keep its own name).
func (s *Store) freeName(dir, name, self string) (string, error) {
	dst, err := s.itemPath(dir, name)
	if err != nil {
		return "", err
	}
	stem := strings.TrimSuffix(name, ".md")
	for k := 2; exists(dst) && dst != self; k++ {
		if dst, err = s.itemPath(dir, fmt.Sprintf("%s-%d.md", stem, k)); err != nil {
			return "", err
		}
	}
	return dst, nil
}

func nameOf(path string) string {
	return path[strings.LastIndexAny(path, `/\`)+1:]
}

func (s *Store) appendDiscarded(url string) error {
	p := s.readingPath("discarded_urls.txt")
	if err := os.MkdirAll(s.readingPath(), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.WriteString(url + "\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// UnsaveResult reports what Unsave did.
type UnsaveResult struct {
	Removed       bool   // false when the item was already gone
	URL           string // the item's URL
	SourceDigest  string // legacy per-day digest it came from, if any
	DigestUpdated bool   // that digest's saved: list was edited
}

var (
	unsaveFMRe     = regexp.MustCompile(`\A---\n((?s:.*?))\n---\n?`)
	unsaveURLRe    = regexp.MustCompile(`(?m)^url:\s*["']?([^"'\n]+)["']?\s*$`)
	unsaveDigestRe = regexp.MustCompile(`(?m)^source_digest:\s*["']?([^"'\n]+)["']?\s*$`)
	digestNameRe   = regexp.MustCompile(`^07_Reading/[0-9]{4}-[0-9]{2}-[0-9]{2}\.md$`)
	digestFMRe     = regexp.MustCompile(`\A---\n((?s:.*?))\n---\n?((?s:.*))\z`)
	digestSavedRe  = regexp.MustCompile(`(?m)^saved:\s*(\[[^\]]*\])\s*$`)
)

// Unsave deletes a saved item (it leaves the library entirely) and, if
// it came from a legacy per-day digest, drops its URL from that
// digest's saved: list. Ported from reading_untriage.json.
func (s *Store) Unsave(name string) (UnsaveResult, error) {
	p, err := s.itemPath(Saved, name)
	if err != nil {
		return UnsaveResult{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	raw, err := readFile(p)
	if err == ErrNotFound {
		return UnsaveResult{}, nil
	}
	if err != nil {
		return UnsaveResult{}, err
	}
	var res UnsaveResult
	if m := unsaveFMRe.FindStringSubmatch(raw); m != nil {
		if u := unsaveURLRe.FindStringSubmatch(m[1]); u != nil {
			res.URL = strings.TrimSpace(u[1])
		}
		if d := unsaveDigestRe.FindStringSubmatch(m[1]); d != nil {
			res.SourceDigest = strings.TrimSpace(d[1])
		}
	}
	if res.SourceDigest != "" && res.URL != "" && digestNameRe.MatchString(res.SourceDigest) {
		updated, err := s.dropFromDigest(res.SourceDigest, res.URL)
		if err != nil {
			return res, err
		}
		res.DigestUpdated = updated
	}
	if err := os.Remove(p); err != nil {
		return res, err
	}
	res.Removed = true
	return res, nil
}

// dropFromDigest rewrites the digest's `saved: [...]` line without url.
func (s *Store) dropFromDigest(rel, url string) (bool, error) {
	p := s.readingPath(strings.TrimPrefix(rel, "07_Reading/"))
	raw, err := readFile(p)
	if err == ErrNotFound {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	m := digestFMRe.FindStringSubmatch(raw)
	if m == nil {
		return false, nil
	}
	fm := m[1]
	loc := digestSavedRe.FindStringSubmatchIndex(fm)
	if loc == nil {
		return false, nil
	}
	inner := fm[loc[2]+1 : loc[3]-1]
	var keep []string
	for _, part := range strings.Split(inner, ",") {
		// /^["']|["']$/g: one quote character off each end, at most.
		u := strings.TrimSpace(part)
		if u != "" && (u[0] == '"' || u[0] == '\'') {
			u = u[1:]
		}
		if u != "" && (u[len(u)-1] == '"' || u[len(u)-1] == '\'') {
			u = u[:len(u)-1]
		}
		if u != "" && u != url {
			keep = append(keep, jsonString(u))
		}
	}
	line := "saved: [" + strings.Join(keep, ", ") + "]"
	fm = fm[:loc[0]] + line + fm[loc[1]:]
	return true, atomicWrite(p, []byte("---\n"+fm+"\n---\n"+m[2]))
}

// jsonString is JSON.stringify for a string (no HTML escaping).
func jsonString(v string) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimSuffix(b.String(), "\n")
}
