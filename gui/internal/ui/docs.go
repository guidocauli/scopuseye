package ui

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/guidocauli/scopuseye/internal/export"
	"github.com/guidocauli/scopuseye/internal/model"
	"github.com/guidocauli/scopuseye/internal/service"
	"github.com/guidocauli/scopuseye/internal/store"
)

const docPageSize = 200

type docsTab struct {
	a    *App
	q    store.DocQuery
	page *service.DocPage
	sel  int
	busy atomic.Int64

	text, from, to, minc *widget.Entry
	enr, pdf, sortSel    *widget.Select
	jobSel               *widget.Select
	table                *widget.Table
	info                 *widget.Label
	bPrev, bNext         *widget.Button
	bDetail              *widget.Button
	jobIDs               []int64
}

func newDocsTab(a *App) *docsTab {
	return &docsTab{a: a, sel: -1, q: store.DocQuery{Sort: "-cited", Limit: docPageSize}}
}

var docCols = []string{"Anno", "Citazioni", "Primo autore", "Titolo", "Fonte", "Stato"}

var sortOpts = []struct{ label, key string }{
	{"Più citati", "-cited"}, {"Meno citati", "cited"}, {"Più recenti", "-year"}, {"Meno recenti", "year"}, {"Titolo", "title"},
}

func triOpts() []string { return []string{"Tutti", "Sì", "No"} }

func tri(s string) string {
	switch s {
	case "Sì":
		return "yes"
	case "No":
		return "no"
	}
	return ""
}

func (t *docsTab) content() fyne.CanvasObject {
	t.text = widget.NewEntry()
	t.text.SetPlaceHolder("Cerca in titolo, autore, fonte, DOI, abstract")
	t.text.OnSubmitted = func(string) { t.apply() }
	t.from, t.to, t.minc = widget.NewEntry(), widget.NewEntry(), widget.NewEntry()
	t.from.SetPlaceHolder("dal")
	t.to.SetPlaceHolder("al")
	t.minc.SetPlaceHolder("citaz. ≥")
	t.enr = widget.NewSelect(triOpts(), nil)
	t.pdf = widget.NewSelect(triOpts(), nil)
	t.enr.SetSelected("Tutti")
	t.pdf.SetSelected("Tutti")
	var labels []string
	for _, s := range sortOpts {
		labels = append(labels, s.label)
	}
	t.sortSel = widget.NewSelect(labels, nil)
	t.sortSel.SetSelected(labels[0])
	t.jobSel = widget.NewSelect([]string{"Tutti i job"}, nil)
	t.jobSel.SetSelected("Tutti i job")

	t.table = widget.NewTableWithHeaders(
		func() (int, int) {
			if t.page == nil {
				return 0, len(docCols)
			}
			return len(t.page.Docs), len(docCols)
		},
		func() fyne.CanvasObject { l := widget.NewLabel(""); l.Truncation = fyne.TextTruncateEllipsis; return l },
		func(id widget.TableCellID, o fyne.CanvasObject) {
			l := o.(*widget.Label)
			if t.page == nil || id.Row >= len(t.page.Docs) {
				l.SetText("")
				return
			}
			d := t.page.Docs[id.Row]
			switch id.Col {
			case 0:
				l.SetText(strconv.Itoa(d.Year))
			case 1:
				l.SetText(strconv.Itoa(d.CitedBy))
			case 2:
				l.SetText(d.Creator)
			case 3:
				l.SetText(d.Title)
			case 4:
				l.SetText(d.Source)
			case 5:
				l.SetText(docState(d))
			}
		})
	t.table.CreateHeader = func() fyne.CanvasObject { return widget.NewLabel("") }
	t.table.UpdateHeader = func(id widget.TableCellID, o fyne.CanvasObject) {
		l := o.(*widget.Label)
		if id.Row < 0 && id.Col >= 0 && id.Col < len(docCols) {
			l.SetText(docCols[id.Col])
		} else {
			l.SetText("")
		}
	}
	for i, w := range []float32{60, 90, 150, 380, 200, 100} {
		t.table.SetColumnWidth(i, w)
	}
	t.table.OnSelected = func(id widget.TableCellID) {
		t.sel = id.Row
		t.bDetail.Enable()
	}

	t.info = widget.NewLabel("")
	t.bPrev = widget.NewButtonWithIcon("", theme.NavigateBackIcon(), func() { t.move(-1) })
	t.bNext = widget.NewButtonWithIcon("", theme.NavigateNextIcon(), func() { t.move(1) })
	t.bPrev.Disable()
	t.bNext.Disable()
	t.bDetail = widget.NewButton("Dettagli…", t.openDetail)
	t.bDetail.Disable()
	bApply := widget.NewButton("Applica", t.apply)
	bApply.Importance = widget.HighImportance
	bReset := widget.NewButton("Azzera filtri", t.reset)
	bExport := widget.NewButton("Esporta…", func() { t.a.exportDialog(t.currentJob()) })

	filters := container.NewVBox(
		container.NewBorder(nil, nil, nil, container.NewHBox(bApply, bReset), t.text),
		container.NewHScroll(container.NewHBox(widget.NewLabel("Job"), t.jobSel, widget.NewLabel("Anni"), fixedW(t.from, 80), fixedW(t.to, 80), fixedW(t.minc, 100),
			widget.NewLabel("Arricchiti"), t.enr, widget.NewLabel("PDF"), t.pdf, widget.NewLabel("Ordine"), t.sortSel)),
	)
	foot := container.NewBorder(nil, nil, container.NewHBox(t.bPrev, t.bNext), container.NewHBox(t.bDetail, bExport), t.info)
	return container.NewBorder(filters, foot, nil, nil, t.table)
}

