package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/widget"

	"github.com/guidocauli/scopuseye/internal/service"
)

// tapHeader fa clic al centro dell'intestazione h, come farebbe il mouse.
func tapHeader(s *tableSorter, h *headerCell) {
	p := fyne.CurrentApp().Driver().AbsolutePositionForObject(h)
	s.ov.Tapped(&fyne.PointEvent{AbsolutePosition: p.Add(fyne.NewPos(h.Size().Width/2, 5))})
}

// dragEdge trascina il bordo destro dell'intestazione h di dx in due passi.
func dragEdge(s *tableSorter, h *headerCell, dx float32) {
	p := fyne.CurrentApp().Driver().AbsolutePositionForObject(h).Add(fyne.NewPos(h.Size().Width-3, 5))
	half := dx / 2
	s.ov.Dragged(&fyne.DragEvent{PointEvent: fyne.PointEvent{AbsolutePosition: p.Add(fyne.NewPos(half, 0))}, Dragged: fyne.Delta{DX: half}})
	s.ov.Dragged(&fyne.DragEvent{PointEvent: fyne.PointEvent{AbsolutePosition: p.Add(fyne.NewPos(dx, 0))}, Dragged: fyne.Delta{DX: dx - half}})
	s.ov.DragEnd()
}

// headers restituisce le intestazioni mostrate da una tabella.
func (r *rig) headers(t *widget.Table) map[string]*headerCell {
	var s *tableSorter
	for _, x := range []*tableSorter{r.a.jobs.jsort, r.a.jobs.psort, r.a.docs.sorter, r.a.search.sort, r.a.status.sort} {
		if x != nil && x.t == t {
			s = x
		}
	}
	d := fyne.CurrentApp().Driver()
	tp := d.AbsolutePositionForObject(t)
	out := map[string]*headerCell{}
	for _, h := range s.cells {
		if h.col >= 0 && h.Visible() && d.AbsolutePositionForObject(h).Y == tp.Y {
			out[strings.TrimRight(h.label.Text, " ▲▼")] = h
		}
	}
	return out
}

