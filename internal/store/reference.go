package store

import (
	"errors"
	"regexp"
	"strings"
	"unicode"
)

// 06_Reference/ is the operator's (contracts §1): the reader writes
// interests.md only when the operator adds or removes a topic in its
// UI, never on its own judgment.

var (
	bulletRe       = regexp.MustCompile(`^\s*[-*]\s+(.+)$`)
	bulletTrimRe   = regexp.MustCompile(`^\s*[-*]\s+(.+?)\s*$`)
	urlTopicRe     = regexp.MustCompile(`(?i)^https?://`)
	urlInTopicRe   = regexp.MustCompile(`(?i)https?://|www\.`)
	whitespaceRe   = regexp.MustCompile(`\s+`)
	interestsFMRe  = regexp.MustCompile(`\A---\n(?s:.*?)\n---\n?`)
	addedHeadingRe = regexp.MustCompile(`(?m)^## Added via chat\s*\n`)
	nextHeadingRe  = regexp.MustCompile(`(?m)^## `)
)

const addedHeading = "## Added via chat"

// interestsBody is the gather's view: everything after the first
// "---" … "---" pair (/^---[\s\S]*?---\n?/).
func interestsBody(raw string) string {
	if strings.HasPrefix(raw, "---") {
		if end := strings.Index(raw[3:], "---"); end >= 0 {
			rest := raw[3+end+3:]
			return strings.TrimPrefix(rest, "\n")
		}
	}
	return raw
}

// Interests are the topics the gather searches: every bullet in
// interests.md below the front matter, URLs excluded, in file order.
func (s *Store) Interests() ([]string, error) {
	raw, err := readFile(s.referencePath("interests.md"))
	if err == ErrNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, line := range strings.Split(interestsBody(raw), "\n") {
		if m := bulletRe.FindStringSubmatch(line); m != nil {
			if t := trimJS(m[1]); !urlTopicRe.MatchString(t) {
				out = append(out, t)
			}
		}
	}
	return out, nil
}

// InterestLines is every bullet in interests.md, URLs included, for the
// interests manager (so a stray URL bullet can still be removed).
func (s *Store) InterestLines() ([]string, error) {
	raw, err := readFile(s.referencePath("interests.md"))
	if err == ErrNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if loc := interestsFMRe.FindStringIndex(raw); loc != nil {
		raw = raw[loc[1]:]
	}
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		if m := bulletTrimRe.FindStringSubmatch(line); m != nil {
			out = append(out, m[1])
		}
	}
	return out, nil
}

// ErrInvalidTopic is returned for an empty, too-long or URL topic.
var ErrInvalidTopic = errors.New("invalid topic")

func normaliseTopic(raw string) (string, error) {
	raw = trimJS(raw)
	if raw == "" {
		return "", errors.Join(ErrInvalidTopic, errors.New("topic is required"))
	}
	if len([]rune(raw)) > 200 {
		return "", errors.Join(ErrInvalidTopic, errors.New("topic is too long (max 200 characters)"))
	}
	return trimJS(whitespaceRe.ReplaceAllString(raw, " ")), nil
}

// AddInterest adds a topic under "## Added via chat" (created at the end
// if missing). A topic already present (case-insensitive) is left
// alone. URLs are refused: interests are topics, links go through
// capture. Ported from reading_interests_update.json.
func (s *Store) AddInterest(rawTopic string) (changed bool, note string, err error) {
	if urlInTopicRe.MatchString(trimJS(rawTopic)) {
		return false, "", errors.Join(ErrInvalidTopic, errors.New("URLs go through capture, not interests; this list is for topics like \"cybersecurity\""))
	}
	topic, err := normaliseTopic(rawTopic)
	if err != nil {
		return false, "", err
	}
	return s.editInterests(func(body string) (string, bool, string) {
		for _, line := range strings.Split(body, "\n") {
			if m := bulletTrimRe.FindStringSubmatch(line); m != nil && strings.ToLower(m[1]) == strings.ToLower(topic) {
				return body, false, "Already tracked."
			}
		}
		locs := addedHeadingRe.FindAllStringIndex(body, -1)
		switch len(locs) {
		case 0:
			return trimRightJS(body) + "\n\n" + addedHeading + "\n- " + topic + "\n", true, "Added."
		case 1:
			before, heading, after := body[:locs[0][0]], body[locs[0][0]:locs[0][1]], body[locs[0][1]:]
			end := len(after)
			if loc := nextHeadingRe.FindStringIndex(after); loc != nil {
				end = loc[0]
			}
			inSection, afterSection := trimRightJS(after[:end]), after[end:]
			tail := ""
			switch {
			case strings.HasPrefix(afterSection, "\n"):
				tail = afterSection
			case afterSection != "":
				tail = "\n" + afterSection
			}
			return before + heading + inSection + "\n- " + topic + "\n" + tail, true, "Added."
		default:
			return trimRightJS(body) + "\n- " + topic + "\n", true, "Added."
		}
	})
}

// RemoveInterest removes the first bullet matching the topic
// case-insensitively.
func (s *Store) RemoveInterest(rawTopic string) (changed bool, note string, err error) {
	topic, err := normaliseTopic(rawTopic)
	if err != nil {
		return false, "", err
	}
	return s.editInterests(func(body string) (string, bool, string) {
		lines := strings.Split(body, "\n")
		for i, line := range lines {
			if m := bulletTrimRe.FindStringSubmatch(line); m != nil && strings.ToLower(m[1]) == strings.ToLower(topic) {
				return strings.Join(append(lines[:i:i], lines[i+1:]...), "\n"), true, "Removed."
			}
		}
		return body, false, "Not found — no matching bullet in interests.md."
	})
}

// editInterests applies edit to the body below the front matter and
// writes the file only when something changed.
func (s *Store) editInterests(edit func(body string) (string, bool, string)) (bool, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.referencePath("interests.md")
	raw, err := readFile(p)
	if err != nil {
		return false, "", err
	}
	fm := ""
	if loc := interestsFMRe.FindStringIndex(raw); loc != nil {
		fm, raw = raw[:loc[1]], raw[loc[1]:]
	}
	body, changed, note := edit(raw)
	if !changed {
		return false, note, nil
	}
	return true, note, atomicWrite(p, []byte(fm+body))
}

// trimRightJS is .replace(/\s*$/, ”).
func trimRightJS(s string) string { return strings.TrimRightFunc(s, unicode.IsSpace) }

// Feeds lists the RSS feed URLs in reading_sources.md: one per line,
// "#" lines ignored. Unlike the workflow, text after " #" on a feed line
// is a comment, not part of the URL.
func (s *Store) Feeds() ([]string, error) {
	raw, err := readFile(s.referencePath("reading_sources.md"))
	if err == ErrNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if i := strings.IndexFunc(line, unicode.IsSpace); i >= 0 {
			if rest := strings.TrimSpace(line[i:]); strings.HasPrefix(rest, "#") {
				line = line[:i]
			}
		}
		if urlTopicRe.MatchString(line) {
			out = append(out, line)
		}
	}
	return out, nil
}