func fixedW(o fyne.CanvasObject, w float32) fyne.CanvasObject {
	return container.New(&fixedWidth{w: w}, o)
}

type fixedWidth struct{ w float32 }

func (f *fixedWidth) MinSize(objs []fyne.CanvasObject) fyne.Size {
	h := float32(0)
	for _, o := range objs {
		h = max(h, o.MinSize().Height)
	}
	return fyne.NewSize(f.w, h)
}
func (f *fixedWidth) Layout(objs []fyne.CanvasObject, s fyne.Size) {
	for _, o := range objs {
		o.Resize(s)
		o.Move(fyne.NewPos(0, 0))
	}
}

func docState(d model.Document) string {
	switch d.Enriched {
	case 1:
		return "completo"
	case 2:
		return "non disp."
	}
	return "base"
}

func (t *docsTab) currentJob() *store.Job {
	if t.q.JobID == 0 {
		return nil
	}
	for i := range t.a.jobs.jobs {
		if t.a.jobs.jobs[i].ID == t.q.JobID {
			return &t.a.jobs.jobs[i]
		}
	}
	return nil
}

func (t *docsTab) syncJobOptions() {
	opts := []string{"Tutti i job"}
	t.jobIDs = []int64{0}
	for _, j := range t.a.jobs.jobs {
		n := j.Name
		if n == "" {
			n = j.Query
		}
		if len([]rune(n)) > 40 {
			n = string([]rune(n)[:39]) + "…"
		}
		opts = append(opts, fmt.Sprintf("%d — %s", j.ID, n))
		t.jobIDs = append(t.jobIDs, j.ID)
	}
	if t.q.JobID != 0 {
		found := false
		for _, id := range t.jobIDs {
			found = found || id == t.q.JobID
		}
		if !found { // il job filtrato non esiste più: torna a tutti
			t.q.JobID = 0
			t.jobSel.SetSelected("Tutti i job")
		}
	}
	cur := t.jobSel.Selected
	t.jobSel.Options = opts
	t.jobSel.Refresh()
	for i, id := range t.jobIDs {
		if id == t.q.JobID && i < len(opts) {
			cur = opts[i]
		}
	}
	if cur != "" {
		t.jobSel.SetSelected(cur)
	}
}

// readFilters legge i campi; restituisce un errore leggibile se non validi.
func (t *docsTab) readFilters() (store.DocQuery, error) {
	q := store.DocQuery{Limit: docPageSize, Text: strings.TrimSpace(t.text.Text)}
	for _, f := range []struct {
		e    *widget.Entry
		d    *int
		name string
	}{{t.from, &q.YearFrom, "anno iniziale"}, {t.to, &q.YearTo, "anno finale"}, {t.minc, &q.MinCited, "citazioni minime"}} {
		if s := strings.TrimSpace(f.e.Text); s != "" {
			n, err := strconv.Atoi(s)
			if err != nil || n < 0 {
				return q, fmt.Errorf("%s: %q non è un numero valido", f.name, s)
			}
			*f.d = n
		}
	}
	q.Enriched, q.HasPDF = tri(t.enr.Selected), tri(t.pdf.Selected)
	q.Sort = "-cited"
	for _, s := range sortOpts {
		if s.label == t.sortSel.Selected {
			q.Sort = s.key
		}
	}
	for i, o := range t.jobSel.Options {
		if o == t.jobSel.Selected && i < len(t.jobIDs) {
			q.JobID = t.jobIDs[i]
		}
	}
	return q, nil
}

func (t *docsTab) apply() {
	q, err := t.readFilters()
	if err != nil {
		t.a.showError(err)
		return
	}
	t.q = q
	t.sel = -1
	t.bDetail.Disable()
	t.reload()
}