func TestTableSortAndResize(t *testing.T) {
	r := newRig(t, 3)
	ctx := context.Background()
	for _, n := range []string{"bravo", "alfa", "charlie"} {
		r.svc.NewJob(ctx, service.NewJobReq{Name: n, Query: "TITLE(" + n + ")"})
	}
	r.selectTab(0)
	r.a.RefreshAll()
	jt := r.a.jobs
	jt.table.Select(widget.TableCellID{Row: 1, Col: 0}) // alfa
	if jt.selectedJob().Name != "alfa" {
		t.Fatal("selezione iniziale")
	}
	hs := r.headers(jt.table)
	h := hs["Nome / query"]
	if h == nil {
		t.Fatalf("intestazioni: %v", hs)
	}
	tapHeader(jt.jsort, h)
	if jt.jsort.Key != "name" || jt.jobs[0].Name != "alfa" || jt.jobs[2].Name != "charlie" {
		t.Fatalf("ordine per nome: %v", jt.jobs)
	}
	if !strings.HasSuffix(h.label.Text, "▲") {
		t.Fatalf("indicatore: %q", h.label.Text)
	}
	if jt.selectedJob().Name != "alfa" || jt.sel != 0 {
		t.Fatalf("la selezione deve seguire il job: sel %d", jt.sel)
	}
	tapHeader(jt.jsort, h) // verso opposto
	if !jt.jsort.Desc || jt.jobs[0].Name != "charlie" || jt.sel != 2 {
		t.Fatalf("verso opposto: %v sel %d", jt.jobs, jt.sel)
	}
	// l'aggiornamento periodico mantiene l'ordine
	jt.refresh()
	if jt.jobs[0].Name != "charlie" {
		t.Fatal("ordine perso dopo l'aggiornamento")
	}
	// ordinamento ricordato nelle preferenze
	if v := r.a.FA.Preferences().String("table.jobs.sort"); v != "-name" {
		t.Fatalf("preferenza d'ordinamento: %q", v)
	}

	// ridimensionamento: trascinando il bordo destro cambia la larghezza
	w0 := jt.jsort.widths[4]
	dragEdge(jt.jsort, h, 80)
	if jt.jsort.widths[4] != w0+80 {
		t.Fatalf("larghezza %v, attesa %v", jt.jsort.widths[4], w0+80)
	}
	if v := r.a.FA.Preferences().Float("table.jobs.w4"); float32(v) != w0+80 {
		t.Fatalf("larghezza non ricordata: %v", v)
	}
	dragEdge(jt.jsort, h, -5000)
	if jt.jsort.widths[4] != minColW {
		t.Fatalf("larghezza minima: %v", jt.jsort.widths[4])
	}
	// un trascinamento che non parte dal bordo non cambia nulla
	w1 := jt.jsort.widths[0]
	hs = r.headers(jt.table)
	p := fyne.CurrentApp().Driver().AbsolutePositionForObject(hs["ID"]).Add(fyne.NewPos(5, 5))
	jt.jsort.ov.Dragged(&fyne.DragEvent{PointEvent: fyne.PointEvent{AbsolutePosition: p.Add(fyne.NewPos(40, 0))}, Dragged: fyne.Delta{DX: 40}})
	jt.jsort.ov.DragEnd()
	if jt.jsort.widths[0] != w1 {
		t.Fatal("trascinamento lontano dal bordo ha ridimensionato")
	}
	// un clic sul bordo non ordina; il cursore lo segnala
	key, desc := jt.jsort.Key, jt.jsort.Desc
	hs = r.headers(jt.table)
	h = hs["Stato"]
	edge := fyne.CurrentApp().Driver().AbsolutePositionForObject(h).Add(fyne.NewPos(h.Size().Width-2, 5))
	jt.jsort.ov.Tapped(&fyne.PointEvent{AbsolutePosition: edge})
	if jt.jsort.Key != key || jt.jsort.Desc != desc {
		t.Fatal("un clic sul bordo ha cambiato l'ordinamento")
	}
	jt.jsort.ov.MouseMoved(&desktop.MouseEvent{PointEvent: fyne.PointEvent{AbsolutePosition: edge}})
	if jt.jsort.ov.Cursor() != desktop.HResizeCursor {
		t.Fatal("cursore di ridimensionamento assente sul bordo")
	}
	jt.jsort.ov.MouseMoved(&desktop.MouseEvent{PointEvent: fyne.PointEvent{AbsolutePosition: edge.Subtract(fyne.NewPos(30, 0))}})
	if jt.jsort.ov.Cursor() != desktop.PointerCursor {
		t.Fatal("cursore a mano assente sull'intestazione")
	}
	// una nuova finestra riprende larghezze e ordinamento salvati
	s2 := r.a.newTableSorter("jobs", widget.NewTable(nil, nil, nil), jobCols, "id", false)
	if s2.Key != "name" || !s2.Desc {
		t.Fatalf("ordinamento non ripreso: %+v", s2)
	}
}

func TestDocsSortByHeader(t *testing.T) {
	r := newRig(t, 30)
	ctx := context.Background()
	id, _ := r.svc.NewJob(ctx, service.NewJobReq{Query: "TITLE(x)"})
	ti, _ := r.svc.StartTask(ctx, service.TaskReq{Kind: service.TaskJobRun, JobID: id})
	for {
		if x, _ := r.svc.Task(ctx, ti.ID); x.Status != service.TaskRunning {
			break
		}
	}
	r.selectTab(1)
	d := r.a.docs
	d.apply()
	hs := r.headers(d.table)
	tapHeader(d.sorter, hs["Anno"])
	if d.q.Sort != "-year" {
		t.Fatalf("ordine: %q", d.q.Sort)
	}
	ds := d.page.Docs
	if ds[0].Year < ds[len(ds)-1].Year {
		t.Fatal("documenti non ordinati per anno")
	}
	hs = r.headers(d.table)
	tapHeader(d.sorter, hs["Primo autore"])
	if d.q.Sort != "creator" {
		t.Fatalf("ordine: %q", d.q.Sort)
	}
	// i filtri applicati mantengono l'ordinamento scelto
	d.apply()
	if d.q.Sort != "creator" {
		t.Fatalf("ordinamento perso applicando i filtri: %q", d.q.Sort)
	}
}

