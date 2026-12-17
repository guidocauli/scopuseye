package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/guidocauli/scopuseye/internal/service"
)

func sp[T any](v T) *T { return &v }

func TestEditDuplicateResetViaAPI(t *testing.T) {
	e := newEnv(t, 20, true)
	root := filepath.Join(t.TempDir(), "radice")
	os.MkdirAll(filepath.Join(root, "gruppo", "a"), 0o750)
	e.svc.OutputRoot = root
	ctx, rc := context.Background(), e.remote()

	id, err := rc.NewJob(ctx, service.NewJobReq{Name: "orig", Query: "TITLE(x)", OutputDir: "gruppo/a", ExportFormats: []string{"csv"}})
	if err != nil {
		t.Fatal(err)
	}
	ti, err := rc.StartTask(ctx, service.TaskReq{Kind: service.TaskJobRun, JobID: id})
	if err != nil {
		t.Fatal(err)
	}
	if st := waitTask(t, rc, ti.ID); st.Status != service.TaskDone {
		t.Fatalf("run: %+v", st)
	}

	// solo il nome: nessuna ripartenza, cartella mostrata relativa
	res, err := rc.EditJob(ctx, id, service.EditJobReq{Name: sp("rinominato")})
	if err != nil || res.Restarted || res.Job.Name != "rinominato" || res.Job.OutputDir != "gruppo/a" || res.Job.Status != "done" {
		t.Fatalf("rinomina: %+v %v", res, err)
	}
	// cartella fuori dalla radice: rifiutata, nulla cambia
	if _, err := rc.EditJob(ctx, id, service.EditJobReq{OutputDir: sp("../fuori"), Name: sp("no")}); err == nil {
		t.Fatal("cartella fuori dalla radice accettata")
	}
	// nuova query: ripartenza, job vuoto
	res, err = rc.EditJob(ctx, id, service.EditJobReq{Query: sp("TITLE(y)")})
	if err != nil || !res.Restarted || res.Job.Status != "pending" || res.Job.Fetched != 0 || res.Job.Name != "rinominato" {
		t.Fatalf("nuova query: %+v %v", res, err)
	}
	if strings.Contains(mustJSON(t, res), root) {
		t.Fatal("percorso del server nella risposta")
	}

	// duplicazione
	nid, err := rc.DuplicateJob(ctx, id, service.DuplicateJobReq{})
	if err != nil {
		t.Fatal(err)
	}
	jd, _ := rc.Job(ctx, nid)
	if jd.Job.Name != "rinominato (copia)" || jd.Job.Query != "TITLE(y)" || jd.Job.OutputDir != "gruppo/a" || len(jd.Job.ExportFormats) != 1 {
		t.Fatalf("copia: %+v", jd.Job)
	}

	// reset ed esecuzione di nuovo
	ti, _ = rc.StartTask(ctx, service.TaskReq{Kind: service.TaskJobRun, JobID: id})
	waitTask(t, rc, ti.ID)
	before, _ := rc.Job(ctx, id)
	if err := rc.ResetJob(ctx, id); err != nil {
		t.Fatal(err)
	}
	mid, _ := rc.Job(ctx, id)
	if mid.Job.Status != "pending" || mid.Job.Fetched != 0 || mid.Stats.Docs != before.Stats.Docs {
		t.Fatalf("dopo il reset: %+v (prima %d documenti)", mid, before.Stats.Docs)
	}
	ti, _ = rc.StartTask(ctx, service.TaskReq{Kind: service.TaskJobRun, JobID: id})
	if st := waitTask(t, rc, ti.ID); st.Status != service.TaskDone {
		t.Fatalf("ri-esecuzione: %+v", st)
	}
	after, _ := rc.Job(ctx, id)
	if after.Stats.Docs != before.Stats.Docs || after.Job.Status != "done" {
		t.Fatalf("ri-esecuzione: %d documenti, attesi %d", after.Stats.Docs, before.Stats.Docs)
	}

	// token in sola lettura; job inesistente
	for _, c := range []struct{ m, p string }{{"PATCH", "/jobs/" + itoa(int(id))}, {"POST", "/jobs/" + itoa(int(id)) + "/duplicate"}, {"POST", "/jobs/" + itoa(int(id)) + "/reset"}} {
		if r, _ := e.do(c.m, c.p, e.ro, map[string]any{}); r.StatusCode != 403 {
			t.Errorf("%s %s con token ro: %d", c.m, c.p, r.StatusCode)
		}
	}
	if _, err := rc.EditJob(ctx, 999, service.EditJobReq{Name: sp("x")}); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("inesistente: %v", err)
	}
	if r, b := e.do("PATCH", "/jobs/"+itoa(int(id)), e.rw, `{"nome":"x"}`); r.StatusCode != 400 {
		t.Fatalf("campo sconosciuto: %d %s", r.StatusCode, b)
	}
}

func TestListDirsViaAPI(t *testing.T) {
	e := newEnv(t, 1, false)
	root := filepath.Join(t.TempDir(), "radice")
	os.MkdirAll(filepath.Join(root, "gruppo", "a"), 0o750)
	e.svc.OutputRoot = root
	ctx, rc := context.Background(), e.remote()
	l, err := rc.ListDirs(ctx, "")
	if err != nil || !l.Top || !l.Relative || strings.Join(l.Dirs, ",") != "gruppo" {
		t.Fatalf("radice: %+v %v", l, err)
	}
	l, err = rc.ListDirs(ctx, "gruppo")
	if err != nil || l.Path != "gruppo" || strings.Join(l.Dirs, ",") != "a" {
		t.Fatalf("gruppo: %+v %v", l, err)
	}
	if _, err := rc.ListDirs(ctx, "manca"); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("mancante: %v", err)
	}
	_, b := e.do("GET", "/dirs?path=../..", e.ro)
	if strings.Contains(string(b), root) || !strings.Contains(string(b), `"top":true`) {
		t.Fatalf("risalita: %s", b)
	}
}

func mustJSON(t *testing.T, v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
