package ui

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/guidocauli/scopuseye/internal/api"
	"github.com/guidocauli/scopuseye/internal/boot"
	"github.com/guidocauli/scopuseye/internal/config"
	"github.com/guidocauli/scopuseye/internal/mockscopus"
	"github.com/guidocauli/scopuseye/internal/oa"
	"github.com/guidocauli/scopuseye/internal/scopus"
	"github.com/guidocauli/scopuseye/internal/service"
	"github.com/guidocauli/scopuseye/internal/store"
)

type rig struct {
	t    *testing.T
	a    *App
	svc  *service.Service
	mock *mockscopus.Mock
	dir  string
}

func newRig(t *testing.T, n int) *rig {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("SCOPUSEYE_CONFIG", filepath.Join(dir, "cfg", "c.toml"))
	t.Setenv("SCOPUSEYE_DATA", dir)
	t.Setenv("HOME", dir)
	mk := mockscopus.New(n)
	mk.Errorf = t.Errorf
	t.Cleanup(mk.Close)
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
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	op := &boot.Opened{Backend: svc, Local: svc, Cfg: cfg, Close: func() {}}
	fa := test.NewApp()
	t.Cleanup(func() { test.NewApp() })
	a := New(fa, op)
	a.Sync = true
	a.W.Resize(fyne.NewSize(1000, 600))
	t.Cleanup(a.Close)
	return &rig{t: t, a: a, svc: svc, mock: mk, dir: dir}
}

func objs(root fyne.CanvasObject) []fyne.CanvasObject { return test.LaidOutObjects(root) }

// button cerca un pulsante per testo nella finestra w.
func (r *rig) button(w fyne.Window, text string) *widget.Button {
	r.t.Helper()
	for _, o := range objs(w.Content()) {
		if b, ok := o.(*widget.Button); ok && b.Text == text {
			return b
		}
	}
	r.t.Fatalf("pulsante %q non trovato", text)
	return nil
}

func (r *rig) tap(w fyne.Window, text string) {
	r.t.Helper()
	b := r.button(w, text)
	if b.Disabled() {
		r.t.Fatalf("pulsante %q disabilitato", text)
	}
	test.Tap(b)
}

func (r *rig) lastModal() *modal {
	r.t.Helper()
	if len(r.a.modals) == 0 {
		r.t.Fatal("nessuna finestra di dialogo aperta")
	}
	return r.a.modals[len(r.a.modals)-1]
}

func (r *rig) press(w fyne.Window, k fyne.KeyName) {
	if f := w.Canvas().OnTypedKey(); f != nil {
		f(&fyne.KeyEvent{Name: k})
	}
}

func (r *rig) entries(w fyne.Window) []*widget.Entry {
	var es []*widget.Entry
	for _, o := range objs(w.Content()) {
		if e, ok := o.(*widget.Entry); ok {
			es = append(es, e)
		}
	}
	return es
}

func (r *rig) check(w fyne.Window, text string) *widget.Check {
	r.t.Helper()
	for _, o := range objs(w.Content()) {
		if c, ok := o.(*widget.Check); ok && c.Text == text {
			return c
		}
	}
	r.t.Fatalf("casella %q non trovata", text)
	return nil
}

// wizardQuery compila il primo passo della procedura guidata (query e nome).
func (r *rig) wizardQuery(w fyne.Window, query, name string) {
	r.t.Helper()
	for _, e := range r.entries(w) {
		if e.MultiLine {
			e.SetText(query)
		} else if strings.HasPrefix(e.PlaceHolder, "facoltativo") {
			e.SetText(name)
		}
	}
}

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
			r.a.RefreshLive()
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	r.t.Fatal("task non concluso")
}

func (r *rig) selectTab(i int) { r.a.tabs.SelectIndex(i) }