func (t *docsTab) reset() {
	t.text.SetText("")
	t.from.SetText("")
	t.to.SetText("")
	t.minc.SetText("")
	t.enr.SetSelected("Tutti")
	t.pdf.SetSelected("Tutti")
	t.sortSel.SetSelected(sortOpts[0].label)
	t.jobSel.SetSelected("Tutti i job")
	t.apply()
}

func (t *docsTab) move(dir int) {
	if t.page == nil {
		return
	}
	off := t.q.Offset + dir*t.q.Limit
	if off < 0 || off >= t.page.Total {
		return
	}
	t.q.Offset, t.sel = off, -1
	t.bDetail.Disable()
	t.reload()
}

func (t *docsTab) reload() {
	t.syncJobOptions()
	gen := t.busy.Add(1)
	q := t.q
	t.a.bg(func() func() {
		p, err := t.a.B.Docs(context.Background(), q)
		return func() {
			if gen != t.busy.Load() {
				return // superata da una richiesta più recente
			}
			if err != nil {
				t.a.showError(err)
				return
			}
			t.page = p
			t.table.Refresh()
			if len(p.Docs) == 0 {
				t.info.SetText("Nessun documento con questi filtri.")
			} else {
				t.info.SetText(fmt.Sprintf("%d–%d di %d", q.Offset+1, q.Offset+len(p.Docs), p.Total))
			}
			if q.Offset > 0 {
				t.bPrev.Enable()
			} else {
				t.bPrev.Disable()
			}
			if q.Offset+q.Limit < p.Total {
				t.bNext.Enable()
			} else {
				t.bNext.Disable()
			}
			if t.sel >= len(p.Docs) {
				t.sel = -1
				t.bDetail.Disable()
			}
		}
	})
}

func (t *docsTab) openDetail() {
	if t.page == nil || t.sel < 0 || t.sel >= len(t.page.Docs) {
		return
	}
	t.a.docDetail(t.page.Docs[t.sel].EID)
}

// docDetail apre il dettaglio di un documento in una finestra propria.
func (a *App) docDetail(id string) {
	a.bg(func() func() {
		d, err := a.B.Doc(context.Background(), id)
		return func() {
			if err != nil {
				a.showError(err)
				return
			}
			a.showDoc(d)
		}
	})
}

func (a *App) showDoc(d *service.DocDetail) {
	doc := d.Doc
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\n", doc.Title)
	fmt.Fprintf(&b, "%s — %s (%d)\nEID %s   DOI %s   Citato %d volte", doc.Creator, doc.Source, doc.Year, doc.EID, doc.DOI, doc.CitedBy)
	if doc.OpenAccess {
		b.WriteString("   Open access")
	}
	b.WriteString("\n")
	if len(doc.Authors) > 0 {
		var n []string
		for _, x := range doc.Authors {
			n = append(n, x.Name)
		}
		fmt.Fprintf(&b, "\nAutori: %s\n", strings.Join(n, "; "))
	} else if doc.Creator != "" {
		fmt.Fprintf(&b, "\nAutore principale: %s (l'elenco completo arriva con l'arricchimento o con la vista COMPLETE)\n", doc.Creator)
	}
	if len(doc.Affils) > 0 {
		var n []string
		for _, x := range doc.Affils {
			n = append(n, strings.TrimRight(x.Name+", "+x.City+", "+x.Country, ", "))
		}
		fmt.Fprintf(&b, "Affiliazioni: %s\n", strings.Join(n, " | "))
	}
	if len(doc.Keywords) > 0 {
		fmt.Fprintf(&b, "Parole chiave: %s\n", strings.Join(doc.Keywords, "; "))
	}
	switch {
	case doc.Abstract != "":
		fmt.Fprintf(&b, "\nAbstract\n%s\n", doc.Abstract)
	case doc.Enriched == 2:
		b.WriteString("\nAbstract e riferimenti non disponibili su Scopus per questo documento.\n")
	case doc.Enriched == 0:
		b.WriteString("\nNon ancora arricchito: abstract e riferimenti mancano (scheda Job, «Arricchisci»).\n")
	}
	if len(doc.Refs) > 0 {
		fmt.Fprintf(&b, "\nRiferimenti (%d)\n", len(doc.Refs))
		for _, r := range doc.Refs {
			fmt.Fprintf(&b, "[%d] %s\n", r.Idx, strings.TrimSpace(r.Authors+" "+r.Title+" "+r.Source+" "+r.Year))
		}
	}
	e := widget.NewLabel(b.String()) // testo selezionabile e copiabile
	e.Selectable = true
	e.Wrapping = fyne.TextWrapWord
	files := container.NewHBox()
	for _, f := range d.Files {
		f := f
		switch f.Status {
		case "ok":
			files.Add(widget.NewButton("Salva "+strings.ToUpper(f.Fmt)+"…", func() { a.saveFileDialog(doc, f.Fmt) }))
		default:
			files.Add(widget.NewLabel(strings.ToUpper(f.Fmt) + ": " + fileStatusIT(f.Status)))
		}
	}
	var m *modal
	bClose := widget.NewButton("Chiudi", func() { m.Hide() })
	m = a.newModal(nil, "Documento "+doc.EID, container.NewBorder(nil,
		container.NewHBox(files, layout.NewSpacer(), bClose), nil, nil, container.NewVScroll(e)), fyne.NewSize(780, 600))
	m.Show()
}

