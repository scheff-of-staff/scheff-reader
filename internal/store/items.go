package store

import (
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Item is one reading item as the UI shows it. Items come from several
// writers (the gather, newsletters, capture, the morning brief, the old
// per-day digests), so parsing is tolerant: front matter first, the
// body's heading, bullets and read link as fallbacks.
type Item struct {
	Folder  string // queue | saved | archive
	Name    string // file name
	RelPath string // vault-relative path
	ID      string // ItemID(URL): stable across folders and renames

	Kind        string
	URL         string
	Title       string
	Source      string // web | rss | newsletter | capture | brief | research | …
	Interest    string
	Score       float64
	Validity    float64
	PublishedAt string
	People      []string
	Via         string

	AddedAt       time.Time // queue/archive; file time when missing
	SavedAt       time.Time // saved; file time when missing
	ArchivedAt    time.Time
	ArchiveReason string // done | discarded | expired

	// Opens of the source link (RecordOpen); zero until the first.
	OpenedAt     time.Time
	LastOpenedAt time.Time
	Opens        int

	SourceDigest      string // legacy per-day digest the item came from
	Reason            string // why it was saved (brief, capture)
	SenderLabel       string // newsletter sender display name
	Newsletter        string
	NewsletterSubject string

	Summary string
	Bullets []string
}

// List returns the items in a folder that have a URL: queue newest
// first, saved by saved time, archive by archived time.
func (s *Store) List(folder string) ([]Item, error) {
	if !validFolder(folder) {
		return nil, ErrNotFound
	}
	entries, err := os.ReadDir(s.readingPath(folder))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []Item
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		it, err := s.Get(folder, e.Name())
		if err != nil || it.URL == "" {
			continue
		}
		out = append(out, it)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		switch folder {
		case Saved:
			return a.SavedAt.After(b.SavedAt)
		case Archive:
			if !a.ArchivedAt.Equal(b.ArchivedAt) {
				return a.ArchivedAt.After(b.ArchivedAt)
			}
		}
		if !a.AddedAt.Equal(b.AddedAt) {
			return a.AddedAt.After(b.AddedAt)
		}
		return a.Score > b.Score
	})
	return out, nil
}

// Get reads one item.
func (s *Store) Get(folder, name string) (Item, error) {
	p, err := s.itemPath(folder, name)
	if err != nil {
		return Item{}, err
	}
	raw, err := readFile(p)
	if err != nil {
		return Item{}, err
	}
	it := parseItem(raw)
	it.Folder, it.Name, it.RelPath = folder, name, s.RelPath(folder, name)
	if it.AddedAt.IsZero() || (folder == Saved && it.SavedAt.IsZero()) {
		if info, err := os.Stat(p); err == nil {
			if it.AddedAt.IsZero() {
				it.AddedAt = info.ModTime()
			}
			if folder == Saved && it.SavedAt.IsZero() {
				it.SavedAt = info.ModTime()
			}
		}
	}
	return it, nil
}

var (
	readLinkRe = regexp.MustCompile(`\[Read the source[^\]]*\]\(([^)]+)\)`)
	relevance  = regexp.MustCompile(`^\*Interest:\*\s*(.*?)\s*·\s*\*Relevance:\*\s*(\d+)`)
)

func parseItem(raw string) Item {
	var it Item
	fmText, body, ok := splitItem(raw)
	if ok {
		fm := parseScalars(fmText)
		get := func(k string) string { return unquoteLoose(fm[k]) }
		it.Kind = get("kind")
		it.URL = get("url")
		it.Title = get("title")
		it.Source = get("source")
		it.Interest = get("interest")
		it.Score, _ = strconv.ParseFloat(get("score"), 64)
		it.Validity, _ = strconv.ParseFloat(get("validity"), 64)
		it.PublishedAt = get("published_at")
		it.People = parseInlineList(fm["people"])
		it.Via = get("via")
		it.AddedAt, _ = parseJSDate(get("added_at"))
		it.SavedAt, _ = parseJSDate(get("saved_at"))
		it.ArchivedAt, _ = parseJSDate(get("archived_at"))
		it.ArchiveReason = get("archive_reason")
		it.OpenedAt, _ = parseJSDate(get("opened_at"))
		it.LastOpenedAt, _ = parseJSDate(get("last_opened_at"))
		it.Opens, _ = strconv.Atoi(get("opens"))
		it.SourceDigest = get("source_digest")
		it.Reason = get("reason")
		it.SenderLabel = senderDisplayName(get("source_email_from"))
		it.Newsletter = get("newsletter")
		it.NewsletterSubject = get("newsletter_subject")
		body = strings.TrimPrefix(body, "\n")
	} else {
		body = raw
	}

	heading := ""
	var summary []string
	for _, line := range strings.Split(body, "\n") {
		t := strings.TrimSpace(line)
		switch {
		case t == "" || strings.HasPrefix(t, "# "):
		case strings.HasPrefix(t, "## "):
			if heading == "" {
				heading = strings.TrimSpace(t[3:])
			}
		case strings.HasPrefix(t, "[Read the source"):
			if m := readLinkRe.FindStringSubmatch(t); m != nil && it.URL == "" {
				it.URL = m[1]
			}
		case relevance.MatchString(t):
			m := relevance.FindStringSubmatch(t)
			if it.Interest == "" {
				it.Interest = m[1]
			}
			if it.Score == 0 {
				it.Score, _ = strconv.ParseFloat(m[2], 64)
			}
		case strings.HasPrefix(t, "- "):
			it.Bullets = append(it.Bullets, strings.TrimSpace(t[2:]))
		default:
			summary = append(summary, t)
		}
	}
	it.Summary = strings.Join(summary, " ")
	if it.Title == "" {
		it.Title = heading
	}
	if it.Title == "" {
		it.Title = it.URL
	}
	it.ID = ItemID(it.URL)
	return it
}

// senderDisplayName pulls the display name out of a From header
// ("TLDR <dan@tldr.tech>" → "TLDR"), falling back to the address.
func senderDisplayName(from string) string {
	from = strings.TrimSpace(from)
	if from == "" {
		return ""
	}
	if i := strings.Index(from, "<"); i >= 0 {
		if name := strings.Trim(strings.TrimSpace(from[:i]), `"'`); name != "" {
			return name
		}
		if j := strings.Index(from[i:], ">"); j > 0 {
			return strings.TrimSpace(from[i+1 : i+j])
		}
	}
	return from
}