func TestDirPickerLocal(t *testing.T) {
	r := newRig(t, 2)
	base := filepath.Join(r.dir, "dati")
	os.MkdirAll(filepath.Join(base, "progetti", "pan"), 0o755)
	got := ""
	r.a.chooseDir(nil, true, filepath.Join(base, "non-esiste-ancora"), func(p string) { got = p })
	m := r.lastModal()
	// cartella iniziale inesistente: si parte dalla home
	where := r.entries(m.W)[0]
	if where.Text != r.dir {
		t.Fatalf("partenza: %q", where.Text)
	}
	where.SetText(base)
	where.OnSubmitted(base)
	var list *widget.List
	for _, o := range objs(m.W.Content()) {
		if l, ok := o.(*widget.List); ok {
			list = l
		}
	}
	list.Select(0) // progetti
	if where.Text != filepath.Join(base, "progetti") {
		t.Fatalf("apertura: %q", where.Text)
	}
	r.tap(m.W, "Su")
	if where.Text != base {
		t.Fatalf("su: %q", where.Text)
	}
	list.Select(0)
	list.Select(0) // pan
	r.tap(m.W, "Usa questa cartella")
	if got != filepath.Join(base, "progetti", "pan") {
		t.Fatalf("scelta: %q", got)
	}
	// nuova sottocartella
	r.a.chooseDir(nil, false, base, func(p string) { got = p })
	m = r.lastModal()
	r.tap(m.W, "Nuova cartella…")
	nm := r.lastModal()
	r.entries(nm.W)[0].SetText("../fuga")
	r.tap(nm.W, "Usa la nuova cartella")
	if !strings.Contains(r.lastModal().W.Title(), "Errore") {
		t.Fatal("nome non valido accettato")
	}
	r.press(r.lastModal().W, fyne.KeyReturn)
	r.entries(nm.W)[0].SetText("risultati")
	r.tap(nm.W, "Usa la nuova cartella")
	if got != filepath.Join(base, "risultati") || len(r.a.modals) != 0 {
		t.Fatalf("nuova cartella: %q, finestre aperte %d", got, len(r.a.modals))
	}
}

func TestDirPickerServer(t *testing.T) {
	r := newRig(t, 2)
	root := filepath.Join(r.dir, "radice")
	os.MkdirAll(filepath.Join(root, "gruppo", "a"), 0o755)
	r.svc.OutputRoot = root
	r.a.Op.Remote = "http://server.example" // percorsi relativi come con un server remoto
	got := "x"
	r.a.chooseDir(nil, true, "", func(p string) { got = p })
	m := r.lastModal()
	if !strings.Contains(m.W.Title(), "server") {
		t.Fatalf("titolo: %q", m.W.Title())
	}
	r.button(m.W, "Radice")
	if !r.button(m.W, "Su").Disabled() {
		t.Fatal("alla radice non si sale")
	}
	for _, o := range objs(m.W.Content()) {
		if l, ok := o.(*widget.List); ok {
			l.Select(0)
		}
	}
	r.tap(m.W, "Usa questa cartella")
	if got != "gruppo" {
		t.Fatalf("scelta relativa: %q", got)
	}
	for _, e := range r.entries(r.a.W) {
		if strings.Contains(e.Text, root) {
			t.Fatal("percorso del server mostrato")
		}
	}
}

