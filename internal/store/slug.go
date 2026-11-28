package store

import "strings"

// Slug reproduces the gather's slugify():
//
//	String(s || '').toLowerCase().normalize('NFKD')
//	  .replace(/[̀-ͯ]/g, '').replace(/[^a-z0-9]+/g, '-')
//	  .replace(/^-+|-+$/g, '').slice(0, 60) || 'item'
//
// NFKD comes from foldTable (generated from node's NFKD, see
// testdata/parity/gentable.js), which covers the Latin, Vietnamese,
// compatibility and full-width ranges; other scripts fall through to
// "-" exactly as they do after NFKD. Note the 60-byte cut happens after
// trimming dashes, so a slug can end in "-", as the original's can.
func Slug(title string) string { return slugOr(title, "item") }

// slugOr is Slug with the workflow's own fallback ('captured-link',
// 'brief-link', …) for a title that slugs to nothing.
func slugOr(title, fallback string) string {
	out := strings.Trim(slugChars(Fold(strings.ToLower(title))), "-")
	if len(out) > 60 {
		out = out[:60]
	}
	if out == "" {
		return fallback
	}
	return out
}

// Fold is NFKD with combining marks removed (U+0300–U+036F), from the
// generated table (see Slug).
func Fold(s string) string {
	var folded strings.Builder
	for _, r := range s {
		if r >= 0x0300 && r <= 0x036f {
			continue // combining marks
		}
		if v, ok := foldTable[r]; ok {
			folded.WriteString(v)
			continue
		}
		folded.WriteRune(r)
	}
	var b strings.Builder
	for _, r := range folded.String() {
		if r >= 0x0300 && r <= 0x036f {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// slugChars replaces every run of characters outside [a-z0-9] with "-".
func slugChars(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	return b.String()
}
