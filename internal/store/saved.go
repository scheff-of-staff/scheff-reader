package store

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"
)

// ErrInvalidSave wraps every reason a SaveLink request is refused.
var ErrInvalidSave = errors.New("invalid save request")

// SaveRequest saves one link straight to the library (07_Reading/saved/),
// for the orchestrator's capture (a captured link) and morning brief
// (every link in a brief). Before P5a those workflows wrote the files
// themselves; the reader now writes exactly what they wrote.
type SaveRequest struct {
	URL    string `json:"url"`
	Title  string `json:"title"`
	Source string `json:"source"` // capture | brief

	// source capture
	CaptureSource string `json:"capture_source,omitempty"` // capture-webhook | capture-email
	SourceEmailID string `json:"source_email_id,omitempty"`
	OriginalText  string `json:"original_text,omitempty"`

	// source brief
	SourceBrief string `json:"source_brief,omitempty"` // the brief's file name
	Reason      string `json:"reason,omitempty"`       // the brief line holding the link
}

var (
	saveURLRe     = regexp.MustCompile(`^https?://\S+$`)
	emailIDRe     = regexp.MustCompile(`^[A-Za-z0-9_-]{0,80}$`)
	briefNameRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)
	savedURLLine  = regexp.MustCompile(`(?m)^url:\s*"([^"]+)"`)
	captureSource = map[string]bool{"capture-webhook": true, "capture-email": true}
)

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidSave, fmt.Sprintf(format, a...))
}

// fold puts a value on one line, as quote() does inside quotes.
func fold(s string) string { return strings.TrimSpace(collapseNewlineRe.ReplaceAllString(s, " ")) }

func (r *SaveRequest) validate() error {
	switch {
	case len(r.URL) > 2048 || !saveURLRe.MatchString(r.URL):
		return invalid("url must be http(s), without spaces, at most 2048 characters")
	case fold(r.Title) == "":
		return invalid("title is required")
	case utf8.RuneCountInString(r.Title) > 300:
		return invalid("title is too long")
	}
	switch r.Source {
	case "capture":
		switch {
		case !captureSource[r.CaptureSource]:
			return invalid("capture_source must be capture-webhook or capture-email")
		case !emailIDRe.MatchString(r.SourceEmailID):
			return invalid("source_email_id must be [A-Za-z0-9_-], at most 80")
		case len(r.OriginalText) > 20000:
			return invalid("original_text is too long")
		case r.SourceBrief != "" || r.Reason != "":
			return invalid("source_brief and reason are for source brief")
		}
	case "brief":
		switch {
		case !briefNameRe.MatchString(r.SourceBrief):
			return invalid("source_brief must be a file name")
		case utf8.RuneCountInString(r.Reason) > 400:
			return invalid("reason is too long")
		case r.CaptureSource != "" || r.SourceEmailID != "" || r.OriginalText != "":
			return invalid("capture fields are for source capture")
		}
	default:
		return invalid("source must be capture or brief")
	}
	return nil
}

// render is the file each workflow wrote (multi-line values folded).
func (r *SaveRequest) render(now string) (name, content string) {
	title := fold(r.Title)
	link := "[Read the source ↗](" + r.URL + ")\n"
	date := now[:10]
	if r.Source == "capture" {
		email := ""
		if r.SourceEmailID != "" {
			email = "source_email_id: " + quote(r.SourceEmailID) + "\n"
		}
		return date + "-" + slugOr(title, "captured-link") + ".md",
			"---\nsaved_at: " + now + "\nsource_digest: \"\"\nurl: " + quote(r.URL) +
				"\ninterest: \"captured\"\nscore: 0\nkind: reading-saved\nsource: capture\ncapture_source: " + r.CaptureSource + "\n" +
				email + "original_text: " + quote(r.OriginalText) + "\n---\n\n## " + title + "\n\n" + link
	}
	return date + "-brief-" + slugOr(title, "brief-link") + ".md",
		"---\nsaved_at: " + now + "\nsource_digest: \"\"\nurl: " + quote(r.URL) +
			"\ninterest: \"brief\"\nscore: 0\nkind: reading-saved\nsource: brief\ncapture_source: \"morning-brief\"\nsource_brief: " +
			quote(r.SourceBrief) + "\nreason: " + quote(r.Reason) + "\n---\n\n## " + title + "\n\n" + link + "\n**From:** " + r.SourceBrief + "\n"
}

// SaveLink adds a link to the library. A URL already in saved/ is not
// saved again: the existing file's name comes back with created false.
// An existing file is never overwritten (a clash gets -2, -3, …).
func (s *Store) SaveLink(r SaveRequest) (name string, created bool, err error) {
	if err := r.validate(); err != nil {
		return "", false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	entries, err := os.ReadDir(s.readingPath(Saved))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", false, err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		p, err := s.itemPath(Saved, e.Name())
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
		if m := savedURLLine.FindStringSubmatch(raw); m != nil && m[1] == r.URL {
			return e.Name(), false, nil
		}
	}

	name, content := r.render(iso(s.now()))
	if err := os.MkdirAll(s.readingPath(Saved), 0o755); err != nil {
		return "", false, err
	}
	stem := strings.TrimSuffix(name, ".md")
	for k := 2; k < 1000; k++ {
		p, err := s.itemPath(Saved, name)
		if err != nil {
			return "", false, err
		}
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, os.ErrExist) {
			name = fmt.Sprintf("%s-%d.md", stem, k)
			continue
		}
		if err != nil {
			return "", false, err
		}
		if _, err := f.WriteString(content); err != nil {
			f.Close()
			os.Remove(p)
			return "", false, err
		}
		return name, true, f.Close()
	}
	return "", false, errors.New("no free file name")
}
