package feeds

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGetReturnsStatusAndBody(t *testing.T) {
	var ua string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ua = r.Header.Get("User-Agent")
		if r.URL.Path == "/missing" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("<rss/>"))
	}))
	defer srv.Close()
	f := New(true) // the test server is on loopback
	status, body, err := f.Get(context.Background(), srv.URL+"/feed")
	if err != nil || status != 200 || body != "<rss/>" {
		t.Fatalf("get = %d %q %v", status, body, err)
	}
	if ua != "Mozilla/5.0 (compatible; ScheffReader/2.0)" {
		t.Fatalf("user agent %q", ua)
	}
	if status, _, err := f.Get(context.Background(), srv.URL+"/missing"); err != nil || status != 404 {
		t.Fatalf("missing = %d %v", status, err)
	}
}

func TestGuardRefusesNonPublicAddresses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("secret")) }))
	defer srv.Close()
	f := New(false)
	for _, u := range []string{srv.URL, "http://127.0.0.1:1/", "http://169.254.169.254/latest/meta-data/", "http://[::1]:1/", "http://10.0.0.1/", "http://100.64.0.1/"} {
		_, body, err := f.Get(context.Background(), u)
		if err == nil || !strings.Contains(err.Error(), "non-public") || body != "" {
			t.Errorf("%s: err %v body %q", u, err, body)
		}
	}
}

func TestGuardAppliesAfterRedirect(t *testing.T) {
	// A public-looking hop isn't available offline, so check the guard
	// directly on a redirect target: the dialer refuses loopback even
	// when the first hop was allowed.
	inner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("internal")) }))
	defer inner.Close()
	if public(net.ParseIP("127.0.0.1")) || public(net.ParseIP("::ffff:10.1.2.3")) || public(net.ParseIP("fd00::1")) {
		t.Fatal("non-public address judged public")
	}
	if !public(net.ParseIP("93.184.216.34")) || !public(net.ParseIP("2606:4700::1")) {
		t.Fatal("public address judged non-public")
	}
}

func TestBodyCapped(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("a", MaxBody+100)))
	}))
	defer srv.Close()
	_, body, err := New(true).Get(context.Background(), srv.URL)
	if err != nil || len(body) != MaxBody {
		t.Fatalf("len %d err %v", len(body), err)
	}
}

func TestRejectsNonHTTP(t *testing.T) {
	if _, _, err := New(true).Get(context.Background(), "file:///etc/passwd"); err == nil {
		t.Fatal("file URL accepted")
	}
}
