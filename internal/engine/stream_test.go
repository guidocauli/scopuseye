package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/guidocauli/scopuseye/internal/scopus"
)

// bigPDF genera un PDF finto di n byte senza tenerlo in memoria.
type bigPDF struct{ n, off int64 }

func (b *bigPDF) Read(p []byte) (int, error) {
	if b.off >= b.n {
		return 0, io.EOF
	}
	k := min(int64(len(p)), b.n-b.off)
	for i := int64(0); i < k; i++ {
		pos := b.off + i
		if pos < 9 {
			p[i] = "%PDF-1.4\n"[pos]
		} else {
			p[i] = byte(pos % 251)
		}
	}
	b.off += k
	return int(k), nil
}

func expectedSum(n int64) string {
	h := sha256.New()
	buf := make([]byte, 1<<16)
	r := &bigPDF{n: n}
	for {
		k, err := r.Read(buf)
		h.Write(buf[:k])
		if err != nil {
			break
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// articleServer serve un PDF grande per ogni DOI Elsevier; con cut>0 la prima
// risposta si interrompe dopo cut byte (rete che cade a metà).
func articleServer(t *testing.T, size int64, cut int64) (*httptest.Server, *int32) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		w.Header().Set("Content-Type", "application/pdf")
		if cut > 0 && n == 1 {
			w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
			buf := make([]byte, cut)
			(&bigPDF{n: size}).Read(buf)
			w.Write(buf)
			if hj, ok := w.(http.Hijacker); ok {
				c, _, _ := hj.Hijack()
				c.(*net.TCPConn).SetLinger(0)
				c.Close()
			}
			return
		}
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		buf := make([]byte, 64<<10)
		src := &bigPDF{n: size}
		for {
			k, err := src.Read(buf)
			w.Write(buf[:k])
			if err != nil {
				break
			}
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func TestFetchStreamsLargeFiles(t *testing.T) {
	m := newMock(t, 1) // un solo documento, Elsevier (10.1016)
	e, st := setupFetch(t, m)
	id := loadDocs(t, e, st)
	const size = 96 << 20
	srv, _ := articleServer(t, size, 0)
	e.Client = scopus.New(srv.URL, "KEY", "", 1000)
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	res, err := e.Fetch(context.Background(), FetchOpts{JobID: id, Elsevier: true, Limit: 1, Workers: 1})
	runtime.ReadMemStats(&after)
	if err != nil || res.OK != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 24<<20 {
		t.Fatalf("allocati %d MiB per un file di %d MiB: il download non è in streaming", alloc>>20, size>>20)
	}
	r := status(t, st, 0, "pdf")
	if r.Size != size || r.SHA256 != expectedSum(size) {
		t.Fatalf("file salvato: %+v", r)
	}
	if fi, err := os.Stat(r.Path); err != nil || fi.Size() != size {
		t.Fatalf("file su disco: %v", err)
	}
}

// Una connessione che cade a metà viene ritentata e il file finale è integro
// (nessun residuo del tentativo interrotto).
func TestFetchResumesAfterBrokenTransfer(t *testing.T) {
	m := newMock(t, 1)
	e, st := setupFetch(t, m)
	id := loadDocs(t, e, st)
	const size = 3 << 20
	srv, calls := articleServer(t, size, 1<<20)
	c := scopus.New(srv.URL, "KEY", "", 1000)
	c.BackoffBase = time.Millisecond
	e.Client = c
	res, err := e.Fetch(context.Background(), FetchOpts{JobID: id, Elsevier: true, Limit: 1, Workers: 1})
	if err != nil || res.OK != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if atomic.LoadInt32(calls) != 2 {
		t.Fatalf("tentativi: %d", *calls)
	}
	r := status(t, st, 0, "pdf")
	if r.Size != size || r.SHA256 != expectedSum(size) {
		t.Fatalf("file dopo la ripresa: %+v", r)
	}
	ents, _ := os.ReadDir(filepath.Dir(r.Path))
	for _, en := range ents {
		if bytes.HasPrefix([]byte(en.Name()), []byte(".part-")) {
			t.Fatalf("file temporaneo residuo: %s", en.Name())
		}
	}
}

// Un errore di disco riguarda tutto il download: ci si ferma subito invece
// di segnare ogni documento come errore.
func TestFetchDiskErrorIsFatal(t *testing.T) {
	m := newMock(t, 6)
	e, st := setupFetch(t, m)
	id := loadDocs(t, e, st)
	notDir := filepath.Join(t.TempDir(), "file")
	os.WriteFile(notDir, []byte("x"), 0o600)
	res, err := e.Fetch(context.Background(), FetchOpts{JobID: id, Elsevier: true, OA: true, Dir: notDir})
	var de *diskError
	if !errors.As(err, &de) {
		t.Fatalf("atteso errore di disco, ottenuto %v (%+v)", err, res)
	}
	if res.Errors != 0 {
		t.Fatalf("errori di disco contati come errori dei documenti: %+v", res)
	}
	if fl, _ := st.FilesOf("2-s2.0-1000"); len(fl) != 0 {
		t.Fatalf("stato registrato nonostante l'errore di disco: %+v", fl)
	}
}
