package store

import (
	"regexp"
	"strings"
)

// The workflows edit front matter with small regexes rather than a YAML
// parser, and the files' exact bytes depend on those edits (field order,
// where new keys go, quoting). These helpers reproduce them one for one;
// the parity tests hold them to it.

// splitItem is /^---\n([\s\S]*?)\n---/: the front matter text and
// everything after the closing fence (starting with its newline).
func splitItem(raw string) (fm, rest string, ok bool) {
	if !strings.HasPrefix(raw, "---\n") {
		return "", raw, false
	}
	end := strings.Index(raw[4:], "\n---")
	if end < 0 {
		return "", raw, false
	}
	return raw[4 : 4+end], raw[4+end+4:], true
}

// fmGet is the gather's fmGet: the first `key:` line's value, trimmed,
// with one pair of surrounding double quotes removed (not unescaped).
// Like the original, `\s*` may cross a newline when the value is empty.
func fmGet(fm, key string) string {
	re := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(key) + `:\s*(.*)$`)
	m := re.FindStringSubmatch(fm)
	if m == nil {
		return ""
	}
	v := trimJS(m[1])
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		v = v[1 : len(v)-1]
	}
	return v
}

// fmSet is the triage workflow's set(): replace the first `key:` line,
// or append "\nkey: value" (no check for a trailing newline).
func fmSet(fm, key, value string) string {
	re := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(key) + `:.*$`)
	if loc := re.FindStringIndex(fm); loc != nil {
		return fm[:loc[0]] + key + ": " + value + fm[loc[1]:]
	}
	return fm + "\n" + key + ": " + value
}

// fmDel is the triage workflow's del(): remove the first `key:` line and
// the newline after it.
func fmDel(fm, key string) string {
	re := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(key) + `:.*\n?`)
	if loc := re.FindStringIndex(fm); loc != nil {
		return fm[:loc[0]] + fm[loc[1]:]
	}
	return fm
}

var collapseNewlineRe = regexp.MustCompile(`\s*\n\s*`)

// quote is the gather's q(): a double-quoted scalar with backslashes and
// quotes escaped and any newline (with surrounding whitespace) folded to
// one space.
func quote(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	s = collapseNewlineRe.ReplaceAllString(s, " ")
	return `"` + s + `"`
}

// unquoteLoose strips surrounding quote characters, as the dashboard's
// readers did (`strings.Trim(v, "\"'")`), and unescapes \" and \\.
func unquoteLoose(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		v = v[1 : len(v)-1]
		v = strings.ReplaceAll(v, `\"`, `"`)
		return strings.ReplaceAll(v, `\\`, `\`)
	}
	return strings.Trim(v, `"'`)
}

// parseScalars reads top-level `key: value` lines (indented and list
// lines skipped); values are returned raw.
func parseScalars(fm string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(fm, "\n") {
		if line == "" || line[0] == ' ' || line[0] == '\t' || line[0] == '-' || line[0] == '#' {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(k) == "" {
			continue
		}
		out[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return out
}

// parseInlineList reads `[a, "b", 'c']` (the only list form written).
func parseInlineList(v string) []string {
	v = strings.TrimSpace(v)
	if !strings.HasPrefix(v, "[") || !strings.HasSuffix(v, "]") {
		return nil
	}
	var out []string
	for _, p := range splitListItems(v[1 : len(v)-1]) {
		if p = unquoteLoose(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// splitListItems splits on commas outside double quotes.
func splitListItems(s string) []string {
	var out []string
	var cur strings.Builder
	inQ, esc := false, false
	for _, r := range s {
		switch {
		case esc:
			esc = false
		case r == '\\' && inQ:
			esc = true
		case r == '"':
			inQ = !inQ
		case r == ',' && !inQ:
			out = append(out, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteRune(r)
	}
	if strings.TrimSpace(cur.String()) != "" {
		out = append(out, cur.String())
	}
	return out
}
