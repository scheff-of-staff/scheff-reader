package web

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A reader that runs as one part of a larger application can wear that
// application's menu, so moving between the two looks like one site.
// The header then shows the host's name and entries with the reader's
// own entry as the current one, and the reader's pages (Queue, Saved)
// and Sign out move to a second row. Without a menu the header is the
// reader's own.

// MenuItem is one entry of the host's menu.
type MenuItem struct {
	Label string
	// Href is an absolute http(s) address, or "/" for the reader itself.
	Href string
	// Self marks the reader's own entry.
	Self bool
}

const (
	maxMenuItems   = 12
	maxMenuLabel   = 32
	maxMenuAddress = 2048
	maxHostName    = 60
)

// ParseHostMenu reads a menu written as entries separated by "|", each
// "Label=address". Exactly one entry has no address ("Reading="): that
// one is the reader itself. An empty spec is no menu.
func ParseHostMenu(spec string) ([]MenuItem, error) {
	var items []MenuItem
	for _, part := range strings.Split(spec, "|") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		label, addr, ok := strings.Cut(part, "=")
		if !ok {
			return nil, errors.New("host menu: every entry needs the form Label=address")
		}
		it := MenuItem{Label: strings.TrimSpace(label), Href: strings.TrimSpace(addr)}
		if it.Href == "" {
			it.Href, it.Self = "/", true
		}
		items = append(items, it)
	}
	if len(items) == 0 {
		return nil, nil
	}
	if err := checkHostMenu(items); err != nil {
		return nil, err
	}
	return items, nil
}

// checkHostMenu holds a menu to what the header can safely show: a
// short list, plain labels, http(s) addresses, one entry for the
// reader. The addresses come from the operator's settings, not from a
// request, but they end up as links on every page.
func checkHostMenu(items []MenuItem) error {
	if len(items) > maxMenuItems {
		return fmt.Errorf("host menu: at most %d entries", maxMenuItems)
	}
	self := 0
	for _, it := range items {
		if err := checkPlainText("host menu: a label", it.Label, maxMenuLabel); err != nil {
			return err
		}
		if it.Label == "" {
			return errors.New("host menu: an entry has no label")
		}
		if it.Self {
			self++
			if it.Href != "/" {
				return errors.New("host menu: the reader's own entry takes no address")
			}
			continue
		}
		if err := checkMenuAddress(it.Href); err != nil {
			return fmt.Errorf("host menu: %q: %w", it.Label, err)
		}
	}
	if self != 1 {
		return errors.New(`host menu: exactly one entry must be the reader itself, written without an address ("Reading=")`)
	}
	return nil
}

func checkMenuAddress(addr string) error {
	if len(addr) > maxMenuAddress {
		return errors.New("the address is too long")
	}
	if strings.IndexFunc(addr, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return errors.New("the address has white space in it")
	}
	u, err := url.Parse(addr)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("the address must be a full http or https address")
	}
	if u.User != nil {
		return errors.New("the address must not carry a user name or password")
	}
	return nil
}

func checkHostName(name string) error {
	return checkPlainText("host name", name, maxHostName)
}

func checkPlainText(what, s string, max int) error {
	if !utf8.ValidString(s) || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return fmt.Errorf("%s has a character that can't be shown", what)
	}
	if utf8.RuneCountInString(s) > max {
		return fmt.Errorf("%s is longer than %d characters", what, max)
	}
	return nil
}

// headerView is what the host header needs from a page.
type headerView struct {
	Page string // "queue" or "saved"
	Auth bool
}

const ownName = "Scheff Reader"

// siteName is the name over the menu: the host's when it gave one.
func (s *server) siteName() string {
	if s.cfg.HostName != "" {
		return s.cfg.HostName
	}
	return ownName
}

// selfLabel is what the host calls the reader in its menu.
func (s *server) selfLabel() string {
	for _, it := range s.cfg.HostMenu {
		if it.Self {
			return it.Label
		}
	}
	return ownName
}