func TestThemeNoBlurLightShadow(t *testing.T) {
	th := NewTheme()
	if th.Size(theme.SizeNameModalBlurRadius) != 0 {
		t.Fatal("la sfocatura dei dialoghi deve essere 0")
	}
	if th.Size(theme.SizeNamePadding) != theme.DefaultTheme().Size(theme.SizeNamePadding) {
		t.Fatal("le altre dimensioni devono restare quelle predefinite")
	}
	_, _, _, a := th.Color(theme.ColorNameShadow, theme.VariantDark).RGBA()
	if a == 0 || a > 0x2000 {
		t.Fatalf("ombra non leggera: alpha %#x", a)
	}
}

func TestJobLifecycleThroughDialogs(t *testing.T) {
	r := newRig(t, 12)
	r.selectTab(0)
	r.tap(r.a.W, "Nuovo job…")
	m := r.lastModal()
	if len(r.a.W.Canvas().Overlays().List()) == 0 {
		t.Fatal("la finestra madre non è bloccata mentre il dialogo è aperto")
	}
	// il dialogo è una finestra propria, diversa da quella principale
	if m.W == r.a.W {
		t.Fatal("il dialogo deve essere una finestra separata")
	}
	// procedura guidata: Avanti senza query non procede
	r.tap(m.W, "Avanti")
	if !strings.Contains(r.lastModal().W.Title(), "Errore") {
		t.Fatal("passo successivo con la query vuota")
	}
	r.press(r.lastModal().W, fyne.KeyReturn)
	r.wizardQuery(m.W, "TITLE(x)", "prova")
	r.tap(m.W, "Conta i risultati")
	r.tap(m.W, "Avanti") // Estrazione
	r.tap(m.W, "Avanti") // Costo: stima automatica
	found := false
	for _, o := range objs(m.W.Content()) {
		if l, ok := o.(*widget.Label); ok && strings.Contains(l.Text, "12 risultati.") {
			found = true
		}
	}
	if !found {
		t.Fatal("stima non mostrata nel passo Costo")
	}
	r.tap(m.W, "Indietro") // e di nuovo avanti: i valori restano
	r.tap(m.W, "Avanti")
	r.tap(m.W, "Avanti") // Output
	r.tap(m.W, "Avanti") // Riepilogo
	if !r.check(m.W, "Avvia subito l'estrazione").Checked {
		t.Fatal("«Avvia subito» dovrebbe essere attivo per un job nuovo")
	}
	r.tap(m.W, "Crea")
	if len(r.a.modals) != 0 {
		t.Fatal("il dialogo dovrebbe essersi chiuso")
	}
	if len(r.a.W.Canvas().Overlays().List()) != 0 {
		t.Fatal("la finestra madre è rimasta bloccata")
	}
	r.waitTasks()
	r.a.RefreshAll()
	if len(r.a.jobs.jobs) != 1 || r.a.jobs.jobs[0].Name != "prova" || r.a.jobs.jobs[0].Status != "done" || r.a.jobs.jobs[0].Fetched != 12 {
		t.Fatalf("job: %+v", r.a.jobs.jobs)
	}
	// selezione → dettaglio e pulsanti abilitati
	r.a.jobs.table.Select(widget.TableCellID{Row: 0, Col: 0})
	if r.a.jobs.detailJD == nil || r.a.jobs.detailJD.Stats.Docs != 12 {
		t.Fatalf("dettaglio: %+v", r.a.jobs.detailJD)
	}
	if r.a.jobs.bRun.Disabled() || r.a.jobs.bDel.Disabled() {
		t.Fatal("pulsanti disabilitati con un job selezionato")
	}

	// arricchimento da dialogo, con un campo non numerico → errore, nessun task
	before, _ := r.svc.Tasks(context.Background())
	r.tap(r.a.W, "Arricchisci…")
	em := r.lastModal()
	r.entries(em.W)[0].SetText("molte")
	r.tap(em.W, "Avvia")
	if x, _ := r.svc.Tasks(context.Background()); len(x) != len(before) {
		t.Fatal("task avviato nonostante un valore non valido")
	}
	if r.lastModal().W.Content() == nil || r.lastModal() == em {
		t.Fatal("finestra d'errore non mostrata")
	}
	r.press(r.lastModal().W, fyne.KeyReturn) // Invio chiude l'errore
	r.entries(em.W)[0].SetText("")
	r.tap(em.W, "Avvia")
	r.waitTasks()
	st, _ := r.svc.Stats(context.Background(), 0)
	if st.Docs.Enriched < 10 {
		t.Fatalf("arricchimento: %+v", st.Docs)
	}

	// full text
	r.tap(r.a.W, "Full text…")
	fm := r.lastModal()
	r.tap(fm.W, "Avvia")
	r.waitTasks()
	st, _ = r.svc.Stats(context.Background(), 0)
	if st.Files["pdf"]["ok"] == 0 {
		t.Fatalf("nessun PDF scaricato: %+v", st.Files)
	}

	// scheda Stato: task, log e archivio
	r.selectTab(3)
	r.a.status.refreshTasks()
	r.a.status.refreshInfo()
	if len(r.a.status.tasks) != 3 {
		t.Fatalf("task: %d", len(r.a.status.tasks))
	}
	if !strings.Contains(r.a.status.stats.Text, "Documenti 12") {
		t.Fatalf("archivio: %q", r.a.status.stats.Text)
	}
	r.a.status.table.Select(widget.TableCellID{Row: 0, Col: 0})
	if r.a.status.log.Text == "" {
		t.Fatal("log del task vuoto")
	}

	// eliminazione: Invio NON conferma, serve il clic
	r.selectTab(0)
	r.a.RefreshAll()
	r.a.jobs.table.Select(widget.TableCellID{Row: 0, Col: 0})
	r.tap(r.a.W, "Elimina…")
	cm := r.lastModal()
	r.press(cm.W, fyne.KeyReturn)
	if jobs, _ := r.svc.Jobs(context.Background()); len(jobs) != 1 {
		t.Fatal("Invio ha confermato un'eliminazione")
	}
	r.tap(cm.W, "Elimina")
	if jobs, _ := r.svc.Jobs(context.Background()); len(jobs) != 0 {
		t.Fatal("job non eliminato")
	}
	r.a.RefreshAll()
	if len(r.a.jobs.jobs) != 0 || !r.a.jobs.bRun.Disabled() {
		t.Fatal("la lista non si è aggiornata dopo l'eliminazione")
	}
}

