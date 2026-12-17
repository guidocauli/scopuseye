package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/guidocauli/scopuseye/internal/export"
	"github.com/guidocauli/scopuseye/internal/service"
)

func (r *rig) ready(n int) int64 {
	r.t.Helper()
	ctx := context.Background()
	id, _ := r.svc.NewJob(ctx, service.NewJobReq{Name: "j", Query: "TITLE(x)"})
	ti, _ := r.svc.StartTask(ctx, service.TaskReq{Kind: service.TaskJobRun, JobID: id})
	for {
		x, _ := r.svc.Task(ctx, ti.ID)
		if x.Status != service.TaskRunning {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	r.exec(r.m.loadJobs(), 0)
	r.exec(r.m.loadDocs(), 0)
	return id
}

// Il cursore resta visibile anche in liste più lunghe dello schermo.
func TestListsScrollWithCursor(t *testing.T) {
	r := newRig(t, 80)
	r.ready(80)
	r.send(tea.WindowSizeMsg{Width: 100, Height: 15})
	r.key("2")
	for i := 0; i < 60; i++ {
		r.key("down")
	}
	sel := r.m.dpage.Docs[r.m.dcur].Title
	if !strings.Contains(r.view(), sel) {
		t.Fatalf("la riga selezionata %q non è visibile:\n%s", sel, r.view())
	}
	if n := len(strings.Split(r.view(), "\n")); n > 15 {
		t.Fatalf("vista di %d righe in un terminale di 15", n)
	}
	r.key("G")
	if r.m.dcur != len(r.m.dpage.Docs)-1 || !strings.Contains(r.view(), r.m.dpage.Docs[r.m.dcur].Title) {
		t.Fatal("fine lista non visibile")
	}
	// molti job
	for i := 0; i < 30; i++ {
		r.svc.NewJob(context.Background(), service.NewJobReq{Name: "lavoro-" + string(rune('A'+i%26)) + string(rune('a'+i/26)), Query: "TITLE(y)"})
	}
	r.exec(r.m.loadJobs(), 0)
	r.key("1")
	r.key("G")
	last := r.m.jobs[len(r.m.jobs)-1].Name
	if !strings.Contains(r.view(), last) {
		t.Fatalf("ultimo job %q non visibile", last)
	}
}

func TestEnrichFormOptionsAndValidation(t *testing.T) {
	r := newRig(t, 20)
	r.ready(20)
	r.key("1")
	r.key("e")
	// campi: Documenti, Citazioni minime, ...
	r.key("down")
	r.typ("molte")
	r.key("ctrl+s")
	if r.m.fm == nil || !strings.Contains(r.view(), "non è un numero") {
		t.Fatalf("errore di validazione non mostrato nel modulo:\n%s", r.view())
	}
	r.send(tea.KeyMsg{Type: tea.KeyCtrlU})
	r.typ("15")
	r.key("ctrl+s")
	if r.m.fm != nil {
		t.Fatal("modulo non chiuso")
	}
	r.waitTasks()
	st, _ := r.svc.Stats(context.Background(), 0)
	if st.Docs.Enriched != 5 { // citazioni 15..19
		t.Fatalf("filtro citazioni minime non applicato: %d arricchiti", st.Docs.Enriched)
	}
}

func TestFetchFormValidation(t *testing.T) {
	r := newRig(t, 4)
	r.ready(4)
	r.key("f")
	r.key("space") // PDF off
	r.key("ctrl+s")
	if r.m.fm == nil || !strings.Contains(r.m.fm.err, "almeno un formato") {
		t.Fatalf("validazione formati: %+v", r.m.fm)
	}
	if ts, _ := r.svc.Tasks(context.Background()); len(ts) != 1 {
		t.Fatal("task avviato con un modulo non valido")
	}
	r.key("esc")
	if r.m.fm != nil {
		t.Fatal("Esc non chiude il modulo")
	}
}

func TestExportFormAndOverwrite(t *testing.T) {
	r := newRig(t, 6)
	r.ready(6)
	out := filepath.Join(t.TempDir(), "sotto", "dati.bib")
	r.key("w")
	for _, f := range export.Formats { // fino a bibtex
		if f == "bibtex" {
			break
		}
		r.key("right")
	}
	r.key("down") // refs
	r.key("down") // documenti
	r.key("down") // file
	r.typ(out)
	r.key("enter")
	b, err := os.ReadFile(out)
	if err != nil || !strings.Contains(string(b), "@article{") {
		t.Fatalf("esportazione: %v %q", err, b)
	}
	// secondo export sullo stesso file: conferma richiesta, 'n' non sovrascrive
	os.WriteFile(out, []byte("ORIGINALE"), 0o644)
	r.key("w")
	r.key("down")
	r.key("down")
	r.key("down")
	r.typ(out)
	r.key("enter")
	if r.m.ask == nil || !strings.Contains(r.view(), "esiste già") {
		t.Fatalf("conferma di sovrascrittura assente:\n%s", r.view())
	}
	r.key("n")
	if b, _ := os.ReadFile(out); string(b) != "ORIGINALE" {
		t.Fatal("file sovrascritto senza conferma")
	}
	r.key("w")
	r.key("down")
	r.key("down")
	r.key("down")
	r.typ(out)
	r.key("enter")
	r.key("s")
	if b, _ := os.ReadFile(out); !strings.Contains(string(b), "2-s2.0-") {
		t.Fatalf("file non sovrascritto dopo la conferma: %q", b)
	}
}

func TestOutputDirAndJobDetailActions(t *testing.T) {
	r := newRig(t, 4)
	id := r.ready(4)
	dir := filepath.Join(t.TempDir(), "uscita")
	r.key("enter") // dettaglio
	r.wantView("Output: cartella predefinita")
	r.key("o")
	r.typ(dir)
	r.key("enter")
	j, _ := r.svc.Job(context.Background(), id)
	if j.Job.OutputDir != dir {
		t.Fatalf("cartella: %q", j.Job.OutputDir)
	}
	r.exec(r.m.loadJobDetail(id), 0)
	r.wantView("Output: " + dir)
	// full text dal dettaglio: nella cartella del job
	r.key("f")
	r.key("ctrl+s")
	r.waitTasks()
	if ents, _ := os.ReadDir(dir); len(ents) == 0 {
		t.Fatal("full text non nella cartella del job")
	}
}

func TestSaveFileFromDocDetail(t *testing.T) {
	r := newRig(t, 4)
	r.ready(4)
	r.svc.StartTask(context.Background(), service.TaskReq{Kind: service.TaskFetch, Formats: []string{"pdf"}})
	r.waitTasks()
	r.key("2")
	r.exec(r.m.loadDocs(), 0)
	r.key("p") // solo con PDF
	r.key("enter")
	r.wantView("EID")
	out := filepath.Join(t.TempDir(), "art.pdf")
	r.key("s")
	r.key("down")
	r.typ(out)
	r.key("enter")
	b, err := os.ReadFile(out)
	if err != nil || !strings.HasPrefix(string(b), "%PDF") {
		t.Fatalf("file salvato: %v %q", err, b)
	}
}

func TestSearchDetailEstimateAndView(t *testing.T) {
	r := newRig(t, 30)
	r.key("3")
	r.typ("TITLE(x)")
	r.key("v") // in modifica: è testo della query
	if !strings.HasSuffix(r.m.sq.String(), "v") {
		t.Fatal("v durante la scrittura deve finire nella query")
	}
	r.send(tea.KeyMsg{Type: tea.KeyBackspace})
	r.key("enter")
	if r.m.sres == nil {
		t.Fatal("nessun risultato")
	}
	r.key("v")
	r.key("l")
	r.wantView("vista COMPLETE")
	r.wantView("risultati da mostrare 100")
	r.key("e")
	r.wantView("30 risultati. Estrazione (COMPLETE)")
	r.key("down")
	r.key("enter")
	r.wantView("Titolo 1") // il secondo per citazioni? basta che si apra un dettaglio
	if r.m.sc != scDocDetail {
		t.Fatal("dettaglio non aperto dalla ricerca")
	}
	r.key("esc")
	if r.m.sc != scSearch {
		t.Fatal("Esc non torna alla ricerca")
	}
}

func TestNewJobStartImmediately(t *testing.T) {
	r := newRig(t, 5)
	r.key("n")
	r.typ("TITLE(x)")
	for i := 0; i < 5; i++ { // Ctrl+S avanza fino all'ultimo passo e conferma ("Avvia subito" è attivo)
		r.key("ctrl+s")
	}
	r.waitTasks()
	jobs, _ := r.svc.Jobs(context.Background())
	if len(jobs) != 1 || jobs[0].Status != "done" {
		t.Fatalf("job non avviato: %+v", jobs)
	}
}

func TestHelpQuitConfirmAndMouse(t *testing.T) {
	r := newRig(t, 30)
	r.key("?")
	r.wantView("Comandi")
	r.key("x") // chiude l'aiuto senza agire
	if r.m.help {
		t.Fatal("aiuto non chiuso")
	}
	// clic sulla scheda "3 Cerca"
	x := 0
	for i := 0; i < 2; i++ {
		x += len([]rune(tabNames[i])) + 4
	}
	r.send(tea.MouseMsg{X: x + 1, Y: 1, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	if r.m.sc != scSearch {
		t.Fatalf("clic sulla scheda: schermata %d", r.m.sc)
	}
	// dalla scheda Cerca (query in modifica) si esce con Esc anche senza risultati
	r.key("esc")
	r.key("1")
	if r.m.sc != scJobs {
		t.Fatalf("bloccati nella scheda Cerca: %d", r.m.sc)
	}
	r.key("3")
	r.key("tab")
	if r.m.sc != scInfo || r.m.sedit {
		t.Fatalf("Tab dalla query: scheda %d, modifica %v", r.m.sc, r.m.sedit)
	}
	// uscita con un task in corso: chiede conferma
	r.key("1")
	gate := make(chan struct{})
	defer close(gate)
	r.mk.OnSearch = func(int) { <-gate }
	id, _ := r.svc.NewJob(context.Background(), service.NewJobReq{Query: "TITLE(x)", View: "COMPLETE"})
	r.svc.StartTask(context.Background(), service.TaskReq{Kind: service.TaskJobRun, JobID: id})
	r.exec(r.m.loadTasks(), 0)
	_, cmd := r.m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	if cmd != nil || r.m.ask == nil {
		t.Fatal("uscita senza conferma con task in corso")
	}
	_, cmd = r.m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("n")})
	if cmd != nil {
		t.Fatal("uscita nonostante 'n'")
	}
	// in modalità remota i task continuano sul server: nessuna conferma
	r.m.Remote = true
	if _, cmd = r.m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")}); cmd == nil {
		t.Fatal("in remoto l'uscita deve essere immediata")
	}
	r.svc.CancelTask(context.Background(), "t1")
	r.mk.OnSearch = nil
}

func TestFormsRobustSizes(t *testing.T) {
	r := newRig(t, 6)
	r.ready(6)
	opens := []func(){
		func() { r.m.jobWizard(wizNew, nil, "TITLE(x)") },
		func() { r.m.enrichForm(&r.m.jobs[0]) },
		func() { r.m.fetchForm(&r.m.jobs[0]) },
		func() { r.m.exportForm(nil) },
		func() { r.m.outDirForm(&r.m.jobs[0]) },
		func() { r.m.help = true },
	}
	for _, sz := range [][2]int{{1, 1}, {12, 4}, {30, 8}, {60, 20}, {200, 60}} {
		r.send(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		for _, open := range opens {
			open()
			v := r.view()
			if sz[0] >= 30 {
				for _, ln := range strings.Split(v, "\n") {
					if w := lipglossWidth(ln); w > sz[0] {
						t.Fatalf("%dx%d: riga di %d colonne: %q", sz[0], sz[1], w, ln)
					}
				}
			}
			r.m.fm, r.m.help = nil, false
		}
	}
}

func TestJobFormatsForm(t *testing.T) {
	r := newRig(t, 5)
	id := r.ready(5)
	out := filepath.Join(t.TempDir(), "o")
	if _, err := r.svc.SetJobOutputDir(context.Background(), id, out); err != nil {
		t.Fatal(err)
	}
	r.exec(r.m.loadJobs(), 0)
	r.key("F")
	r.wantView("Esportazione automatica del job")
	r.typ("csv,doc")
	r.key("ctrl+s")
	if r.m.fm == nil || !strings.Contains(r.m.fm.err, "non valido") {
		t.Fatalf("formato non valido accettato: %+v", r.m.fm)
	}
	r.send(tea.KeyMsg{Type: tea.KeyCtrlU})
	r.typ("csv,ris")
	r.key("ctrl+s") // con "esporta subito"
	j, _ := r.svc.Job(context.Background(), id)
	if strings.Join(j.Job.ExportFormats, ",") != "csv,ris" {
		t.Fatalf("formati: %v", j.Job.ExportFormats)
	}
	if ents, _ := os.ReadDir(out); len(ents) != 2 {
		t.Fatalf("file esportati: %d", len(ents))
	}
	if !strings.Contains(r.m.status, "esportato") {
		t.Fatalf("stato: %q", r.m.status)
	}
}