func fileStatusIT(s string) string {
	switch s {
	case "no_entitlement":
		return "senza diritti di accesso"
	case "not_oa":
		return "non open access"
	case "not_available":
		return "non disponibile"
	case "error":
		return "errore"
	}
	return s
}

func homeDir() string {
	if h, err := os.UserHomeDir(); err == nil {
		return h
	}
	return "."
}

func safeBase(s string) string {
	r := strings.Map(func(c rune) rune {
		if c == '/' || c == '\\' || c == ':' || c < 32 {
			return '_'
		}
		return c
	}, s)
	return strings.Trim(r, ". ")
}

func (a *App) saveFileDialog(doc model.Document, format string) {
	name := safeBase(doc.DOI)
	if name == "" {
		name = doc.EID
	}
	def := filepath.Join(homeDir(), name+"."+format)
	a.askText("Salva "+strings.ToUpper(format), "Percorso del file:", def, "Salva", func(p string) {
		a.saveStream(p, func(w io.Writer) error {
			rc, _, err := a.B.File(context.Background(), doc.EID, format)
			if err != nil {
				return err
			}
			defer rc.Close()
			_, err = io.Copy(w, rc)
			return err
		})
	})
}

// saveStream scrive su path in modo atomico; se esiste chiede conferma.
func (a *App) saveStream(path string, write func(io.Writer) error) {
	path = strings.TrimSpace(path)
	if path == "" {
		a.showError(fmt.Errorf("percorso vuoto"))
		return
	}
	path = expandHome(path)
	do := func() {
		a.bg(func() func() {
			err := atomicWrite(path, write)
			return func() {
				if err != nil {
					a.showError(err)
					return
				}
				a.setStatus("Salvato: " + path)
			}
		})
	}
	if st, err := os.Stat(path); err == nil {
		if st.IsDir() {
			a.showError(fmt.Errorf("%s è una directory", path))
			return
		}
		a.confirm("File esistente", fmt.Sprintf("%s esiste già. Sovrascriverlo?", path), "Sovrascrivi", do)
		return
	}
	do()
}

func expandHome(p string) string {
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(homeDir(), p[2:])
	}
	return p
}

func atomicWrite(path string, write func(io.Writer) error) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".scopuseye-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := write(tmp); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// ---- esportazione ----

func (a *App) exportDialog(j *store.Job) {
	format := widget.NewSelect(export.Formats, nil)
	format.SetSelected("jsonl")
	refs := widget.NewCheck("Includi abstract e riferimenti (jsonl, json, xlsx, csljson)", nil)
	refs.SetChecked(true)
	desc := widget.NewLabel("")
	desc.Wrapping = fyne.TextWrapWord
	scope := widget.NewCheck("Solo il job selezionato nel filtro", nil)
	if j != nil {
		scope.SetChecked(true)
	} else {
		scope.Disable()
	}
	path := widget.NewEntry()
	setDefault := func() {
		ext := export.Ext(format.Selected)
		desc.SetText(export.Describe(format.Selected))
		// export di un job con cartella di output (in locale): lì dentro
		if j != nil && j.OutputDir != "" && a.Op.Remote == "" {
			path.SetText(filepath.Join(j.OutputDir, fmt.Sprintf("job-%d.%s", j.ID, ext)))
			return
		}
		path.SetText(filepath.Join(homeDir(), "scopuseye-export."+ext))
	}
	format.OnChanged = func(string) { setDefault() }
	setDefault()
	var m *modal
	bCancel := widget.NewButton("Annulla", func() { m.Hide() })
	bGo := widget.NewButton("Esporta", func() {
		var id int64
		if scope.Checked && j != nil {
			id = j.ID
		}
		f, r, p := format.Selected, refs.Checked, path.Text
		m.Hide()
		a.saveStream(p, func(w io.Writer) error { return a.B.Export(context.Background(), w, f, id, r) })
	})
	bGo.Importance = widget.HighImportance
	m = a.newModal(nil, "Esporta documenti", container.NewBorder(nil, container.NewHBox(layout.NewSpacer(), bCancel, bGo), nil, nil,
		widget.NewForm(widget.NewFormItem("Formato", format), widget.NewFormItem("", desc), widget.NewFormItem("", refs), widget.NewFormItem("", scope), widget.NewFormItem("File", path))),
		fyne.NewSize(600, 260))
	m.Show()
}
