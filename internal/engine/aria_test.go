package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"haul/internal/core"
)

func TestPieces(t *testing.T) {
	s := Status{Count: 5, Bitfield: "a8"}
	if s.Pieces() != "40404" {
		t.Fatal(s.Pieces())
	}
}
func TestUnsafeResume(t *testing.T) {
	j := core.Job{ID: "a", Path: filepath.Join(t.TempDir(), "x")}
	if e := os.Mkdir(j.Stage(), 0700); e != nil {
		t.Fatal(e)
	}
	for _, f := range []string{j.Payload(), j.Payload() + ".aria2"} {
		if e := os.WriteFile(f, []byte("incomplete"), 0600); e != nil {
			t.Fatal(e)
		}
		if _, e := Probe(context.Background(), j); e == nil {
			t.Fatal("accepted unverified partial")
		}
	}
}

func TestSharedVerifierBudget(t *testing.T) {
	b := &Budget{Rate: 400}
	start := time.Now()
	done := make(chan error, 2)
	for range 2 {
		go func() { done <- b.wait(context.Background(), 20) }()
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if time.Since(start) < 95*time.Millisecond {
		t.Fatal("concurrent checks exceeded shared budget")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if b.wait(ctx, 400) != context.Canceled {
		t.Fatal("wait ignored cancellation")
	}
}
func TestTruncatedCheckpointWithValidator(t *testing.T) {
	j := core.Job{Source: core.Source{ETag: `"trusted"`}, ID: "x", Path: filepath.Join(t.TempDir(), "file"), Done: 3}
	if err := os.Mkdir(j.Stage(), 0700); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{j.Payload(), j.Payload() + ".aria2"} {
		if err := os.WriteFile(file, []byte("bad"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Probe(context.Background(), j); err != errCheckpoint {
		t.Fatalf("invalid metadata: %v", err)
	}
}

func TestInspectRedaction(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, "/hidden?token=secret", 302)
			return
		}
		w.Header().Set("ETag", `"private"`)
		http.ServeContent(w, r, "test", time.Time{}, strings.NewReader("hello"))
	}))
	defer srv.Close()
	text, err := Inspect(context.Background(), srv.URL+"/start?token=secret", core.Network{})
	if err != nil || strings.Contains(text, "secret") || strings.Contains(text, "private") || !strings.Contains(text, "1 redirects") || !strings.Contains(text, "ranges verified") {
		t.Fatal(text, err)
	}
}

func TestScopedCredentials(t *testing.T) {
	t.Setenv("HAUL_TEST_AUTH", "Bearer private")
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Referer") != "" || r.Header.Get("X-Private") != "" {
			t.Error("credential forwarded")
		}
		http.ServeContent(w, r, "x", time.Time{}, strings.NewReader("contents"))
	}))
	defer target.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer private" {
			t.Error("missing header")
		}
		http.Redirect(w, r, target.URL, 302)
	}))
	defer origin.Close()
	n := core.Network{Origin: origin.URL, Headers: map[string]string{"Authorization": "HAUL_TEST_AUTH", "X-Private": "HAUL_TEST_AUTH"}}
	if _, err := Inspect(context.Background(), origin.URL+"/?token=secret", n); err != nil {
		t.Fatal(err)
	}
	relay, err := newRelay(n)
	if err != nil {
		t.Fatal(err)
	}
	defer relay.server.Close()
	defer relay.client.CloseIdleConnections()
	raw := relay.add("id", origin.URL)
	if _, err := Inspect(context.Background(), raw, core.Network{}); err != nil {
		t.Fatal(err)
	}
	relay.forget("id")
	if _, err := Inspect(context.Background(), raw, core.Network{}); err == nil {
		t.Fatal("expired route")
	}
	t.Setenv("HAUL_BAD_PROXY", "bad://secret")
	if _, err := networkClient(core.Network{ProxyEnv: "HAUL_BAD_PROXY"}); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("unsafe proxy error")
	}
}

func TestLiveVerificationRate(t *testing.T) {
	b := &Budget{Rate: 2}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- b.wait(ctx, 1024) }()
	time.Sleep(30 * time.Millisecond)
	b.Set(0)
	if err := <-done; err != nil {
		t.Fatal("waiting under old rate", err)
	}
}
