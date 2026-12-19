// Command scheff-reader serves the reading list over a folder of
// Markdown (07_Reading/ in a Scheff of Staff vault). Configuration is
// environment-only; see README and config.example.env.
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/scheff-of-staff/scheff-reader/internal/feeds"
	"github.com/scheff-of-staff/scheff-reader/internal/forager"
	"github.com/scheff-of-staff/scheff-reader/internal/gather"
	"github.com/scheff-of-staff/scheff-reader/internal/llm"
	"github.com/scheff-of-staff/scheff-reader/internal/newsletter"
	"github.com/scheff-of-staff/scheff-reader/internal/store"
	"github.com/scheff-of-staff/scheff-reader/internal/web"
)

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	addr := env("READER_LISTEN", "127.0.0.1:8446")
	root := env("READER_ROOT", "")
	if root == "" {
		log.Fatal("READER_ROOT is required: the folder that holds 07_Reading/ (and 06_Reference/)")
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		log.Fatalf("READER_ROOT %q is not a readable directory", root)
	}
	st := store.New(root)
	if v := os.Getenv("READER_READING_DIR"); v != "" {
		st.ReadingDir = v
	}
	if v := os.Getenv("READER_REFERENCE_DIR"); v != "" {
		st.ReferenceDir = v
	}

	token := os.Getenv("READER_TOKEN")
	noAuth := os.Getenv("READER_ALLOW_NO_AUTH") == "1"
	if token == "" && noAuth {
		log.Print("warn: READER_ALLOW_NO_AUTH=1, so anyone who can reach this port can triage your list. Bind to localhost only.")
	}

	g := &gather.Gatherer{Store: st, Feeds: feeds.New(os.Getenv("READER_ALLOW_PRIVATE_FETCH") == "1")}
	if u := os.Getenv("READER_FORAGER_URL"); u != "" {
		tok := os.Getenv("READER_FORAGER_TOKEN")
		if tok == "" {
			log.Fatal("READER_FORAGER_URL is set but READER_FORAGER_TOKEN is empty")
		}
		g.Forager = forager.New(u, tok)
	} else {
		log.Print("warn: READER_FORAGER_URL not set; the gather skips web search and RSS summaries")
	}
	nl := &newsletter.Processor{Store: st}
	if u := os.Getenv("READER_LLM_URL"); u != "" {
		m := llm.New(u, os.Getenv("READER_LLM_KEY"), env("READER_LLM_MODEL", "research-utility"))
		g.Model = m
		nl.Model = m
	} else {
		log.Print("warn: READER_LLM_URL not set; the gather skips RSS classification")
	}
	timeout, err := time.ParseDuration(env("READER_GATHER_TIMEOUT", "20m"))
	if err != nil || timeout <= 0 {
		log.Fatal("READER_GATHER_TIMEOUT must be a positive duration, e.g. 20m")
	}
	apiToken := os.Getenv("READER_API_TOKEN")
	if apiToken != "" {
		log.Print("gather API on at /api/v1/ (READER_API_TOKEN set)")
	}
	intakeToken := os.Getenv("READER_INTAKE_TOKEN")
	if intakeToken != "" {
		log.Print("newsletter intake on at /api/v1/newsletter (READER_INTAKE_TOKEN set)")
	}
	picksToken := os.Getenv("READER_PICKS_TOKEN")
	if picksToken != "" {
		log.Print("picks on at /api/v1/picks (READER_PICKS_TOKEN set)")
	}

	tailnet := web.TailnetConfig{
		Login:   os.Getenv("READER_TAILNET_LOGIN"),
		Proxy:   os.Getenv("READER_TAILNET_PROXY"),
		Network: os.Getenv("READER_TAILNET_NETWORK"),
	}
	if tailnet.Login != "" {
		// The login itself stays out of the log.
		log.Printf("tailnet login on: Serve's connections from %s on %s (READER_TAILNET_LOGIN set)", tailnet.Proxy, tailnet.Network)
	}

	hostMenu, err := web.ParseHostMenu(os.Getenv("READER_HOST_MENU"))
	if err != nil {
		log.Fatalf("READER_HOST_MENU: %v", err)
	}
	if hostMenu != nil {
		log.Printf("host menu on: %d entries (READER_HOST_MENU set)", len(hostMenu))
	}

	h, err := web.New(web.Config{
		Store:          st,
		Token:          token,
		AllowNoAuth:    noAuth,
		InsecureCookie: os.Getenv("READER_INSECURE_COOKIE") == "1",
		HomeURL:        os.Getenv("READER_HOME_URL"),
		HostMenu:       hostMenu,
		HostName:       os.Getenv("READER_HOST_NAME"),
		Gather:         gather.NewRunner(g, timeout),
		APIToken:       apiToken,
		Newsletter:     nl,
		IntakeToken:    intakeToken,
		PicksToken:     picksToken,
		Tailnet:        tailnet,
	})
	if err != nil {
		log.Fatal(err)
	}

	srv := &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      150 * time.Second, // a newsletter waits on the model (up to 120s)
		IdleTimeout:       120 * time.Second,
	}
	go func() {
		log.Printf("scheff-reader listening on %s", addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}
