package gather

import (
	"regexp"
	"strings"
	"time"

	"github.com/scheff-of-staff/scheff-reader/internal/store"
)

// Feed parsing is the workflow's regex scan, kept as-is so the same
// feeds yield the same items: RSS <item> blocks, then Atom <entry>
// blocks, each read for title, link (element text, else href), date
// and description. Feed content is untrusted; it is only stripped to
// text and shown to the reader or the classifier.

// jsSpace is JavaScript's \s (Go's \s is ASCII-only, and feeds are full
// of &nbsp; that becomes U+00A0).
const jsSpace = `\t\n\v\f\r \x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}`

var (
	itemRe    = regexp.MustCompile(`(?s)<item.*?</item>`)
	entryRe   = regexp.MustCompile(`(?s)<entry.*?</entry>`)
	titleRe   = regexp.MustCompile(`(?s)<title[^>]*>(.*?)</title>`)
	linkRe    = regexp.MustCompile(`(?s)<link[^>]*>(.*?)</link>`)
	hrefRe    = regexp.MustCompile(`<link[^>]*href="([^"]+)"`)
	dateRe    = regexp.MustCompile(`(?s)<(?:pubDate|published|updated)[^>]*>(.*?)</(?:pubDate|published|updated)>`)
	descRe    = regexp.MustCompile(`(?s)<(?:description|summary|content)[^>]*>(.*?)</(?:description|summary|content)>`)
	cdataRe   = regexp.MustCompile(`(?s)^<!\[CDATA\[(.*?)\]\]>$`)
	tagRe     = regexp.MustCompile(`<[^>]*>`)
	jsSpaceRe = regexp.MustCompile(`[` + jsSpace + `]+`)
)

func feedEntries(xml string) []string {
	return append(itemRe.FindAllString(xml, -1), entryRe.FindAllString(xml, -1)...)
}

func firstGroup(re *regexp.Regexp, s string) (string, bool) {
	m := re.FindStringSubmatch(s)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// parseEntry turns one <item>/<entry> into an RSS candidate, or false
// when it has no title, no http(s) link, was seen before, or is older
// than the window (an unparseable date keeps the item, as before).
func parseEntry(raw, feed string, seen map[string]bool, since time.Time) (rssItem, bool) {
	t, ok := firstGroup(titleRe, raw)
	link, _ := firstGroup(linkRe, raw)
	if link == "" {
		link, _ = firstGroup(hrefRe, raw)
	}
	url := store.NormURL(cdata(link))
	if !ok || t == "" || !httpURL.MatchString(url) || seen[url] {
		return rssItem{}, false
	}
	date, hasDate := firstGroup(dateRe, raw)
	if hasDate {
		if pd, ok := parseFeedDate(trimJS(date)); ok && pd.Before(since) {
			return rssItem{}, false
		}
	}
	desc, _ := firstGroup(descRe, raw)
	it := rssItem{
		title:   sliceUTF16(stripHTML(cdata(t)), 240),
		url:     url,
		summary: sliceUTF16(stripHTML(cdata(desc)), 500),
		feed:    feed,
	}
	if hasDate {
		it.publishedAt = trimJS(date)
	}
	return it, true
}

func cdata(s string) string {
	if m := cdataRe.FindStringSubmatch(s); m != nil {
		return m[1]
	}
	return s
}

// stripHTML is the workflow's stripHtml: tags to spaces, five entities
// (&amp; first, as before), whitespace collapsed, trimmed.
func stripHTML(s string) string {
	s = tagRe.ReplaceAllString(s, " ")
	s = strings.ReplaceAll(s, "&amp;", "&")
	s = strings.ReplaceAll(s, "&quot;", `"`)
	s = strings.ReplaceAll(s, "&#39;", "'")
	s = strings.ReplaceAll(s, "&lt;", "<")
	s = strings.ReplaceAll(s, "&gt;", ">")
	s = strings.ReplaceAll(s, "&nbsp;", " ")
	s = jsSpaceRe.ReplaceAllString(s, " ")
	return trimJS(s)
}

// trimJS is String.prototype.trim.
func trimJS(s string) string { return strings.TrimFunc(s, isJSSpace) }

func isJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0x00a0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

// parseFeedDate covers the date forms feeds use that Date.parse reads.
func parseFeedDate(v string) (time.Time, bool) {
	for _, layout := range []string{
		time.RFC1123, time.RFC1123Z, "Mon, 2 Jan 2006 15:04:05 MST", "Mon, 2 Jan 2006 15:04:05 -0700",
		time.RFC822, time.RFC822Z, "2 Jan 2006 15:04:05 MST", "2 Jan 2006 15:04:05 -0700",
		time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05", "2006-01-02",
	} {
		if t, err := time.Parse(layout, v); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}