func TestDocsFiltersPaginationAndDetail(t *testing.T) {
	r := newRig(t, 30)
	id, _ := r.svc.NewJob(context.Background(), service.NewJobReq{Query: "TITLE(x)", View: "COMPLETE"})
	if _, err := r.svc.StartTask(context.Background(), service.TaskReq{Kind: service.TaskJobRun, JobID: id}); err != nil {
		t.Fatal(err)
	}
	r.waitTasks()
	r.a.docs.q.Limit = 10 // paginazione visibile con pochi documenti
	r.selectTab(1)
	r.a.docs.reload()
	d := r.a.docs
	if d.page == nil || d.page.Total != 30 || len(d.page.Docs) != 10 || d.bPrev.Disabled() == false || d.bNext.Disabled() {
		t.Fatalf("pagina iniziale: %+v prev-dis=%v next-dis=%v", d.page, d.bPrev.Disabled(), d.bNext.Disabled())
	}
	first := d.page.Docs[0].EID
	test.Tap(d.bNext)
	if d.q.Offset != 10 || d.page.Docs[0].EID == first || d.bPrev.Disabled() {
		t.Fatalf("pagina 2: offset %d", d.q.Offset)
	}
	test.Tap(d.bNext)
	test.Tap(d.bNext) // oltre l'ultima: nessun effetto
	if d.q.Offset != 20 || !d.bNext.Disabled() {
		t.Fatalf("ultima pagina: offset %d", d.q.Offset)
	}

	// filtri non validi → errore leggibile, filtri precedenti conservati
	d.from.SetText("duemila")
	d.apply()
	if len(r.a.modals) != 1 || !strings.Contains(r.lastModal().W.Title(), "Errore") {
		t.Fatalf("errore atteso, finestre: %d", len(r.a.modals))
	}
	r.press(r.lastModal().W, fyne.KeyEnter)
	if len(r.a.modals) != 0 {
		t.Fatal("Invio non ha chiuso l'errore")
	}
	d.from.SetText("2021")
	d.to.SetText("2021")
	d.apply()
	if d.q.Offset != 0 || d.page.Total == 0 || d.page.Total >= 30 {
		t.Fatalf("filtro anno: %+v", d.page)
	}
	for _, x := range d.page.Docs {
		if x.Year != 2021 {
			t.Fatalf("anno %d fuori filtro", x.Year)
		}
	}
	d.reset()
	if d.page.Total != 30 || d.q.YearFrom != 0 || d.from.Text != "" {
		t.Fatalf("azzeramento: %+v", d.q)
	}
	d.text.SetText("zzz-nessun-risultato")
	d.apply()
	if d.page.Total != 0 || !strings.Contains(d.info.Text, "Nessun documento") {
		t.Fatalf("nessun risultato: %q", d.info.Text)
	}
	d.reset()

	// ordinamento
	d.sorter.clicked(1) // Citazioni: era decrescente, diventa crescente
	if d.q.Sort != "cited" || d.page.Docs[0].CitedBy > d.page.Docs[1].CitedBy {
		t.Fatalf("ordinamento crescente non applicato: %q", d.q.Sort)
	}

	// dettaglio con selezione
	d.table.Select(widget.TableCellID{Row: 1, Col: 0})
	if d.bDetail.Disabled() {
		t.Fatal("«Dettagli» disabilitato con una riga selezionata")
	}
	test.Tap(d.bDetail)
	m := r.lastModal()
	var found bool
	for _, o := range objs(m.W.Content()) {
		if l, ok := o.(*widget.Label); ok && l.Selectable && strings.Contains(l.Text, "EID "+d.page.Docs[1].EID) && strings.Contains(l.Text, "Non ancora arricchito") {
			found = true
		}
	}
	if !found {
		t.Fatal("dettaglio senza testo selezionabile o senza avviso di documento non arricchito")
	}
	r.press(m.W, fyne.KeyEscape)
	if len(r.a.modals) != 0 {
		t.Fatal("Esc non ha chiuso il dettaglio")
	}
}

