package store

import (
	"errors"
	"os"
	"regexp"
	"strings"
)

// Narrow file access for the newsletter intake (internal/newsletter),
// which writes queue items in its own format (newsletter fields, a
// "story" slug fallback) and keeps 07_Reading/newsletter_seen.json.
// Every name is validated here; nothing else under 07_Reading/ or
// 06_Reference/ is reachable through these.

// QueueNames lists every entry in queue/ (used to avoid name clashes).
func (s *Store) QueueNames() ([]string, error) {
	entries, err := os.ReadDir(s.readingPath(Queue))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out, nil
}

// CreateQueueFile writes a new queue item; it fails with os.ErrExist
// rather than overwrite one.
func (s *Store) CreateQueueFile(name, content string) error {
	p, err := s.itemPath(Queue, name)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.readingPath(Queue), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(content); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// NewsletterSeen reads 07_Reading/newsletter_seen.json ("" if absent).
func (s *Store) NewsletterSeen() (string, error) {
	raw, err := readFile(s.readingPath("newsletter_seen.json"))
	if err == ErrNotFound {
		return "", nil
	}
	return raw, err
}

// SaveNewsletterSeen replaces 07_Reading/newsletter_seen.json.
func (s *Store) SaveNewsletterSeen(content string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return atomicWrite(s.readingPath("newsletter_seen.json"), []byte(content))
}

// ReferenceText reads newsletter_senders.md or interests.md from
// 06_Reference/ ("" if absent).
func (s *Store) ReferenceText(name string) (string, error) {
	if name != "newsletter_senders.md" && name != "interests.md" {
		return "", errors.New("not a readable reference file")
	}
	raw, err := readFile(s.referencePath(name))
	if err == ErrNotFound {
		return "", nil
	}
	return raw, err
}

var rawURLRe = regexp.MustCompile(`(?m)^url:\s*"([^"]+)"`)

// RawURLs is the newsletter's dedupe set: each item's url as written
// (no normalisation: a "#story-2" fragment matters there) plus every
// non-empty line of discarded_urls.txt.
func (s *Store) RawURLs() (map[string]bool, error) {
	out := map[string]bool{}
	for _, dir := range []string{Queue, Saved, Archive} {
		entries, err := os.ReadDir(s.readingPath(dir))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			p, err := s.itemPath(dir, e.Name())
			if err != nil {
				continue
			}
			raw, err := readFile(p)
			if err != nil {
				continue
			}
			if len(raw) > 2048 {
				raw = raw[:2048]
			}
			if m := rawURLRe.FindStringSubmatch(raw); m != nil {
				out[m[1]] = true
			}
		}
	}
	disc, err := readFile(s.readingPath("discarded_urls.txt"))
	if err != nil && err != ErrNotFound {
		return nil, err
	}
	for _, l := range strings.Split(disc, "\n") {
		if t := strings.TrimSpace(l); t != "" {
			out[t] = true
		}
	}
	return out, nil
}