func TestWizardEditDuplicateRerun(t *testing.T) {
	r := newRig(t, 6)
	ctx := context.Background()
	id, _ := r.svc.NewJob(ctx, service.NewJobReq{Name: "orig", Query: "TITLE(x)", ExportFormats: []string{"csv"}})
	ti, _ := r.svc.StartTask(ctx, service.TaskReq{Kind: service.TaskJobRun, JobID: id})
	for {
		if x, _ := r.svc.Task(ctx, ti.ID); x.Status != service.TaskRunning {
			break
		}
	}
	r.selectTab(0)
	r.a.RefreshAll()
	r.a.jobs.table.Select(widget.TableCellID{Row: 0, Col: 0})

	// modifica del solo nome: nessuna ripartenza
	r.tap(r.a.W, "Modifica…")
	m := r.lastModal()
	if !strings.Contains(m.W.Title(), "Modifica il job") {
		t.Fatalf("titolo: %q", m.W.Title())
	}
	r.wizardQuery(m.W, "TITLE(x)", "rinominato")
	for i := 0; i < 4; i++ {
		r.tap(m.W, "Avanti")
	}
	if r.check(m.W, "Esegui di nuovo dall'inizio dopo il salvataggio").Checked {
		t.Fatal("in modifica la riesecuzione non deve essere attiva di default")
	}
	r.tap(m.W, "Salva")
	j, _ := r.svc.Store.GetJob(id)
	if j.Name != "rinominato" || j.Status != "done" || j.Fetched != 6 {
		t.Fatalf("modifica del nome: %+v", j)
	}

	// cambio di query: avviso; Invio non conferma, serve il clic
	r.tap(r.a.W, "Modifica…")
	m = r.lastModal()
	r.wizardQuery(m.W, "TITLE(y)", "rinominato")
	for i := 0; i < 4; i++ {
		r.tap(m.W, "Avanti")
	}
	warned := false
	for _, o := range objs(m.W.Content()) {
		if l, ok := o.(*widget.Label); ok && strings.Contains(l.Text, "ricomincia da zero") && l.Visible() {
			warned = true
		}
	}
	if !warned {
		t.Fatal("manca l'avviso di ripartenza")
	}
	r.press(m.W, fyne.KeyReturn)
	if j, _ := r.svc.Store.GetJob(id); j.Query != "TITLE(x)" {
		t.Fatal("Invio ha confermato una modifica che ricomincia l'estrazione")
	}
	r.tap(m.W, "Salva")
	if j, _ := r.svc.Store.GetJob(id); j.Query != "TITLE(y)" || j.Status != "pending" {
		t.Fatalf("cambio di query: %+v", j)
	}

	// duplica
	r.a.RefreshAll()
	r.a.jobs.table.Select(widget.TableCellID{Row: 0, Col: 0})
	r.tap(r.a.W, "Duplica…")
	m = r.lastModal()
	for _, e := range r.entries(m.W) {
		if strings.HasPrefix(e.PlaceHolder, "facoltativo") && e.Text != "rinominato (copia)" {
			t.Fatalf("nome della copia: %q", e.Text)
		}
	}
	for i := 0; i < 4; i++ {
		r.tap(m.W, "Avanti")
	}
	r.check(m.W, "Avvia subito l'estrazione").SetChecked(false)
	r.tap(m.W, "Crea la copia")
	jobs, _ := r.svc.Jobs(ctx)
	if len(jobs) != 2 || jobs[1].Name != "rinominato (copia)" || jobs[1].Query != "TITLE(y)" || strings.Join(jobs[1].ExportFormats, ",") != "csv" {
		t.Fatalf("copia: %+v", jobs)
	}

	// riesegui: conferma, poi job completato
	r.a.RefreshAll()
	r.a.jobs.selID = id
	r.a.jobs.refresh()
	r.tap(r.a.W, "Riesegui…")
	cm := r.lastModal()
	r.press(cm.W, fyne.KeyReturn)
	if ts, _ := r.svc.Tasks(ctx); len(ts) != 1 {
		t.Fatal("Invio ha confermato la riesecuzione")
	}
	r.tap(cm.W, "Riesegui")
	r.waitTasks()
	if j, _ := r.svc.Store.GetJob(id); j.Status != "done" || j.Fetched == 0 {
		t.Fatalf("riesecuzione: %+v", j)
	}
}
