package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/guidocauli/scopuseye/internal/service"
)

func (r *rig) click(x, y int) {
	r.t.Helper()
	r.send(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
}

// clickHeader preme sull'intestazione con la chiave indicata.
func (r *rig) clickHeader(list, key string) {
	r.t.Helper()
	r.view()
	for _, z := range r.m.hdrs {
		if z.list != list {
			continue
		}
		for i, k := range z.keys {
			if k == key {
				r.click(z.xs[i][0], z.y)
				return
			}
		}
	}
	r.t.Fatalf("intestazione %s/%s non trovata", list, key)
}

func TestSortJobsKeepsSelection(t *testing.T) {
	r := newRig(t, 5)
	ctx := context.Background()
	for _, n := range []string{"bravo", "alfa", "charlie"} {
		r.svc.NewJob(ctx, service.NewJobReq{Name: n, Query: "TITLE(" + n + ")"})
	}
	r.exec(r.m.loadJobs(), 0)
	r.key("down") // job 2 "alfa"
	if r.m.selJob().Name != "alfa" {
		t.Fatal("selezione iniziale")
	}
	r.clickHeader("jobs", "name")
	if r.m.jsort != (sortState{key: "name"}) || r.m.jobs[0].Name != "alfa" || r.m.jobs[2].Name != "charlie" {
		t.Fatalf("ordine per nome: %+v %v", r.m.jsort, r.m.jobs)
	}
	if r.m.selJob().Name != "alfa" {
		t.Fatal("la selezione deve seguire il job")
	}
	r.clickHeader("jobs", "name") // stesso clic: verso opposto
	if !r.m.jsort.desc || r.m.jobs[0].Name != "charlie" {
		t.Fatalf("verso opposto: %+v", r.m.jsort)
	}
	r.wantView("NOME / QUERY▼")
	// l'aggiornamento periodico mantiene ordine e selezione
	r.exec(r.m.loadJobs(), 0)
	if r.m.jobs[0].Name != "charlie" || r.m.selJob().Name != "alfa" {
		t.Fatal("ordine perso dopo l'aggiornamento")
	}
	r.key("s") // colonna successiva
	if r.m.jsort.key != "updated" && r.m.jsort.key != "id" {
		t.Fatalf("colonna successiva: %+v", r.m.jsort)
	}
}

func TestSortDocsAndSearchByHeader(t *testing.T) {
	r := newRig(t, 8)
	ctx := context.Background()
	id, _ := r.svc.NewJob(ctx, service.NewJobReq{Query: "TITLE(x)"})
	ti, _ := r.svc.StartTask(ctx, service.TaskReq{Kind: service.TaskJobRun, JobID: id})
	for {
		if x, _ := r.svc.Task(ctx, ti.ID); x.Status != service.TaskRunning {
			break
		}
	}
	r.key("2")
	r.exec(r.m.loadDocs(), 0)
	r.clickHeader("docs", "year")
	if r.m.dq.Sort != "-year" {
		t.Fatalf("clic su ANNO: %q", r.m.dq.Sort)
	}
	ys := r.m.dpage.Docs
	if len(ys) < 2 || ys[0].Year < ys[len(ys)-1].Year {
		t.Fatal("documenti non ordinati per anno decrescente")
	}
	r.clickHeader("docs", "title")
	if r.m.dq.Sort != "title" {
		t.Fatalf("clic su TITOLO: %q", r.m.dq.Sort)
	}

	r.key("3")
	r.typ("TITLE(x)")
	r.key("enter")
	r.clickHeader("search", "cited")
	d := r.m.sres.Docs
	for i := 1; i < len(d); i++ {
		if d[i-1].CitedBy < d[i].CitedBy {
			t.Fatal("risultati non ordinati per citazioni")
		}
	}
	r.key("S")
	if r.m.ssort.desc {
		t.Fatal("S deve invertire il verso")
	}
}

func TestDirPickerAndEditWizard(t *testing.T) {
	r := newRig(t, 6)
	ctx := context.Background()
	base := t.TempDir()
	os.MkdirAll(filepath.Join(base, "progetti", "pan"), 0o755)
	id, _ := r.svc.NewJob(ctx, service.NewJobReq{Name: "orig", Query: "TITLE(x)", OutputDir: filepath.Join(base, "progetti")})
	r.exec(r.m.loadJobs(), 0)

	// modifica: passo Output, Ctrl+O, entra in "pan", usa questa cartella
	r.key("m")
	r.wantView("Modifica il job")
	for i := 0; i < 3; i++ {
		r.send(tea.KeyMsg{Type: tea.KeyPgDown})
	}
	r.wantView("Passo 4 di 5")
	r.send(tea.KeyMsg{Type: tea.KeyCtrlO})
	if r.m.dp == nil {
		t.Fatal("selettore non aperto")
	}
	r.wantView("Scegli la cartella")
	r.wantView("▸ pan")
	r.key("down")
	r.key("down") // 0 usa, 1 superiore, 2 pan
	r.key("enter")
	r.wantView(filepath.Join(base, "progetti", "pan"))
	r.key("backspace") // torna a progetti
	r.wantView("▸ pan")
	r.key("down")
	r.key("down")
	r.key("enter") // entra in pan
	r.key("n")     // nuova sottocartella
	r.typ("risultati")
	r.key("enter")
	if r.m.dp != nil {
		t.Fatal("selettore ancora aperto")
	}
	want := filepath.Join(base, "progetti", "pan", "risultati")
	if got := r.m.fm.fields[0].text(); got != want {
		t.Fatalf("cartella scelta %q, attesa %q", got, want)
	}
	// riepilogo: nessuna ripartenza (definizione invariata), salva
	r.send(tea.KeyMsg{Type: tea.KeyPgDown})
	r.wantView("Cartella: " + want)
	if strings.Contains(r.view(), "ricomincia da zero") {
		t.Fatal("avviso di ripartenza senza cambi di definizione")
	}
	r.key("ctrl+s")
	j, _ := r.svc.Store.GetJob(id)
	if j.OutputDir != want || j.Status != "pending" {
		t.Fatalf("dopo la modifica: %+v", j)
	}
	if _, err := os.Stat(want); err != nil {
		t.Fatal("cartella nuova non creata")
	}

	// modifica della query: avviso nel riepilogo, ripartenza
	r.key("m")
	r.send(tea.KeyMsg{Type: tea.KeyCtrlU})
	r.typ("TITLE(y)")
	for i := 0; i < 4; i++ {
		r.send(tea.KeyMsg{Type: tea.KeyPgDown})
	}
	r.wantView("ricomincia da zero")
	r.key("ctrl+s")
	if j, _ := r.svc.Store.GetJob(id); j.Query != "TITLE(y)" {
		t.Fatalf("query non modificata: %q", j.Query)
	}

	// duplica: nome "(copia)", stessa cartella
	r.exec(r.m.loadJobs(), 0)
	r.key("c")
	r.wantView("Duplica il job")
	r.key("down")
	if r.m.fm.fields[1].text() != "orig (copia)" {
		t.Fatalf("nome della copia: %q", r.m.fm.fields[1].text())
	}
	for i := 0; i < 4; i++ {
		r.send(tea.KeyMsg{Type: tea.KeyPgDown})
	}
	r.key("space") // non avviare
	r.key("ctrl+s")
	jobs, _ := r.svc.Jobs(ctx)
	if len(jobs) != 2 || jobs[1].Name != "orig (copia)" || jobs[1].OutputDir != want || jobs[1].Query != "TITLE(y)" {
		t.Fatalf("copia: %+v", jobs)
	}

	// riesegui con conferma
	r.exec(r.m.loadJobs(), 0)
	r.m.jcur = 0
	r.key("x")
	r.waitTasks()
	r.key("R")
	r.key("s")
	r.waitTasks()
	if j, _ := r.svc.Store.GetJob(id); j.Status != "done" {
		t.Fatalf("riesecuzione: %+v", j)
	}
}

func TestDirPickerServerRelative(t *testing.T) {
	r := newRig(t, 2)
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "gruppo", "a"), 0o755)
	r.svc.OutputRoot = root
	r.m.Remote = true // i percorsi sono relativi alla radice, come con un server remoto
	r.key("n")
	r.typ("TITLE(x)")
	for i := 0; i < 3; i++ {
		r.send(tea.KeyMsg{Type: tea.KeyPgDown})
	}
	r.send(tea.KeyMsg{Type: tea.KeyCtrlO})
	r.wantView("Cartelle del server")
	r.wantView("(radice)")
	if strings.Contains(r.view(), root) {
		t.Fatal("percorso assoluto del server mostrato")
	}
	r.key("down") // alla radice non c'è "superiore": 0 usa, 1 gruppo
	r.key("enter")
	r.key("down")
	r.key("down")
	r.key("enter") // a
	r.key("up")
	r.key("up")
	r.key("enter") // usa questa cartella
	if got := r.m.fm.fields[0].text(); got != "gruppo/a" {
		t.Fatalf("cartella relativa scelta: %q", got)
	}
}

