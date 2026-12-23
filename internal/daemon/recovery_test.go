package daemon

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"haul/internal/core"
)

func TestMissingControlAfterCompletion(t *testing.T) {
	data := bytes.Repeat([]byte("actual payload"), 700000)
	for _, mode := range []string{"complete", "hole", "changed", "short", "replaced", "wrong digest"} {
		t.Run(mode, func(t *testing.T) {
			m := testManager(t)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("ETag", `"v1"`)
				if mode == "changed" {
					w.Header().Set("ETag", `"v2"`)
				}
				http.ServeContent(w, r, "file", time.Time{}, bytes.NewReader(data))
			}))
			defer srv.Close()
			id := must(t, m, core.Request{Op: "add", URLs: []string{srv.URL + "/file"}})[0]
			j := m.q.Jobs[0]
			j.Done, j.Total, j.SourceSize, j.ETag = 1024, int64(len(data)), int64(len(data)), `"v1"`
			if err := os.Mkdir(j.Stage(), 0700); err != nil {
				t.Fatal(err)
			}
			local := bytes.Clone(data)
			switch mode {
			case "hole":
				clear(local[len(local)-40000:])
			case "short":
				local = local[:len(local)-1]
			case "wrong digest":
				j.Checksum = "0000000000000000000000000000000000000000000000000000000000000000"
			}
			if err := os.WriteFile(j.Payload(), local, 0600); err != nil {
				t.Fatal(err)
			}
			j.AllowVerification = true
			if err := m.launch(j); err != nil {
				t.Fatal(err)
			}
			p := <-m.probes
			if mode == "replaced" {
				if err := os.WriteFile(j.Payload(), []byte("replacement"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := m.ready(p); err != nil {
				t.Fatal(err)
			}
			if mode == "complete" {
				b, err := os.ReadFile(j.Path)
				if err != nil || !bytes.Equal(b, data) || j.State != core.Completed || j.Check.Bytes != j.Total {
					t.Fatal(id, j.State, j.Problem, err)
				}
			} else {
				if _, err := os.Stat(j.Path); !os.IsNotExist(err) || j.State != core.Failed {
					t.Fatal(mode, j.State, err)
				}
				if _, err := os.Stat(j.Payload()); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestRecoveryTrafficOptIn(t *testing.T) {
	m := testManager(t)
	const payload = "saved contents"
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("ETag", `"original"`)
		http.ServeContent(w, r, "file", time.Time{}, bytes.NewReader([]byte(payload)))
	}))
	defer srv.Close()
	ids := must(t, m, core.Request{Op: "add", URLs: []string{srv.URL + "/file"}})
	j := m.q.Jobs[0]
	j.Done, j.Total, j.SourceSize, j.ETag = 4, int64(len(payload)), int64(len(payload)), `"original"`
	if err := os.Mkdir(j.Stage(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(j.Payload(), []byte(payload), 0600); err != nil {
		t.Fatal(err)
	}
	run := func() {
		if err := m.launch(m.q.Jobs[0]); err != nil {
			t.Fatal(err)
		}
		if err := m.ready(<-m.probes); err != nil {
			t.Fatal(err)
		}
	}
	run()
	if requests.Load() != 0 || j.State != core.Failed || j.VerifyBytes != j.Total {
		t.Fatal(requests.Load(), j.State, j.VerifyBytes)
	}
	must(t, m, core.Request{Op: "retry", IDs: ids, AllowVerification: true})
	run()
	j = m.q.Jobs[0]
	if j.State != core.Completed || j.AllowVerification || j.Check.Received != j.Total {
		t.Fatal(j.State, j.Problem)
	}
}

func TestLocalRecoveryWithChecksum(t *testing.T) {
	m := testManager(t)
	data := []byte("fully staged")
	must(t, m, core.Request{Op: "add", URLs: []string{"https://example.invalid/file"}, Checksum: fmt.Sprintf("%x", sha256.Sum256(data))})
	j := m.q.Jobs[0]
	j.Done, j.Total = 1, int64(len(data))
	if err := os.Mkdir(j.Stage(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(j.Payload(), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.launch(j); err != nil {
		t.Fatal(err)
	}
	if err := m.ready(<-m.probes); err != nil {
		t.Fatal(err)
	}
	if j.State != core.Completed || j.Check.Received != 0 || j.Check.Bytes != j.Total {
		t.Fatal(j.State, j.Check)
	}
}
