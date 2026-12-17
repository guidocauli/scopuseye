package tui

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/guidocauli/scopuseye/internal/mockscopus"
	"github.com/guidocauli/scopuseye/internal/oa"
	"github.com/guidocauli/scopuseye/internal/scopus"
	"github.com/guidocauli/scopuseye/internal/service"
	"github.com/guidocauli/scopuseye/internal/store"
)

type rig struct {
	t   *testing.T
	m   *Model
	svc *service.Service
	mk  *mockscopus.Mock
}

func newRig(t *testing.T, n int) *rig {
	t.Helper()
	mk := mockscopus.New(n)
	mk.Errorf = t.Errorf
	t.Cleanup(mk.Close)
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	c := scopus.New(mk.URL, "KEY", "", 1000)
	c.Quotas = st
	c.BackoffBase = time.Millisecond
	o := oa.New(mk.URL+"/unpaywall/v2", "x@example.org")
	o.AllowPrivate = true
	o.HostGap = time.Millisecond
	svc := service.New(st, c, o, filepath.Join(dir, "files"))
	t.Cleanup(svc.Close)
	r := &rig{t: t, m: New(svc), svc: svc, mk: mk}
	r.send(tea.WindowSizeMsg{Width: 110, Height: 30})
	return r
}

// send recapita un messaggio ed esegue ricorsivamente i comandi restituiti
// (tranne i tick, che sono timer).
func (r *rig) send(msg tea.Msg) {
	r.t.Helper()
	_, cmd := r.m.Update(msg)
	r.exec(cmd, 0)
}

func (r *rig) exec(cmd tea.Cmd, depth int) {
	if cmd == nil || depth > 6 {
		return
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	var out tea.Msg
	select {
	case out = <-done:
	case <-time.After(3 * time.Second):
		return // tick o comando che attende: ignorato
	}
	switch v := out.(type) {
	case nil:
	case tea.BatchMsg:
		for _, c := range v {
			r.exec(c, depth+1)
		}
	case tickMsg:
	default:
		_, next := r.m.Update(v)
		r.exec(next, depth+1)
	}
}

func (r *rig) key(s string) {
	r.t.Helper()
	switch s {
	case "enter":
		r.send(tea.KeyMsg{Type: tea.KeyEnter})
	case "esc":
		r.send(tea.KeyMsg{Type: tea.KeyEsc})
	case "tab":
		r.send(tea.KeyMsg{Type: tea.KeyTab})
	case "down":
		r.send(tea.KeyMsg{Type: tea.KeyDown})
	case "up":
		r.send(tea.KeyMsg{Type: tea.KeyUp})
	case "ctrl+s":
		r.send(tea.KeyMsg{Type: tea.KeyCtrlS})
	case "left":
		r.send(tea.KeyMsg{Type: tea.KeyLeft})
	case "right":
		r.send(tea.KeyMsg{Type: tea.KeyRight})
	case "space":
		r.send(tea.KeyMsg{Type: tea.KeySpace})
	case "backspace":
		r.send(tea.KeyMsg{Type: tea.KeyBackspace})
	default:
		r.send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)})
	}
}

func (r *rig) typ(s string) {
	for _, ch := range s {
		if ch == ' ' {
			r.send(tea.KeyMsg{Type: tea.KeySpace})
		} else {
			r.send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{ch}})
		}
	}
}

func (r *rig) view() string { return r.m.View() }