func TestStaleDocsResponseIgnored(t *testing.T) {
	r := newRig(t, 6)
	r.a.docs.busy.Store(5)
	// una risposta con generazione vecchia non deve sovrascrivere la tabella
	r.a.docs.page = &service.DocPage{Total: 1, Docs: nil}
	gen := r.a.docs.busy.Add(1)
	_ = gen
	r.a.docs.reload() // genera gen+1 e applica solo la sua risposta
	if r.a.docs.page.Total != 0 {
		t.Fatalf("pagina non aggiornata: %+v", r.a.docs.page)
	}
}

func TestSearchTab(t *testing.T) {
	r := newRig(t, 30)
	s := r.a.search
	r.selectTab(2)
	s.run(false) // query vuota
	if len(r.a.modals) != 1 {
		t.Fatal("errore atteso per query vuota")
	}
	r.press(r.lastModal().W, fyne.KeyReturn)
	s.query.SetText("TITLE(x)")
	s.limit.SetText("abc")
	s.run(false)
	if len(r.a.modals) != 1 {
		t.Fatal("errore atteso per limite non numerico")
	}
	r.press(r.lastModal().W, fyne.KeyReturn)
	s.limit.SetText("7")
	s.run(false)
	if s.res == nil || s.res.Total != 30 || len(s.res.Docs) != 7 || !strings.Contains(s.info.Text, "30 risultati totali") {
		t.Fatalf("ricerca: %+v %q", s.res, s.info.Text)
	}
	s.run(true)
	if !strings.Contains(s.info.Text, "30 risultati totali.") || s.busy {
		t.Fatalf("conteggio: %q busy=%v", s.info.Text, s.busy)
	}
	s.estimate()
	if !strings.Contains(s.info.Text, "chiamate") {
		t.Fatalf("stima: %q", s.info.Text)
	}
	// crea job dalla query: il form arriva precompilato
	test.Tap(s.bJob)
	m := r.lastModal()
	var q string
	for _, e := range r.entries(m.W) {
		if e.MultiLine {
			q = e.Text
		}
	}
	if q != "TITLE(x)" {
		t.Fatalf("query non propagata: %q", q)
	}
	// la selezione di una riga apre il dettaglio (da dati di ricerca)
	m.Hide()
	s.table.Select(widget.TableCellID{Row: 0, Col: 0})
	if len(r.a.modals) != 1 {
		t.Fatal("dettaglio non aperto")
	}
}

