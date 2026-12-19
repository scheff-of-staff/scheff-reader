// Package web is scheff-reader's HTTP surface: the reading queue, the
// saved library and the interests manager, plus the small form API the
// pages call (item actions, unsave, interests add/remove).
//
// Every request is authenticated (token cookie, bearer, or the
// operator's tailnet login behind Tailscale Serve) unless the
// operator explicitly opts out, and every state-changing request must
// come from the reader's own pages (net/http CrossOriginProtection).
// All file access goes through internal/store, which owns path scoping.
package web

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/scheff-of-staff/scheff-reader/internal/gather"
	"github.com/scheff-of-staff/scheff-reader/internal/newsletter"
	"github.com/scheff-of-staff/scheff-reader/internal/store"
)

//go:embed templates/*.html
var templateFiles embed.FS

//go:embed static
var staticFiles embed.FS

// Config wires the server.
type Config struct {
	Store *store.Store

	// Token is the shared secret for sign-in (16+ characters). Empty is
	// only allowed with AllowNoAuth, for a reader bound to localhost.
	Token       string
	AllowNoAuth bool
	// InsecureCookie drops the Secure flag on the session cookie, for
	// plain-http local development only.
	InsecureCookie bool

	// HomeURL, when set, adds a link back to the host application (the
	// Scheff of Staff dashboard) in the header.
	HomeURL string
	// HostMenu, when set, is the host application's menu: the header
	// shows it in place of the reader's own, with the reader's entry as
	// the current one, and the reader's pages move to a second row.
	// HostName is the name shown over it (empty keeps the reader's).
	HostMenu []MenuItem
	HostName string

	// Gather runs the gather on request. Nil hides "Gather now" and
	// leaves the gather API off.
	Gather *gather.Runner
	// APIToken turns on /api/v1/ for the orchestrator: start a gather,
	// read its status, save a link to the library (capture, the brief). It must differ from Token and be at
	// least 16 characters; it is the only credential /api/v1/ accepts.
	APIToken string

	// Newsletter processes newsletter emails pushed by scheff-intake at
	// POST /api/v1/newsletter. The endpoint is on only when IntakeToken
	// is set (16+ characters, different from Token and APIToken); that
	// token opens this one endpoint and nothing else.
	Newsletter  *newsletter.Processor
	IntakeToken string

	// PicksToken turns on GET /api/v1/picks (what to read next, with
	// tracked links) for the host's dashboard. 16+ characters, different
	// from the other three; it reads that one list and opens nothing
	// else.
	PicksToken string

	// Tailnet lets the operator in by their tailnet login behind
	// Tailscale Serve (tailnet.go). Zero = off.
	Tailnet TailnetConfig

	// Now is the clock ("New today" is the last 24 hours). Nil = time.Now.
	Now func() time.Time
}

type server struct {
	cfg  Config
	tpl  *template.Template
	auth *auth
	// linkKey signs tracked links (golink.go); nil without a token.
	linkKey []byte

	newsletterMu sync.Mutex // one newsletter at a time (the seen file)
}

func (s *server) now() time.Time {
	if s.cfg.Now != nil {
		return s.cfg.Now()
	}
	return time.Now()
}

