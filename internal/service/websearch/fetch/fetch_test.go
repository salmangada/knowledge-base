package fetch

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestIsBlockedIP(t *testing.T) {
	cases := []struct {
		ip      string
		blocked bool
	}{
		{"127.0.0.1", true}, {"10.1.2.3", true}, {"172.16.0.1", true},
		{"192.168.1.1", true}, {"169.254.169.254", true}, {"0.0.0.0", true},
		{"224.0.0.1", true}, {"::1", true}, {"fc00::1", true}, {"fe80::1", true},
		{"8.8.8.8", false}, {"1.1.1.1", false}, {"2606:4700:4700::1111", false},
		// Explicit deny-list ranges.
		{"100.64.0.1", true}, {"100.127.255.254", true}, {"100.128.0.1", false},
		{"0.1.2.3", true}, {"192.0.0.8", true}, {"192.0.1.1", false},
		{"198.18.0.1", true}, {"198.19.255.1", true}, {"198.20.0.1", false},
		{"240.0.0.1", true}, {"255.255.255.255", true},
		{"64:ff9b::a00:1", true}, {"64:ff9b::808:808", true},
		{"::ffff:127.0.0.1", true}, {"::ffff:100.64.0.1", true}, {"::ffff:8.8.8.8", false},
		{"ff02::1", true}, {"::", true},
	}
	for _, c := range cases {
		if got := IsBlockedIP(net.ParseIP(c.ip)); got != c.blocked {
			t.Errorf("IsBlockedIP(%s)=%v want %v", c.ip, got, c.blocked)
		}
	}
}

func allowOnly(addr string) func(string) bool {
	return func(hp string) bool { return hp == addr }
}

func TestFetch_BlocksLoopbackByDefault(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.Write([]byte("hi"))
	}))
	defer srv.Close()
	_, err := New(Options{}).Fetch(context.Background(), srv.URL)
	if !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("want ErrBlockedAddress, got %v", err)
	}
}

func TestFetch_RedirectToBlockedAddress(t *testing.T) {
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.Write([]byte("secret"))
	}))
	defer b.Close()
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, b.URL, http.StatusFound)
	}))
	defer a.Close()
	f := New(Options{})
	f.allowAddr = allowOnly(a.Listener.Addr().String())
	_, err := f.Fetch(context.Background(), a.URL)
	if !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("want ErrBlockedAddress, got %v", err)
	}
}

func TestFetch_ExtractsMainText(t *testing.T) {
	body := strings.Repeat("Body paragraph with enough words to look like real content. ", 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte("<html><head><title>Title</title></head><body><nav>MENU</nav><article><h1>Title</h1><p>" + body + "</p></article><footer>FOOT</footer></body></html>"))
	}))
	defer srv.Close()
	f := New(Options{})
	f.allowAddr = allowOnly(srv.Listener.Addr().String())
	p, err := f.Fetch(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p.Text, "Body paragraph") || strings.Contains(p.Text, "MENU") || strings.Contains(p.Text, "FOOT") {
		t.Fatalf("bad text: %q", p.Text)
	}
	if p.Title != "Title" {
		t.Fatalf("title=%q", p.Title)
	}
}

func TestFetch_BodyCapAndContentType(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/pdf" {
			w.Header().Set("Content-Type", "application/pdf")
			w.Write([]byte("%PDF"))
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		w.Write([]byte(strings.Repeat("a", 3<<20)))
	}))
	defer srv.Close()
	f := New(Options{MaxBytes: 1 << 20})
	f.allowAddr = allowOnly(srv.Listener.Addr().String())
	if _, err := f.Fetch(context.Background(), srv.URL+"/pdf"); !errors.Is(err, ErrUnsupportedContent) {
		t.Fatalf("want ErrUnsupportedContent, got %v", err)
	}
	p, err := f.Fetch(context.Background(), srv.URL+"/big")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Text) > 1<<20 || len(p.Text) == 0 {
		t.Fatalf("len=%d", len(p.Text))
	}
}

func TestFetch_Timeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		w.Header().Set("Content-Type", "text/plain")
		w.Write([]byte("late"))
	}))
	defer srv.Close()
	f := New(Options{Timeout: 100 * time.Millisecond})
	f.allowAddr = allowOnly(srv.Listener.Addr().String())
	start := time.Now()
	_, err := f.Fetch(context.Background(), srv.URL)
	if err == nil || time.Since(start) > time.Second {
		t.Fatalf("err=%v elapsed=%v", err, time.Since(start))
	}
}

func TestFetch_RejectsNonHTTPScheme(t *testing.T) {
	f := New(Options{})
	for _, u := range []string{"file:///etc/passwd", "ftp://x"} {
		if _, err := f.Fetch(context.Background(), u); err == nil {
			t.Errorf("%s: expected error", u)
		}
	}
}