func TestExportAndOverwriteConfirm(t *testing.T) {
	r := newRig(t, 8)
	id, _ := r.svc.NewJob(context.Background(), service.NewJobReq{Query: "TITLE(x)"})
	r.svc.StartTask(context.Background(), service.TaskReq{Kind: service.TaskJobRun, JobID: id})
	r.waitTasks()
	out := filepath.Join(r.dir, "out", "dati.csv")
	r.a.exportDialog(nil)
	m := r.lastModal()
	// il formato predefinito è jsonl: sceglilo csv e imposta il percorso
	for _, o := range objs(m.W.Content()) {
		if s, ok := o.(*widget.Select); ok && s.Selected == "jsonl" {
			s.SetSelected("csv")
		}
	}
	for _, e := range r.entries(m.W) {
		e.SetText(out)
	}
	r.tap(m.W, "Esporta")
	b, err := os.ReadFile(out)
	if err != nil || !strings.Contains(string(b), "Titolo 1") {
		t.Fatalf("esportazione: %v %q", err, b)
	}
	if st, _ := os.Stat(out); st.Mode().Perm() != 0o644 {
		t.Fatalf("permessi %v", st.Mode().Perm())
	}
	// seconda esportazione sullo stesso file: chiede conferma
	os.WriteFile(out, []byte("ORIGINALE"), 0o644)
	r.a.exportDialog(nil)
	m = r.lastModal()
	for _, o := range objs(m.W.Content()) {
		if s, ok := o.(*widget.Select); ok && s.Selected == "jsonl" {
			s.SetSelected("csv")
		}
	}
	for _, e := range r.entries(m.W) {
		e.SetText(out)
	}
	r.tap(m.W, "Esporta")
	cm := r.lastModal()
	if !strings.Contains(cm.W.Title(), "File esistente") {
		t.Fatalf("conferma attesa, finestra %q", cm.W.Title())
	}
	r.press(cm.W, fyne.KeyReturn) // Invio non conferma
	if b, _ := os.ReadFile(out); string(b) != "ORIGINALE" {
		t.Fatal("file sovrascritto senza conferma")
	}
	r.tap(cm.W, "Sovrascrivi")
	if b, _ := os.ReadFile(out); !strings.Contains(string(b), "Titolo 1") {
		t.Fatalf("file non sovrascritto: %q", b)
	}
	// una directory come destinazione → errore, nessuna scrittura
	r.a.saveStream(r.dir, func(w io.Writer) error { return nil })
	if !strings.Contains(r.lastModal().W.Title(), "Errore") {
		t.Fatal("errore atteso per destinazione directory")
	}
	// nessun file temporaneo residuo
	ents, _ := os.ReadDir(filepath.Dir(out))
	if len(ents) != 1 {
		t.Fatalf("file residui: %v", ents)
	}
}

