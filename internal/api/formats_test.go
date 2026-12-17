package api_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"

	"github.com/guidocauli/scopuseye/internal/service"
)

func listDir(t *testing.T, d string) []string {
	t.Helper()
	ents, _ := os.ReadDir(d)
	var out []string
	for _, e := range ents {
		if !e.IsDir() {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

// I risultati di un job vengono scritti nei suoi formati a fine estrazione e
// aggiornati dopo l'arricchimento.
func TestJobAutoExport(t *testing.T) {
	e := newEnv(t, 10, true)
	ctx := context.Background()
	if _, err := e.svc.NewJob(ctx, service.NewJobReq{Query: "TITLE(x)", ExportFormats: []string{"csv", "pdf"}}); err == nil {
		t.Fatal("formato non valido accettato")
	}
	out := filepath.Join(t.TempDir(), "uscita")
	id, err := e.svc.NewJob(ctx, service.NewJobReq{Query: "TITLE(x)", OutputDir: out, ExportFormats: []string{"CSV", "bib", "xlsx", "csl", "csv"}})
	if err != nil {
		t.Fatal(err)
	}
	j, _ := e.svc.Job(ctx, id)
	if strings.Join(j.Job.ExportFormats, ",") != "csv,bibtex,xlsx,csljson" {
		t.Fatalf("formati normalizzati: %v", j.Job.ExportFormats)
	}
	ti, _ := e.svc.StartTask(ctx, service.TaskReq{Kind: service.TaskJobRun, JobID: id})
	fin := waitTask(t, e.svc, ti.ID)
	want := []string{"job-1.bib", "job-1.csl.json", "job-1.csv", "job-1.xlsx"}
	if got := listDir(t, out); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("file: %v", got)
	}
	if !strings.Contains(strings.Join(fin.Log, "\n"), "esportato in") {
		t.Fatalf("esportazione non nel log: %v", fin.Log)
	}
	f, err := excelize.OpenFile(filepath.Join(out, "job-1.xlsx"))
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := f.GetRows("Documenti")
	f.Close()
	if len(rows) != 11 {
		t.Fatalf("righe xlsx: %d", len(rows))
	}
	// dopo l'arricchimento (anche senza --job) i file contengono gli abstract
	ti, _ = e.svc.StartTask(ctx, service.TaskReq{Kind: service.TaskEnrich})
	waitTask(t, e.svc, ti.ID)
	var items []map[string]any
	b, _ := os.ReadFile(filepath.Join(out, "job-1.csl.json"))
	if json.Unmarshal(b, &items) != nil || len(items) != 10 || items[0]["abstract"] == nil {
		t.Fatalf("csl dopo l'arricchimento: %.200s", b)
	}
	// nessun file temporaneo residuo
	for _, n := range listDir(t, out) {
		if strings.HasPrefix(n, ".") {
			t.Fatalf("temporaneo residuo: %s", n)
		}
	}
}

// Senza cartella di output le esportazioni vanno in <data_dir>/exports/job-N.
func TestJobExportDefaultDirAndAPI(t *testing.T) {
	e := newEnv(t, 5, true)
	ctx := context.Background()
	id, _ := e.svc.NewJob(ctx, service.NewJobReq{Query: "TITLE(x)"})
	ti, _ := e.svc.StartTask(ctx, service.TaskReq{Kind: service.TaskJobRun, JobID: id})
	waitTask(t, e.svc, ti.ID)
	be := e.remote()
	if _, err := be.ExportJob(ctx, id, nil); err == nil {
		t.Fatal("export senza formati accettato")
	}
	files, err := be.ExportJob(ctx, id, []string{"ris", "tsv"})
	if err != nil || len(files) != 2 {
		t.Fatalf("export: %v %v", files, err)
	}
	dir := filepath.Join(filepath.Dir(e.filesDir), "exports", "job-1")
	if got := listDir(t, dir); strings.Join(got, ",") != "job-1.ris,job-1.tsv" {
		t.Fatalf("cartella predefinita: %v", got)
	}
	for _, f := range files {
		if strings.Contains(f, string(filepath.Separator)+"tmp") || filepath.IsAbs(f) {
			t.Fatalf("percorso assoluto del server nella risposta: %q", f)
		}
	}
	got, err := be.SetJobExportFormats(ctx, id, []string{"json", "xlsx"})
	if err != nil || strings.Join(got, ",") != "json,xlsx" {
		t.Fatalf("PUT formati: %v %v", got, err)
	}
	if got, err = be.SetJobExportFormats(ctx, id, nil); err != nil || len(got) != 0 {
		t.Fatalf("azzeramento: %v %v", got, err)
	}
	if r, _ := e.do("PUT", "/jobs/1/export_formats", e.rw, map[string]any{"export_formats": []string{"doc"}}); r.StatusCode != 400 {
		t.Fatalf("formato non valido: %d", r.StatusCode)
	}
	if r, _ := e.do("POST", "/jobs/1/export", e.ro, map[string]any{"formats": []string{"csv"}}); r.StatusCode != 403 {
		t.Fatalf("export con token ro: %d", r.StatusCode)
	}
	if r, _ := e.do("POST", "/jobs/99/export", e.rw, map[string]any{"formats": []string{"csv"}}); r.StatusCode != 404 {
		t.Fatalf("job inesistente: %d", r.StatusCode)
	}
	// export via HTTP nei nuovi formati
	for _, f := range []string{"json", "tsv", "xlsx", "csljson", "BIB"} {
		r, b := e.do("GET", "/export?format="+f+"&job=1", e.ro)
		if r.StatusCode != 200 || len(b) == 0 {
			t.Errorf("GET export %s: %d", f, r.StatusCode)
		}
	}
}