// New builds the HTTP handler.
func New(cfg Config) (http.Handler, error) {
	if cfg.Store == nil {
		return nil, errors.New("web: Store is required")
	}
	if cfg.Token == "" && !cfg.AllowNoAuth {
		return nil, errors.New("web: a sign-in token is required (or explicitly allow no auth)")
	}
	if cfg.Token != "" && len(cfg.Token) < 16 {
		return nil, errors.New("web: the sign-in token must be at least 16 characters")
	}
	if cfg.APIToken != "" && (len(cfg.APIToken) < 16 || cfg.APIToken == cfg.Token) {
		return nil, errors.New("web: the API token must be at least 16 characters and differ from the sign-in token")
	}
	if cfg.IntakeToken != "" && (len(cfg.IntakeToken) < 16 || cfg.IntakeToken == cfg.Token || cfg.IntakeToken == cfg.APIToken) {
		return nil, errors.New("web: the intake token must be at least 16 characters and differ from the sign-in and API tokens")
	}
	if cfg.PicksToken != "" && (len(cfg.PicksToken) < 16 || cfg.PicksToken == cfg.Token || cfg.PicksToken == cfg.APIToken || cfg.PicksToken == cfg.IntakeToken) {
		return nil, errors.New("web: the picks token must be at least 16 characters and differ from the sign-in, API and intake tokens")
	}
	tailnet, err := newTailnetID(cfg.Tailnet)
	if err != nil {
		return nil, err
	}
	if err := checkHostName(cfg.HostName); err != nil {
		return nil, fmt.Errorf("web: %w", err)
	}
	if len(cfg.HostMenu) > 0 {
		if err := checkHostMenu(cfg.HostMenu); err != nil {
			return nil, fmt.Errorf("web: %w", err)
		}
	}
	s := &server{cfg: cfg, auth: newAuth(cfg.Token, !cfg.InsecureCookie), linkKey: newLinkKey(cfg.Token)}
	s.auth.apiToken = cfg.APIToken
	s.auth.tailnet = tailnet
	s.auth.picksToken = cfg.PicksToken
	if cfg.Newsletter != nil {
		s.auth.intakeToken = cfg.IntakeToken
	}
	tpl, err := template.New("").Funcs(template.FuncMap{
		"homeURL":    func() string { return cfg.HomeURL },
		"hostMenu":   func() []MenuItem { return cfg.HostMenu },
		"siteName":   s.siteName,
		"selfLabel":  s.selfLabel,
		"pageHeader": func(page string, auth bool) headerView { return headerView{Page: page, Auth: auth} },
	}).ParseFS(templateFiles, "templates/*.html")
	if err != nil {
		return nil, fmt.Errorf("web: parse templates: %w", err)
	}
	s.tpl = tpl

	mux := http.NewServeMux()
	staticSub, _ := fs.Sub(staticFiles, "static")
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.FS(staticSub))))
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/static/favicon.png", http.StatusMovedPermanently)
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /login", s.handleLoginPage)
	mux.HandleFunc("POST /login", s.handleLogin)
	mux.HandleFunc("POST /logout", s.handleLogout)

	mux.HandleFunc("GET /{$}", s.handleQueue)
	mux.HandleFunc("GET /saved", s.handleSaved)
	mux.HandleFunc("GET "+goPrefix+"{id}", s.handleGo)
	mux.HandleFunc("POST /api/item", s.handleItem)
	mux.HandleFunc("GET /api/item-row", s.handleItemRow)
	mux.HandleFunc("POST /api/unsave", s.handleUnsave)
	mux.HandleFunc("POST /api/interests-add", s.handleInterestsAdd)
	mux.HandleFunc("POST /api/interests-remove", s.handleInterestsRemove)
	mux.HandleFunc("POST /api/gather", s.handleGatherNow)
	mux.HandleFunc("GET /api/gather-state", s.handleGatherState)
	if cfg.APIToken != "" {
		mux.HandleFunc("POST /api/v1/gather", s.handleAPIGather)
		mux.HandleFunc("GET /api/v1/gather/status", s.handleAPIGatherStatus)
		mux.HandleFunc("POST /api/v1/saved", s.handleAPISaved)
	}
	if s.auth.intakeToken != "" {
		mux.HandleFunc("POST "+newsletterPath, s.handleAPINewsletter)
	}
	if s.auth.picksToken != "" {
		mux.HandleFunc("GET "+picksPath, s.handleAPIPicks)
	}

	var h http.Handler = mux
	h = s.auth.middleware(h)
	h = http.NewCrossOriginProtection().Handler(h)
	h = securityHeaders(h)
	return h, nil
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

func (s *server) render(w http.ResponseWriter, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := s.tpl.ExecuteTemplate(w, name, data); err != nil {
		log.Printf("render %s: %v", name, err)
	}
}

// fragmentOK and fragmentErr write the small result fragments the
// pages' htmx forms swap in. Status stays 200 so htmx swaps the error;
// the class carries the state.
func fragmentOK(w http.ResponseWriter, html string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = fmt.Fprintf(w, `<div class="form-result ok">%s</div>`, html)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fragmentErr(w http.ResponseWriter, msg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = fmt.Fprintf(w, `<div class="form-result err">%s</div>`, template.HTMLEscapeString(msg))
}