func (r *rig) waitTasks() {
	r.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		ts, _ := r.svc.Tasks(context.Background())
		busy := false
		for _, x := range ts {
			if x.Status == service.TaskRunning {
				busy = true
			}
		}
		if !busy {
			r.send(tickMsg{})
			r.send(jobsMsg{})
			r.exec(r.m.loadJobs(), 0)
			r.exec(r.m.loadTasks(), 0)
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	r.t.Fatal("task non concluso")
}

func (r *rig) wantView(sub string) {
	r.t.Helper()
	if v := r.view(); !strings.Contains(v, sub) {
		r.t.Fatalf("la vista non contiene %q:\n%s", sub, v)
	}
}

func TestFullFlow(t *testing.T) {
	r := newRig(t, 12)
	r.wantView("Nessun job")

	// nuovo job con la procedura guidata
	r.key("n")
	r.wantView("Nuovo job")
	r.wantView("Passo 1 di 5")
	r.typ("TITLE(x)")
	r.send(tea.KeyMsg{Type: tea.KeyCtrlT}) // conta i risultati
	r.wantView("12 risultati.")
	r.key("tab")
	r.typ("prova")
	r.key("enter") // → passo Estrazione
	r.wantView("Passo 2 di 5")
	r.key("right") // vista COMPLETE
	r.send(tea.KeyMsg{Type: tea.KeyPgDown})
	r.wantView("Passo 3 di 5")
	r.wantView("12 risultati.\nEstrazione (COMPLETE)")
	r.key("esc") // indietro e di nuovo avanti: i valori restano
	r.wantView("Passo 2 di 5")
	r.send(tea.KeyMsg{Type: tea.KeyPgDown})
	r.key("enter") // → Output
	r.wantView("Passo 4 di 5")
	r.key("enter")
	r.key("enter") // → Riepilogo
	r.wantView("Passo 5 di 5")
	r.wantView("Query: TITLE(x)")
	r.key("space") // non avviare subito
	r.key("enter") // crea
	if jobs, _ := r.svc.Jobs(context.Background()); len(jobs) != 1 || jobs[0].Name != "prova" || jobs[0].Split != "none" || jobs[0].View != "COMPLETE" {
		t.Fatalf("job creato male: %+v", jobs)
	}
	r.exec(r.m.loadJobs(), 0)
	r.wantView("prova")

	// avvio ed esecuzione
	r.key("x")
	r.waitTasks()
	r.wantView("12/12")
	r.wantView("done")

	// dettaglio job
	r.key("enter")
	r.wantView("Job 1")
	r.wantView("Documenti: 12")
	r.key("esc")

	// arricchimento + full text sul job selezionato (moduli con le opzioni)
	r.key("e")
	r.wantView("Arricchisci")
	r.key("ctrl+s")
	r.waitTasks()
	r.key("f")
	r.wantView("Scarica full text")
	r.key("ctrl+s")
	r.waitTasks()
	st, _ := r.svc.Stats(context.Background(), 0)
	if st.Docs.Enriched < 10 || st.Files["pdf"]["ok"] == 0 {
		t.Fatalf("stats dopo e/f: %+v", st)
	}

	// documenti: lista, filtro testo, ordinamento, dettaglio
	r.key("2")
	r.exec(r.m.loadDocs(), 0)
	r.wantView("1–12 di 12")
	r.key("/")
	if !r.m.dedit {
		t.Fatal("campo filtro non attivo")
	}
	r.typ("Titolo arricchito")
	if r.m.dfilter.String() != "Titolo arricchito" {
		t.Fatalf("testo digitato: %q", r.m.dfilter.String())
	}
	r.key("enter")
	if r.m.dpage.Total != st.Docs.Enriched {
		t.Fatalf("filtro: %d (query %+v) docs %d", r.m.dpage.Total, r.m.dq, len(r.m.dpage.Docs))
	}
	r.key("x") // azzera
	r.key("s")
	if r.m.dq.Sort != "creator" {
		t.Fatalf("ordinamento: %q", r.m.dq.Sort)
	}
	r.key("S")
	if r.m.dq.Sort != "-creator" {
		t.Fatalf("verso opposto: %q", r.m.dq.Sort)
	}
	r.wantView("PRIMO AUTORE▼")
	r.key("p")
	if r.m.dq.HasPDF != "yes" {
		t.Fatal("filtro pdf")
	}
	if r.m.dpage.Total == 0 {
		t.Fatal("nessun documento con PDF")
	}
	r.key("x") // azzera i filtri
	r.key("a") // solo arricchiti
	r.key("enter")
	r.wantView("EID 2-s2.0-")
	r.wantView("Abstract")
	r.key("down")
	r.key("esc")
	r.wantView("1–")

	// scheda stato
	r.key("4")
	r.wantView("Task")
	r.wantView("job_run")
	r.wantView("Log")
}

func TestErrorDialogAndConfirm(t *testing.T) {
	r := newRig(t, 3)
	// query vuota: la procedura guidata non va avanti
	r.key("n")
	r.key("enter")
	r.key("enter")
	r.wantView("scrivi la query")
	if r.m.fm.step != 0 {
		t.Fatal("passo successivo con la query vuota")
	}
	// anni non validi: si resta sul passo Estrazione
	r.typ("TITLE(x)")
	r.send(tea.KeyMsg{Type: tea.KeyPgDown})
	r.key("down")
	r.key("space") // dividi per anno, senza anni
	r.send(tea.KeyMsg{Type: tea.KeyPgDown})
	r.wantView("servono l'anno iniziale")
	r.key("space") // niente divisione
	r.send(tea.KeyMsg{Type: tea.KeyPgDown})
	r.send(tea.KeyMsg{Type: tea.KeyPgDown})
	// cartella relativa: rifiutata dal servizio → finestra d'errore
	r.typ("relativa")
	r.send(tea.KeyMsg{Type: tea.KeyPgDown})
	r.key("ctrl+s")
	if r.m.errDlg == "" {
		t.Fatal("errore atteso per la cartella relativa")
	}
	v := r.view()
	if !strings.Contains(v, "Errore") || !strings.Contains(v, "Invio per chiudere") {
		t.Fatalf("finestra d'errore assente:\n%s", v)
	}
	r.key("x") // un tasto qualsiasi non deve agire finché la finestra è aperta
	if r.m.errDlg == "" {
		t.Fatal("la finestra si è chiusa con un tasto diverso da Invio")
	}
	r.key("enter")
	if r.m.errDlg != "" {
		t.Fatal("Invio non ha chiuso la finestra")
	}

	// eliminazione con conferma
	id, _ := r.svc.NewJob(context.Background(), service.NewJobReq{Query: "TITLE(x)"})
	r.exec(r.m.loadJobs(), 0)
	r.key("d")
	r.wantView("Eliminare il job")
	r.key("n")
	if jobs, _ := r.svc.Jobs(context.Background()); len(jobs) != 1 {
		t.Fatal("job eliminato nonostante 'n'")
	}
	r.key("d")
	r.key("s")
	if jobs, _ := r.svc.Jobs(context.Background()); len(jobs) != 0 {
		t.Fatalf("job %d non eliminato", id)
	}
}

func TestSearchAndPromoteToJob(t *testing.T) {
	r := newRig(t, 30)
	r.key("3")
	r.typ("TITLE(x)")
	r.key("enter")
	if r.m.sres == nil || r.m.sres.Total != 30 || len(r.m.sres.Docs) != 25 {
		t.Fatalf("risultato: %+v", r.m.sres)
	}
	r.wantView("30 risultati totali")
	r.key("n")
	r.wantView("Nuovo job")
	if r.m.fm.fields[0].text() != "TITLE(x)" {
		t.Fatalf("query non propagata: %q", r.m.fm.fields[0].text())
	}
	r.key("esc")
	// query che non passa la validazione del servizio
	r.key("3")
	r.key("/")
	r.send(tea.KeyMsg{Type: tea.KeyCtrlU})
	r.typ("   ")
	r.key("enter")
	if r.m.sbusy {
		t.Fatal("ricerca con query vuota avviata")
	}
}

// La vista deve reggere finestre minuscole e contenuti anomali senza panico.
func TestViewRobust(t *testing.T) {
	r := newRig(t, 6)
	id, _ := r.svc.NewJob(context.Background(), service.NewJobReq{Name: "日本語の名前\twith\ttabs", Query: "TITLE(x)"})
	_ = id
	r.exec(r.m.loadJobs(), 0)
	r.key("x")
	r.waitTasks()
	r.exec(r.m.loadDocs(), 0)
	for _, sz := range [][2]int{{1, 1}, {10, 3}, {20, 6}, {40, 10}, {200, 60}} {
		r.send(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		for _, k := range []string{"1", "2", "3", "4"} {
			r.key(k)
			_ = r.view()
		}
		r.key("2")
		r.key("enter")
		_ = r.view()
		r.key("esc")
	}
	// niente righe più larghe del terminale (ignorando i codici colore)
	r.send(tea.WindowSizeMsg{Width: 60, Height: 20})
	for _, k := range []string{"1", "2", "3", "4"} {
		r.key(k)
		for _, ln := range strings.Split(r.view(), "\n") {
			if w := lipglossWidth(ln); w > 60 {
				t.Errorf("scheda %s: riga di larghezza %d > 60: %q", k, w, ln)
			}
		}
	}
	// documenti inesistente: errore leggibile, nessun panico
	r.send(docMsg{err: service.ErrNotFound})
	if r.m.errDlg == "" {
		t.Fatal("errore non mostrato")
	}
}

// Una risposta di pagina superata da una richiesta più recente va scartata.
func TestStaleDocsResponseDiscarded(t *testing.T) {
	r := newRig(t, 6)
	old := r.m.dgen
	r.m.dgen += 5
	r.send(docsMsg{gen: old, page: &service.DocPage{Total: 999}})
	if r.m.dpage != nil && r.m.dpage.Total == 999 {
		t.Fatal("risposta superata applicata")
	}
}

func TestInputEditing(t *testing.T) {
	in := newInput("x", "ciao")
	in.handle(tea.KeyMsg{Type: tea.KeyLeft})
	in.handle(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("é")})
	in.handle(tea.KeyMsg{Type: tea.KeyBackspace})
	in.handle(tea.KeyMsg{Type: tea.KeyBackspace})
	if in.String() != "cio" {
		t.Fatalf("%q", in.String())
	}
	in.handle(tea.KeyMsg{Type: tea.KeyHome})
	in.handle(tea.KeyMsg{Type: tea.KeyBackspace}) // a inizio riga: nessun effetto
	in.handle(tea.KeyMsg{Type: tea.KeyDelete})
	if in.String() != "io" {
		t.Fatalf("%q", in.String())
	}
	in.handle(tea.KeyMsg{Type: tea.KeyEnd})
	for i := 0; i < 5; i++ {
		in.handle(tea.KeyMsg{Type: tea.KeyDelete}) // oltre la fine
		in.handle(tea.KeyMsg{Type: tea.KeyRight})
	}
	if in.String() != "io" || in.pos != 2 {
		t.Fatalf("%q pos=%d", in.String(), in.pos)
	}
	long := newInput("l", strings.Repeat("a", 100))
	if got := long.view(10, true); len([]rune(got)) > 10 {
		t.Fatalf("vista troppo larga: %d", len([]rune(got)))
	}
}
