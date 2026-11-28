package store

import (
	"bufio"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// NewItem is one gathered item to add to the queue.
type NewItem struct {
	URL         string
	Title       string
	Source      string // web | rss | newsletter | capture | brief | research
	Interest    string
	Score       float64
	Validity    float64
	Summary     string
	Bullets     []string
	PublishedAt string
	People      []string // at most 5 are written
	Via         string   // "direct" when empty
	AddedAt     string   // the run's timestamp when empty
}

// AddToQueue writes each item as queue/<date>-<slug>.md (with -2, -3, …
// on a name clash) and returns the file names. The file is exactly what
// reading_gather's writeItem() wrote. Callers dedupe against Seen()
// first; AddToQueue does not.
func (s *Store) AddToQueue(items []NewItem) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	used := map[string]bool{}
	if entries, err := os.ReadDir(s.readingPath(Queue)); err == nil {
		for _, e := range entries {
			used[e.Name()] = true
		}
	}
	now := iso(s.now())
	date := now[:10]
	var names []string
	for _, it := range items {
		slug := Slug(it.Title)
		name := date + "-" + slug + ".md"
		for k := 2; used[name]; k++ {
			name = date + "-" + slug + "-" + strconv.Itoa(k) + ".md"
		}
		used[name] = true
		p, err := s.itemPath(Queue, name)
		if err != nil {
			return names, err
		}
		if err := atomicWrite(p, []byte(renderQueueItem(it, now))); err != nil {
			return names, err
		}
		names = append(names, name)
	}
	return names, nil
}

func renderQueueItem(it NewItem, now string) string {
	people := it.People
	if len(people) > 5 {
		people = people[:5]
	}
	quoted := make([]string, len(people))
	for i, p := range people {
		quoted[i] = quote(p)
	}
	addedAt := it.AddedAt
	if addedAt == "" {
		addedAt = now
	}
	via := it.Via
	if via == "" {
		via = "direct"
	}
	fm := strings.Join([]string{"---",
		"kind: reading-item",
		"url: " + quote(it.URL),
		"title: " + quote(it.Title),
		"source: " + it.Source,
		"interest: " + quote(it.Interest),
		"score: " + jsNumber(it.Score),
		"validity: " + jsNumber(it.Validity),
		"added_at: " + addedAt,
		"published_at: " + quote(it.PublishedAt),
		"people: [" + strings.Join(quoted, ", ") + "]",
		"via: " + via,
		"---"}, "\n")
	var body strings.Builder
	body.WriteString("\n## " + it.Title + "\n\n")
	if it.Summary != "" {
		body.WriteString(trimJS(it.Summary) + "\n\n")
	}
	if len(it.Bullets) > 0 {
		lines := make([]string, len(it.Bullets))
		for i, b := range it.Bullets {
			lines[i] = "- " + b
		}
		body.WriteString(strings.Join(lines, "\n") + "\n\n")
	}
	body.WriteString("[Read the source ↗](" + it.URL + ")\n")
	return fm + "\n" + body.String()
}

// jsNumber formats a number the way JavaScript's String(n) does for the
// values the gather writes (integers and short decimals).
func jsNumber(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// AgeOut moves queue items older than maxAge (by added_at, or the file
// time when that is missing or unparseable) to the archive with
// archived_at and archive_reason: expired prepended to their front
// matter, as the gather did. Returns how many moved.
func (s *Store) AgeOut(maxAge time.Duration) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	entries, err := os.ReadDir(s.readingPath(Queue))
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	now := s.now()
	stamp := iso(now)
	n := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		src, err := s.itemPath(Queue, e.Name())
		if err != nil {
			continue
		}
		raw, err := readFile(src)
		if err != nil {
			continue
		}
		fm, _, _ := splitItem(raw)
		added, ok := parseJSDate(fmGet(fm, "added_at"))
		if !ok {
			info, err := e.Info()
			if err != nil {
				continue
			}
			added = info.ModTime()
		}
		if now.Sub(added) <= maxAge {
			continue
		}
		out := raw
		if strings.HasPrefix(raw, "---\n") {
			out = "---\narchived_at: " + stamp + "\narchive_reason: expired\n" + raw[4:]
		}
		dst, err := s.itemPath(Archive, e.Name()) // same name; overwrites, as before
		if err != nil {
			continue
		}
		if err := atomicWrite(dst, []byte(out)); err != nil {
			return n, err
		}
		if err := os.Remove(src); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// parseJSDate covers the Date.parse inputs the vault holds: ISO 8601
// timestamps (with or without milliseconds) and plain dates.
func parseJSDate(v string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02"} {
		if t, err := time.Parse(layout, v); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// Seen is every URL already in queue/, saved/ or archive/, plus the
// discard list: a gathered URL in this set is never added again.
// URLs are normalised (trimmed, #fragment dropped).
func (s *Store) Seen() (map[string]bool, error) {
	seen := map[string]bool{}
	for _, dir := range []string{Queue, Saved, Archive} {
		entries, err := os.ReadDir(s.readingPath(dir))
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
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
			if len(raw) > 3000 {
				raw = raw[:3000]
			}
			fm, _, _ := splitItem(raw)
			if u := fmGet(fm, "url"); u != "" {
				seen[NormURL(u)] = true
			}
		}
	}
	f, err := os.Open(s.readingPath("discarded_urls.txt"))
	if err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			if t := strings.TrimSpace(sc.Text()); t != "" && !strings.HasPrefix(t, "#") {
				seen[NormURL(t)] = true
			}
		}
		if err := sc.Err(); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	return seen, nil
}

var fragmentRe = regexp.MustCompile(`#.*$`)

// NormURL is the gather's normUrl: trimmed, with any #fragment removed.
func NormURL(u string) string {
	return fragmentRe.ReplaceAllString(strings.TrimSpace(u), "")
}