func TestSettingsAndTokensLocal(t *testing.T) {
	r := newRig(t, 1)
	r.a.openSettings()
	m := r.lastModal()
	es := r.entries(m.W)
	// ordine: profilo, apikey, insttoken, base, rps, email
	es[0].SetText("cnr")
	es[1].SetText("CHIAVE")
	es[2].SetText("TOK")
	es[4].SetText("50") // oltre il limite Elsevier
	r.tap(m.W, "Salva")
	if !strings.Contains(r.lastModal().W.Title(), "Errore") {
		t.Fatal("rps oltre il limite accettato")
	}
	r.press(r.lastModal().W, fyne.KeyReturn)
	es[4].SetText("5")
	r.tap(m.W, "Salva")
	c, err := config.Load()
	if err != nil || c.Profiles["cnr"].APIKey != "CHIAVE" || c.Profiles["cnr"].RPS != 5 || c.DefaultProfile != "cnr" {
		t.Fatalf("config salvata male: %+v %v", c, err)
	}
	// applicate subito: il servizio usa il nuovo client
	if cl, _ := r.svc.Client, 0; cl == nil || cl.APIKey != "CHIAVE" || cl.InstToken != "TOK" {
		t.Fatalf("impostazioni non applicate senza riavvio: %+v", cl)
	}
	if !strings.Contains(r.a.bar.Text, "applicate") {
		t.Fatalf("barra di stato: %q", r.a.bar.Text)
	}
	if st, _ := os.Stat(config.Path()); st.Mode().Perm() != 0o600 {
		t.Fatalf("permessi %v", st.Mode().Perm())
	}
	for len(r.a.modals) > 0 {
		r.a.modals[0].Hide()
	}

	// token: creazione (valore mostrato una volta), duplicato, revoca con conferma
	r.a.openTokens()
	tm := r.lastModal()
	es = r.entries(tm.W)
	es[0].SetText("frontend")
	r.tap(tm.W, "Crea token")
	var shown string
	for _, e := range r.entries(tm.W) {
		if strings.HasPrefix(e.Text, "se_") {
			shown = e.Text
		}
	}
	if shown == "" {
		t.Fatal("token non mostrato")
	}
	raw, _ := os.ReadFile(c.TokensPath())
	if strings.Contains(string(raw), shown) {
		t.Fatal("token in chiaro nel file")
	}
	es[0].SetText("frontend")
	r.tap(tm.W, "Crea token")
	if !strings.Contains(r.lastModal().W.Title(), "Errore") {
		t.Fatal("nome duplicato accettato")
	}
	r.press(r.lastModal().W, fyne.KeyReturn)
	for _, o := range objs(tm.W.Content()) {
		if tb, ok := o.(*widget.Table); ok {
			tb.Select(widget.TableCellID{Row: 0, Col: 0})
		}
	}
	r.tap(tm.W, "Revoca selezionato")
	r.press(r.lastModal().W, fyne.KeyReturn) // Invio non conferma
	ts := &api.TokenStore{Path: c.TokensPath()}
	if n := ts.Count(); n != 1 {
		t.Fatalf("token revocato senza conferma: %d", n)
	}
	r.tap(r.lastModal().W, "Revoca")
	if n := ts.Count(); n != 0 {
		t.Fatalf("token non revocato: %d", n)
	}
}

func TestRemoteModeHidesLocalAdmin(t *testing.T) {
	r := newRig(t, 1)
	r.a.Op = &boot.Opened{Backend: r.svc, Remote: "https://x", Close: func() {}}
	r.a.openSettings()
	if !strings.Contains(r.lastModal().W.Title(), "Impostazioni") || len(r.entries(r.lastModal().W)) != 0 {
		t.Fatal("in modalità remota le impostazioni non devono essere modificabili")
	}
	r.a.openTokens()
	if len(r.a.modals) != 2 {
		t.Fatal("messaggio atteso per i token in modalità remota")
	}
}

