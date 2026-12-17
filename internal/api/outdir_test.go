package api_test

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/guidocauli/scopuseye/internal/oa"
	"github.com/guidocauli/scopuseye/internal/service"
	"github.com/guidocauli/scopuseye/internal/store"
)

// Uso locale: cartella assoluta per job; il full text del job finisce lì,
// in un albero per anno, ed è servito anche da lì.
func TestJobOutputDirLocal(t *testing.T) {
	e := newEnv(t, 8, true)
	e.mock.SearchLimit = 1000
	ctx := context.Background()
	if _, err := e.svc.NewJob(ctx, service.NewJobReq{Query: "TITLE(x)", OutputDir: "relativa/x"}); err == nil {
		t.Fatal("percorso relativo accettato in uso locale")
	}
	out := filepath.Join(t.TempDir(), "progetto", "pangenoma")
	id, err := e.svc.NewJob(ctx, service.NewJobReq{Query: "TITLE(x)", OutputDir: out})
	if err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(out); err != nil || !st.IsDir() {
		t.Fatal("cartella di output non creata")
	}
	ti, _ := e.svc.StartTask(ctx, service.TaskReq{Kind: service.TaskJobRun, JobID: id})
	waitTask(t, e.svc, ti.ID)
	ti, _ = e.svc.StartTask(ctx, service.TaskReq{Kind: service.TaskFetch, JobID: id})
	if fin := waitTask(t, e.svc, ti.ID); fin.Status != service.TaskDone {
		t.Fatalf("fetch: %+v", fin)
	}
	var ok *store.FileRec
	for i := 0; i < 8 && ok == nil; i++ {
		d, _ := e.svc.Doc(ctx, "2-s2.0-"+itoa(1000+i))
		for _, f := range d.Files {
			if f.Status == "ok" {
				f := f
				ok = &f
			}
		}
	}
	if ok == nil || !strings.HasPrefix(ok.Path, out+string(filepath.Separator)) {
		t.Fatalf("file non nella cartella del job: %+v", ok)
	}
	if dir := filepath.Base(filepath.Dir(ok.Path)); len(dir) != 4 {
		t.Fatalf("albero per anno atteso, cartella %q", dir)
	}
	if ents, _ := os.ReadDir(e.filesDir); len(ents) > 0 {
		t.Fatal("file finiti anche nella cartella predefinita")
	}
	rc, _, err := e.svc.File(ctx, ok.EID, "pdf")
	if err != nil {
		t.Fatalf("file della cartella del job non servito: %v", err)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if !oa.IsPDF(b) {
		t.Fatal("contenuto non PDF")
	}
	// cambio cartella e ritorno alla predefinita
	out2 := filepath.Join(t.TempDir(), "altra")
	if d, err := e.svc.SetJobOutputDir(ctx, id, out2); err != nil || d != out2 {
		t.Fatalf("cambio: %q %v", d, err)
	}
	if d, err := e.svc.SetJobOutputDir(ctx, id, ""); err != nil || d != "" {
		t.Fatalf("ritorno alla predefinita: %q %v", d, err)
	}
	if _, err := e.svc.SetJobOutputDir(ctx, 999, out2); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("job inesistente: %v", err)
	}
}

// Modalità server: solo cartelle sotto la radice; nessun percorso assoluto
// del server nelle risposte; nessuna cartella creata fuori dalla radice.
func TestJobOutputDirServer(t *testing.T) {
	e := newEnv(t, 3, true)
	root := filepath.Join(t.TempDir(), "radice")
	os.MkdirAll(root, 0o750)
	e.svc.OutputRoot = root
	outside := filepath.Join(filepath.Dir(root), "fuori")

	r, b := e.do("POST", "/jobs", e.rw, map[string]any{"query": "TITLE(x)", "output_dir": "gruppo/progetto"})
	if r.StatusCode != 201 {
		t.Fatalf("relativa: %d %s", r.StatusCode, b)
	}
	if _, err := os.Stat(filepath.Join(root, "gruppo", "progetto")); err != nil {
		t.Fatal("cartella non creata sotto la radice")
	}
	_, b = e.do("GET", "/jobs", e.ro)
	if !strings.Contains(string(b), `"output_dir":"gruppo/progetto"`) || strings.Contains(string(b), root) {
		t.Fatalf("output_dir nella lista: %s", b)
	}
	for _, bad := range []string{"../fuori", outside, "a/../../fuori", "/etc"} {
		r, b := e.do("POST", "/jobs", e.rw, map[string]any{"query": "TITLE(x)", "output_dir": bad})
		if r.StatusCode != 400 || strings.Contains(string(b), root) {
			t.Errorf("%q: %d %s", bad, r.StatusCode, b)
		}
	}
	if _, err := os.Stat(outside); err == nil {
		t.Fatal("creata una cartella fuori dalla radice")
	}
	// link simbolico dentro la radice che porta fuori
	os.MkdirAll(outside+"2", 0o750)
	if err := os.Symlink(outside+"2", filepath.Join(root, "link")); err == nil {
		if r, b := e.do("POST", "/jobs", e.rw, map[string]any{"query": "TITLE(x)", "output_dir": "link/sub"}); r.StatusCode != 400 {
			t.Errorf("uscita via symlink: %d %s", r.StatusCode, b)
		}
	}
	// PUT tramite il client remoto; token in sola lettura rifiutato
	id, _ := e.remote().NewJob(context.Background(), service.NewJobReq{Query: "TITLE(x)"})
	if d, err := e.remote().SetJobOutputDir(context.Background(), id, "nuova"); err != nil || d != "nuova" {
		t.Fatalf("PUT: %q %v", d, err)
	}
	if r, _ := e.do("PUT", "/jobs/"+itoa(int(id))+"/output_dir", e.ro, map[string]any{"output_dir": "x"}); r.StatusCode != 403 {
		t.Fatalf("PUT con token ro: %d", r.StatusCode)
	}
	if r, _ := e.do("PUT", "/jobs/"+itoa(int(id))+"/output_dir", e.rw, map[string]any{}); r.StatusCode != 400 {
		t.Fatalf("PUT senza output_dir: %d", r.StatusCode)
	}
	jd, _ := e.remote().Job(context.Background(), id)
	if jd.Job.OutputDir != "nuova" {
		t.Fatalf("dettaglio: %q", jd.Job.OutputDir)
	}
}

func itoa(i int) string { return strconv.Itoa(i) }