// La copia conserva la cartella esatta dell'originale e applica i cambi del wizard.
func TestDuplicateWithChanges(t *testing.T) {
	r := newRig(t, 3)
	ctx := context.Background()
	out := t.TempDir()
	id, _ := r.svc.NewJob(ctx, service.NewJobReq{Name: "orig", Query: "TITLE(x)", OutputDir: out, ExportFormats: []string{"ris"}})
	r.exec(r.m.loadJobs(), 0)
	r.key("c")
	r.send(tea.KeyMsg{Type: tea.KeyPgDown}) // Estrazione
	r.key("right")                          // COMPLETE
	for i := 0; i < 3; i++ {
		r.send(tea.KeyMsg{Type: tea.KeyPgDown})
	}
	r.key("space") // non avviare
	r.key("ctrl+s")
	jobs, _ := r.svc.Jobs(ctx)
	if len(jobs) != 2 {
		t.Fatalf("job: %+v", jobs)
	}
	c := jobs[1]
	if c.ID == id || c.Name != "orig (copia)" || c.View != "COMPLETE" || c.OutputDir != out || strings.Join(c.ExportFormats, ",") != "ris" {
		t.Fatalf("copia: %+v", c)
	}
	if o, _ := r.svc.Store.GetJob(id); o.View != "STANDARD" {
		t.Fatal("l'originale non deve cambiare")
	}
}