func TestErrorWithoutAPIKeyIsReadable(t *testing.T) {
	r := newRig(t, 1)
	r.a.B = service.New(r.svc.Store, nil, nil, r.dir)
	r.selectTab(2)
	r.a.search.query.SetText("TITLE(x)")
	r.a.search.run(false)
	m := r.lastModal()
	var txt string
	for _, o := range objs(m.W.Content()) {
		if l, ok := o.(*widget.Label); ok {
			txt += l.Text
		}
	}
	if !strings.Contains(strings.ToLower(txt), "api key") && !strings.Contains(strings.ToLower(txt), "client") {
		t.Fatalf("messaggio d'errore poco chiaro: %q", txt)
	}
	if r.a.search.busy {
		t.Fatal("la ricerca è rimasta bloccata dopo l'errore")
	}
}

func TestFetchDialogValidation(t *testing.T) {
	r := newRig(t, 4)
	r.a.fetchDialog(nil)
	m := r.lastModal()
	var checks []*widget.Check
	for _, o := range objs(m.W.Content()) {
		if c, ok := o.(*widget.Check); ok && (c.Text == "PDF" || c.Text == "XML") {
			checks = append(checks, c)
		}
	}
	if len(checks) != 2 {
		t.Fatalf("caselle formato: %d", len(checks))
	}
	checks[0].SetChecked(false) // nessun formato
	r.tap(m.W, "Avvia")
	if x, _ := r.svc.Tasks(context.Background()); len(x) != 0 {
		t.Fatal("task avviato senza formato")
	}
	if !strings.Contains(r.lastModal().W.Title(), "Errore") {
		t.Fatal("errore atteso")
	}
	r.press(r.lastModal().W, fyne.KeyReturn)
	checks[0].SetChecked(true)
	for _, o := range objs(m.W.Content()) {
		if c, ok := o.(*widget.Check); ok && strings.HasPrefix(c.Text, "Elsevier") || ok && strings.HasPrefix(c.Text, "Open access") {
			c.SetChecked(false)
		}
	}
	r.tap(m.W, "Avvia")
	if x, _ := r.svc.Tasks(context.Background()); len(x) != 0 {
		t.Fatal("task avviato senza fonti")
	}
}

func TestFilteredJobDeletedResetsFilter(t *testing.T) {
	r := newRig(t, 6)
	id, _ := r.svc.NewJob(context.Background(), service.NewJobReq{Query: "TITLE(x)"})
	r.svc.StartTask(context.Background(), service.TaskReq{Kind: service.TaskJobRun, JobID: id})
	r.waitTasks()
	r.selectTab(1)
	r.a.jobs.refresh()
	r.a.docs.reload()
	for _, o := range r.a.docs.jobSel.Options {
		if strings.HasPrefix(o, "1 —") {
			r.a.docs.jobSel.SetSelected(o)
		}
	}
	r.a.docs.apply()
	if r.a.docs.q.JobID != id || r.a.docs.page.Total != 6 {
		t.Fatalf("filtro per job: %+v", r.a.docs.q)
	}
	r.svc.DeleteJob(context.Background(), id)
	r.a.jobs.refresh()
	r.a.docs.reload()
	if r.a.docs.q.JobID != 0 || r.a.docs.page.Total != 6 || r.a.docs.jobSel.Selected != "Tutti i job" {
		t.Fatalf("filtro non azzerato: %+v sel=%q", r.a.docs.q, r.a.docs.jobSel.Selected)
	}
}

func TestJobOutputDirGUI(t *testing.T) {
	r := newRig(t, 4)
	out := filepath.Join(r.dir, "uscita")
	r.tap(r.a.W, "Nuovo job…")
	m := r.lastModal()
	r.wizardQuery(m.W, "TITLE(x)", "")
	for i := 0; i < 3; i++ {
		r.tap(m.W, "Avanti")
	}
	var dir *widget.Entry
	for _, e := range r.entries(m.W) {
		if strings.HasPrefix(e.PlaceHolder, "vuota = predefinita") {
			dir = e
		}
	}
	if dir == nil {
		t.Fatal("campo cartella non trovato nel passo Output")
	}
	dir.SetText("relativa") // in locale va rifiutata
	r.tap(m.W, "Avanti")
	r.check(m.W, "Avvia subito l'estrazione").SetChecked(false)
	r.tap(m.W, "Crea")
	if !strings.Contains(r.lastModal().W.Title(), "Errore") {
		t.Fatal("cartella relativa accettata")
	}
	r.press(r.lastModal().W, fyne.KeyReturn)
	dir.SetText(out)
	r.tap(m.W, "Crea")
	r.a.jobs.refresh()
	if len(r.a.jobs.jobs) != 1 || r.a.jobs.jobs[0].OutputDir != out {
		t.Fatalf("job: %+v", r.a.jobs.jobs)
	}
	r.a.jobs.table.Select(widget.TableCellID{Row: 0, Col: 0})
	if !strings.Contains(r.a.jobs.detail.Text, out) {
		t.Fatalf("cartella non mostrata nel dettaglio: %q", r.a.jobs.detail.Text)
	}
	// cambio dalla scheda Job
	out2 := filepath.Join(r.dir, "uscita2")
	r.tap(r.a.W, "Cartella di output…")
	dm := r.lastModal()
	r.entries(dm.W)[0].SetText(out2)
	r.tap(dm.W, "Imposta")
	r.a.jobs.refresh()
	if r.a.jobs.jobs[0].OutputDir != out2 {
		t.Fatalf("cambio cartella: %q", r.a.jobs.jobs[0].OutputDir)
	}
}

func TestSelftestFromGUI(t *testing.T) {
	r := newRig(t, 10)
	r.mock.SearchLimit, r.mock.AbsLimit = 1000, 1000
	r.a.runSelftest()
	m := r.lastModal()
	var txt string
	for _, o := range objs(m.W.Content()) {
		if l, ok := o.(*widget.Label); ok {
			txt += l.Text
		}
	}
	if !strings.Contains(txt, "OK — Scopus Search") || !strings.Contains(txt, "Abstract Retrieval") || strings.Contains(txt, "ERRORE") {
		t.Fatalf("esito della verifica: %q", txt)
	}
	if !strings.Contains(r.a.bar.Text, "Verifica completata") {
		t.Fatalf("barra: %q", r.a.bar.Text)
	}
}

func TestJobExportDialogGUI(t *testing.T) {
	r := newRig(t, 4)
	out := filepath.Join(r.dir, "esportazioni")
	id, _ := r.svc.NewJob(context.Background(), service.NewJobReq{Query: "TITLE(x)", OutputDir: out})
	r.svc.StartTask(context.Background(), service.TaskReq{Kind: service.TaskJobRun, JobID: id})
	r.waitTasks()
	r.a.jobs.refresh()
	r.a.jobs.table.Select(widget.TableCellID{Row: 0, Col: 0})
	r.tap(r.a.W, "Esportazione…")
	m := r.lastModal()
	var g *widget.CheckGroup
	for _, o := range objs(m.W.Content()) {
		if cg, ok := o.(*widget.CheckGroup); ok {
			g = cg
		}
	}
	if g == nil {
		t.Fatal("scelta dei formati assente")
	}
	g.SetSelected([]string{"xlsx", "bibtex"})
	r.tap(m.W, "Salva ed esporta ora")
	ents, _ := os.ReadDir(out)
	if len(ents) != 2 {
		t.Fatalf("file esportati: %v", ents)
	}
	j, _ := r.svc.Job(context.Background(), id)
	if strings.Join(j.Job.ExportFormats, ",") != "xlsx,bibtex" {
		t.Fatalf("formati salvati: %v", j.Job.ExportFormats)
	}
	if !strings.Contains(r.lastModal().W.Title(), "Esportazione") {
		t.Fatal("esito non mostrato")
	}
}
