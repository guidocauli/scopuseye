package ui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"

	"github.com/guidocauli/scopuseye/internal/export"
	"github.com/guidocauli/scopuseye/internal/service"
	"github.com/guidocauli/scopuseye/internal/store"
)

type jobsTab struct {
	a        *App
	jobs     []store.Job
	sel      int // indice in jobs, -1 = nessuno
	selID    int64
	table    *widget.Table
	detail   *widget.Label
	parts    *widget.Table
	detailJD *service.JobDetail
	busy     atomic.Bool
	dbusy    atomic.Bool

	bRun, bEnrich, bFetch, bDel, bDir, bExp *widget.Button
}

func newJobsTab(a *App) *jobsTab { return &jobsTab{a: a, sel: -1} }

var jobCols = []string{"ID", "Stato", "Documenti", "Parti", "Nome / query"}

func (t *jobsTab) content() fyne.CanvasObject {
	t.table = widget.NewTableWithHeaders(
		func() (int, int) { return len(t.jobs), len(jobCols) },
		func() fyne.CanvasObject { l := widget.NewLabel(""); l.Truncation = fyne.TextTruncateEllipsis; return l },
		func(id widget.TableCellID, o fyne.CanvasObject) {
			l := o.(*widget.Label)
			if id.Row >= len(t.jobs) {
				l.SetText("")
				return
			}
			j := t.jobs[id.Row]
			switch id.Col {
			case 0:
				l.SetText(strconv.FormatInt(j.ID, 10))
			case 1:
				l.SetText(statusIT(j.Status))
			case 2:
				if j.Total > 0 {
					l.SetText(fmt.Sprintf("%d / %d", j.Fetched, j.Total))
				} else {
					l.SetText(fmt.Sprintf("%d / ?", j.Fetched))
				}
			case 3:
				l.SetText(fmt.Sprintf("%d / %d", j.PartsDone, j.Parts))
			case 4:
				n := j.Name
				if n == "" {
					n = j.Query
				}
				l.SetText(n)
			}
		})
	t.table.CreateHeader = func() fyne.CanvasObject { return widget.NewLabel("") }
	t.table.UpdateHeader = func(id widget.TableCellID, o fyne.CanvasObject) {
		l := o.(*widget.Label)
		if id.Row < 0 && id.Col >= 0 && id.Col < len(jobCols) {
			l.SetText(jobCols[id.Col])
		} else {
			l.SetText("")
		}
	}
	for i, w := range []float32{50, 120, 130, 70, 400} {
		t.table.SetColumnWidth(i, w)
	}
	t.table.OnSelected = func(id widget.TableCellID) {
		if id.Row >= 0 && id.Row < len(t.jobs) {
			t.sel, t.selID = id.Row, t.jobs[id.Row].ID
			t.updateButtons()
			t.loadDetail()
		}
	}

	t.detail = widget.NewLabel("Seleziona un job.")
	t.detail.Wrapping = fyne.TextWrapWord
	t.parts = widget.NewTableWithHeaders(
		func() (int, int) {
			if t.detailJD == nil {
				return 0, 3
			}
			return len(t.detailJD.Parts), 3
		},
		func() fyne.CanvasObject { return widget.NewLabel("") },
		func(id widget.TableCellID, o fyne.CanvasObject) {
			l := o.(*widget.Label)
			if t.detailJD == nil || id.Row >= len(t.detailJD.Parts) {
				l.SetText("")
				return
			}
			p := t.detailJD.Parts[id.Row]
			switch id.Col {
			case 0:
				l.SetText(p.Label)
			case 1:
				l.SetText(fmt.Sprintf("%d / %d", p.Fetched, p.Total))
			case 2:
				if p.Done {
					l.SetText("completata")
				} else {
					l.SetText("in corso")
				}
			}
		})
	t.parts.CreateHeader = func() fyne.CanvasObject { return widget.NewLabel("") }
	t.parts.UpdateHeader = func(id widget.TableCellID, o fyne.CanvasObject) {
		l := o.(*widget.Label)
		if id.Row < 0 && id.Col >= 0 {
			l.SetText([]string{"Parte", "Scaricati", "Stato"}[id.Col%3])
		} else {
			l.SetText("")
		}
	}
	t.parts.SetColumnWidth(0, 140)
	t.parts.SetColumnWidth(1, 120)
	t.parts.SetColumnWidth(2, 120)

	bNew := widget.NewButton("Nuovo job…", func() { t.a.newJobDialog("") })
	t.bRun = widget.NewButton("Avvia / riprendi", t.run)
	t.bEnrich = widget.NewButton("Arricchisci…", func() { t.a.enrichDialog(t.selectedJob()) })
	t.bFetch = widget.NewButton("Full text…", func() { t.a.fetchDialog(t.selectedJob()) })
	t.bDel = widget.NewButton("Elimina…", t.del)
	t.bDir = widget.NewButton("Cartella di output…", t.setDir)
	t.bExp = widget.NewButton("Esportazione…", func() { t.a.jobExportDialog(t.selectedJob()) })
	bRef := widget.NewButton("Aggiorna", func() { t.refresh() })
	t.updateButtons()
	bar := container.NewHScroll(container.NewHBox(bNew, t.bRun, t.bEnrich, t.bFetch, t.bDir, t.bExp, t.bDel, bRef))

	lower := container.NewBorder(t.detail, nil, nil, nil, t.parts)
	return container.NewBorder(bar, nil, nil, nil, container.NewVSplit(t.table, lower))
}

func statusIT(s string) string {
	switch s {
	case "pending":
		return "in attesa"
	case "running":
		return "in esecuzione"
	case "paused_quota":
		return "pausa (quota)"
	case "paused":
		return "in pausa"
	case "done":
		return "completato"
	case "error":
		return "errore"
	}
	return s
}

func (t *jobsTab) selectedJob() *store.Job {
	for i := range t.jobs {
		if t.jobs[i].ID == t.selID {
			return &t.jobs[i]
		}
	}
	return nil
}

func (t *jobsTab) updateButtons() {
	has := t.selectedJob() != nil
	for _, b := range []*widget.Button{t.bRun, t.bEnrich, t.bFetch, t.bDel, t.bDir, t.bExp} {
		if b == nil {
			continue
		}
		if has {
			b.Enable()
		} else {
			b.Disable()
		}
	}
}

// refresh ricarica l'elenco mantenendo la selezione per ID.
func (t *jobsTab) refresh() {
	if !t.busy.CompareAndSwap(false, true) {
		return
	}
	t.a.bg(func() func() {
		js, err := t.a.B.Jobs(context.Background())
		return func() {
			t.busy.Store(false)
			if err != nil {
				t.a.setStatus("Job: " + err.Error())
				return
			}
			t.jobs = js
			t.sel = -1
			for i, j := range js {
				if j.ID == t.selID {
					t.sel = i
				}
			}
			if t.sel < 0 {
				t.selID, t.detailJD = 0, nil
				t.detail.SetText("Seleziona un job.")
				t.parts.Refresh()
			}
			t.table.Refresh()
			t.updateButtons()
			if t.sel >= 0 {
				t.loadDetail()
			}
		}
	})
}

func (t *jobsTab) loadDetail() {
	if t.selID == 0 || !t.dbusy.CompareAndSwap(false, true) {
		return
	}
	id := t.selID
	t.a.bg(func() func() {
		d, err := t.a.B.Job(context.Background(), id)
		return func() {
			t.dbusy.Store(false)
			if err != nil || id != t.selID {
				return
			}
			t.detailJD = d
			j := d.Job
			var b strings.Builder
			fmt.Fprintf(&b, "Job %d — %s. Query: %s\nVista %s, divisione %s. Documenti %d, arricchiti %d, non disponibili %d, riferimenti %d.",
				j.ID, statusIT(j.Status), j.Query, j.View, j.Split, d.Stats.Docs, d.Stats.Enriched, d.Stats.Unavailable, d.Stats.Refs)
			if j.OutputDir != "" {
				fmt.Fprintf(&b, "\nCartella di output: %s", j.OutputDir)
			} else {
				fmt.Fprintf(&b, "\nCartella di output: predefinita (%s)", t.a.defaultOutputHint())
			}
			if len(j.ExportFormats) > 0 {
				fmt.Fprintf(&b, "\nEsportazione automatica: %s", strings.Join(j.ExportFormats, ", "))
			}
			if j.Error != "" {
				fmt.Fprintf(&b, "\nErrore: %s", j.Error)
			}
			if j.Status == "paused_quota" && !j.ResumeAt.IsZero() {
				fmt.Fprintf(&b, "\nQuota esaurita: ripresa possibile dopo il reset (%s).", j.ResumeAt.Local().Format("02/01 15:04"))
			}
			t.detail.SetText(b.String())
			t.parts.Refresh()
		}
	})
}

// jobExportDialog: formati di esportazione automatica del job ed esportazione
// immediata nella sua cartella.
func (a *App) jobExportDialog(j *store.Job) {
	if j == nil {
		return
	}
	id := j.ID
	group := widget.NewCheckGroup(export.Formats, nil)
	group.SetSelected(j.ExportFormats)
	var lines []string
	for _, f := range export.Formats {
		lines = append(lines, f+": "+export.Describe(f))
	}
	help := widget.NewLabel(strings.Join(lines, "\n"))
	note := widget.NewLabel("I formati scelti vengono riscritti nella cartella del job a ogni estrazione, arricchimento o download che lo riguarda.")
	note.Wrapping = fyne.TextWrapWord
	if a.Op.Remote != "" {
		note.SetText(note.Text + " I file restano sul server.")
	}
	var m *modal
	save := func(then func()) {
		sel := group.Selected
		a.bg(func() func() {
			_, err := a.B.SetJobExportFormats(context.Background(), id, sel)
			return func() {
				if err != nil {
					a.showErrorIn(m.W, err)
					return
				}
				if then != nil {
					then()
				}
				a.jobs.refresh()
			}
		})
	}
	bCancel := widget.NewButton("Annulla", func() { m.Hide() })
	bSave := widget.NewButton("Salva formati", func() { save(func() { m.Hide(); a.setStatus(fmt.Sprintf("Job %d: formati salvati", id)) }) })
	bNow := widget.NewButton("Salva ed esporta ora", func() {
		sel := group.Selected
		if len(sel) == 0 {
			a.showErrorIn(m.W, fmt.Errorf("scegli almeno un formato"))
			return
		}
		save(func() {
			m.Hide()
			a.setStatus("Esportazione in corso…")
			a.bg(func() func() {
				files, err := a.B.ExportJob(context.Background(), id, sel)
				return func() {
					if err != nil {
						a.showError(err)
						return
					}
					a.showInfo("Esportazione", "File scritti:\n"+strings.Join(files, "\n"))
					a.setStatus(fmt.Sprintf("Job %d esportato (%d file)", id, len(files)))
				}
			})
		})
	})
	bNow.Importance = widget.HighImportance
	m = a.newModal(nil, fmt.Sprintf("Esportazione del job %d", id), container.NewBorder(note,
		container.NewHBox(layout.NewSpacer(), bCancel, bSave, bNow), nil, nil,
		container.NewVScroll(container.NewVBox(group, widget.NewSeparator(), help))), fyne.NewSize(640, 460))
	m.Show()
}

// setDir cambia la cartella di output del job selezionato.
func (t *jobsTab) setDir() {
	j := t.selectedJob()
	if j == nil {
		return
	}
	id := j.ID
	label := "Cartella in cui salvare full text ed export del job (vuota = predefinita).\nI file già scaricati restano dove sono."
	if t.a.Op.Remote != "" {
		label += "\nCon un server remoto la cartella è relativa alla radice dei dati del server."
	}
	t.a.askText(fmt.Sprintf("Cartella di output del job %d", id), label, j.OutputDir, "Imposta", func(v string) {
		v = strings.TrimSpace(v)
		if t.a.Op.Remote == "" {
			v = expandHome(v)
		}
		t.a.bg(func() func() {
			d, err := t.a.B.SetJobOutputDir(context.Background(), id, v)
			return func() {
				if err != nil {
					t.a.showError(err)
					return
				}
				if d == "" {
					t.a.setStatus(fmt.Sprintf("Job %d: cartella di output predefinita", id))
				} else {
					t.a.setStatus(fmt.Sprintf("Job %d: cartella di output %s", id, d))
				}
				t.refresh()
			}
		})
	})
}

func (t *jobsTab) run() {
	j := t.selectedJob()
	if j == nil {
		return
	}
	t.a.startTask(service.TaskReq{Kind: service.TaskJobRun, JobID: j.ID}, fmt.Sprintf("job %d", j.ID))
}

func (t *jobsTab) del() {
	j := t.selectedJob()
	if j == nil {
		return
	}
	id := j.ID
	t.a.confirm("Elimina job", fmt.Sprintf("Eliminare il job %d?\nI documenti scaricati restano nell'archivio.", id), "Elimina", func() {
		t.a.bg(func() func() {
			err := t.a.B.DeleteJob(context.Background(), id)
			return func() {
				if err != nil {
					t.a.showError(err)
					return
				}
				t.a.setStatus(fmt.Sprintf("Job %d eliminato", id))
				t.selID = 0
				t.refresh()
			}
		})
	})
}

// startTask avvia un task e mostra l'esito; il progresso è nella scheda Stato.
func (a *App) startTask(r service.TaskReq, what string) {
	a.bg(func() func() {
		ti, err := a.B.StartTask(context.Background(), r)
		return func() {
			if err != nil {
				a.showError(err)
				return
			}
			a.setStatus(fmt.Sprintf("Avviato: %s (task %s). Il progresso è nella scheda Stato.", what, ti.ID))
			a.jobs.refresh()
			a.status.refreshTasks()
		}
	})
}

// ---- nuovo job ----

func (a *App) newJobDialog(query string) {
	name := widget.NewEntry()
	q := widget.NewMultiLineEntry()
	q.SetText(query)
	q.Wrapping = fyne.TextWrapWord
	q.SetMinRowsVisible(4)
	view := widget.NewSelect([]string{"COMPLETE", "STANDARD"}, nil)
	view.SetSelected("COMPLETE")
	byYear := widget.NewCheck("Dividi per anno (parti più piccole, riprese più rapide)", nil)
	autoFmt := widget.NewCheckGroup(export.Formats, nil)
	autoFmt.Horizontal = true
	outDir := widget.NewEntry()
	outDir.SetPlaceHolder("vuota = predefinita (" + a.defaultOutputHint() + ")")
	from, to := widget.NewEntry(), widget.NewEntry()
	from.SetPlaceHolder("es. 2015")
	to.SetPlaceHolder("es. 2024")
	est := widget.NewLabel("")
	est.Wrapping = fyne.TextWrapWord

	form := widget.NewForm(
		widget.NewFormItem("Nome", name),
		widget.NewFormItem("Query Scopus", q),
		widget.NewFormItem("Vista", view),
		widget.NewFormItem("", byYear),
		widget.NewFormItem("Dall'anno", from),
		widget.NewFormItem("All'anno", to),
		widget.NewFormItem("Cartella di output", outDir),
		widget.NewFormItem("Esportazione automatica", autoFmt),
	)
	build := func() (service.NewJobReq, error) {
		r := service.NewJobReq{Name: strings.TrimSpace(name.Text), Query: strings.TrimSpace(q.Text), View: view.Selected, Split: "none",
			OutputDir: expandHome(strings.TrimSpace(outDir.Text)), ExportFormats: autoFmt.Selected}
		if byYear.Checked {
			r.Split = "year"
		}
		for _, f := range []struct {
			e *widget.Entry
			d *int
		}{{from, &r.YearFrom}, {to, &r.YearTo}} {
			if s := strings.TrimSpace(f.e.Text); s != "" {
				n, err := strconv.Atoi(s)
				if err != nil {
					return r, fmt.Errorf("l'anno %q non è un numero", s)
				}
				*f.d = n
			}
		}
		return r, nil
	}
	var m *modal
	bEst := widget.NewButton("Stima", func() {
		r, err := build()
		if err != nil {
			a.showErrorIn(m.W, err)
			return
		}
		est.SetText("Stima in corso…")
		a.bg(func() func() {
			e, err := a.B.Estimate(context.Background(), service.EstimateReq{Query: r.Query, View: r.View})
			return func() {
				if err != nil {
					est.SetText("")
					a.showErrorIn(m.W, err)
					return
				}
				est.SetText(fmt.Sprintf("%d risultati. Ricerca: %d chiamate (~%.1f settimane di quota). Arricchimento: %d chiamate (~%.1f settimane).",
					e.Total, e.SearchCalls, e.SearchWeeks, e.EnrichCalls, e.EnrichWeeks) + noteSuffix(e.QuotaNote()))
			}
		})
	})
	create := func(start bool) {
		r, err := build()
		if err != nil {
			a.showErrorIn(m.W, err)
			return
		}
		a.bg(func() func() {
			id, err := a.B.NewJob(context.Background(), r)
			return func() {
				if err != nil {
					a.showErrorIn(m.W, err)
					return
				}
				m.Hide()
				a.setStatus(fmt.Sprintf("Job %d creato", id))
				a.jobs.selID = id
				a.jobs.refresh()
				if start {
					a.startTask(service.TaskReq{Kind: service.TaskJobRun, JobID: id}, fmt.Sprintf("job %d", id))
				}
			}
		})
	}
	bCancel := widget.NewButton("Annulla", func() { m.Hide() })
	bCreate := widget.NewButton("Crea", func() { create(false) })
	bGo := widget.NewButton("Crea e avvia", func() { create(true) })
	bGo.Importance = widget.HighImportance
	m = a.newModal(nil, "Nuovo job", container.NewBorder(nil,
		container.NewVBox(est, container.NewHBox(bEst, layout.NewSpacer(), bCancel, bCreate, bGo)), nil, nil,
		container.NewVScroll(form)), fyne.NewSize(640, 520))
	m.Show()
	m.W.Canvas().Focus(q)
}

// ---- opzioni comuni di arricchimento e full text ----

type taskOpts struct {
	minCited, from, to, limit, workers *widget.Entry
	wait                               *widget.Check
}

func newTaskOpts() *taskOpts {
	o := &taskOpts{minCited: widget.NewEntry(), from: widget.NewEntry(), to: widget.NewEntry(), limit: widget.NewEntry(), workers: widget.NewEntry(),
		wait: widget.NewCheck("Attendi il reset se la quota si esaurisce", nil)}
	o.minCited.SetPlaceHolder("0 = tutti")
	o.limit.SetPlaceHolder("0 = nessun limite")
	o.workers.SetPlaceHolder("0 = predefinito (1-16)")
	return o
}

func (o *taskOpts) items() []*widget.FormItem {
	return []*widget.FormItem{
		widget.NewFormItem("Citazioni minime", o.minCited),
		widget.NewFormItem("Dall'anno", o.from),
		widget.NewFormItem("All'anno", o.to),
		widget.NewFormItem("Massimo documenti", o.limit),
		widget.NewFormItem("Richieste parallele", o.workers),
		widget.NewFormItem("", o.wait),
	}
}

func (o *taskOpts) fill(r *service.TaskReq) error {
	for _, f := range []struct {
		e    *widget.Entry
		d    *int
		name string
	}{{o.minCited, &r.MinCited, "citazioni minime"}, {o.from, &r.YearFrom, "anno iniziale"}, {o.to, &r.YearTo, "anno finale"},
		{o.limit, &r.Limit, "massimo documenti"}, {o.workers, &r.Workers, "richieste parallele"}} {
		if s := strings.TrimSpace(f.e.Text); s != "" {
			n, err := strconv.Atoi(s)
			if err != nil {
				return fmt.Errorf("%s: %q non è un numero", f.name, s)
			}
			*f.d = n
		}
	}
	r.Wait = o.wait.Checked
	return nil
}

func (a *App) taskDialog(title string, j *store.Job, items []*widget.FormItem, o *taskOpts, build func() (service.TaskReq, error), what string) {
	scope := widget.NewCheck("Solo i documenti di questo job", nil)
	scope.SetChecked(j != nil)
	if j == nil {
		scope.Disable()
	}
	form := widget.NewForm(append(items, o.items()...)...)
	var m *modal
	bCancel := widget.NewButton("Annulla", func() { m.Hide() })
	bGo := widget.NewButton("Avvia", func() {
		r, err := build()
		if err != nil {
			a.showErrorIn(m.W, err)
			return
		}
		if err := o.fill(&r); err != nil {
			a.showErrorIn(m.W, err)
			return
		}
		if scope.Checked && j != nil {
			r.JobID = j.ID
		}
		m.Hide()
		a.startTask(r, what)
	})
	bGo.Importance = widget.HighImportance
	head := "Tutti i documenti dell'archivio"
	if j != nil {
		head = fmt.Sprintf("Job %d", j.ID)
	}
	m = a.newModal(nil, title, container.NewBorder(container.NewVBox(widget.NewLabel(head), scope), container.NewHBox(layout.NewSpacer(), bCancel, bGo), nil, nil,
		container.NewVScroll(form)), fyne.NewSize(560, 520))
	m.Show()
}

func (a *App) enrichDialog(j *store.Job) {
	o := newTaskOpts()
	a.taskDialog("Arricchisci: abstract e riferimenti", j, nil, o,
		func() (service.TaskReq, error) { return service.TaskReq{Kind: service.TaskEnrich}, nil }, "arricchimento")
}

func (a *App) fetchDialog(j *store.Job) {
	o := newTaskOpts()
	pdf, xml := widget.NewCheck("PDF", nil), widget.NewCheck("XML", nil)
	pdf.SetChecked(true)
	els, oa := widget.NewCheck("Elsevier (ScienceDirect)", nil), widget.NewCheck("Open access (Unpaywall)", nil)
	els.SetChecked(true)
	oa.SetChecked(true)
	retry := map[string]*widget.Check{
		"not_oa":         widget.NewCheck("non open access", nil),
		"no_entitlement": widget.NewCheck("senza diritti di accesso", nil),
		"not_available":  widget.NewCheck("non disponibile", nil),
		"error":          widget.NewCheck("errore", nil),
	}
	retryBox := container.NewVBox()
	for _, k := range []string{"not_oa", "no_entitlement", "not_available", "error"} {
		retryBox.Add(retry[k])
	}
	items := []*widget.FormItem{
		widget.NewFormItem("Formati", container.NewHBox(pdf, xml)),
		widget.NewFormItem("Fonti", container.NewVBox(els, oa)),
		widget.NewFormItem("Riprova quelli già falliti", retryBox),
	}
	a.taskDialog("Scarica full text", j, items, o, func() (service.TaskReq, error) {
		r := service.TaskReq{Kind: service.TaskFetch}
		if !pdf.Checked && !xml.Checked {
			return r, fmt.Errorf("scegli almeno un formato (PDF o XML)")
		}
		if !els.Checked && !oa.Checked {
			return r, fmt.Errorf("scegli almeno una fonte (Elsevier o open access)")
		}
		if pdf.Checked {
			r.Formats = append(r.Formats, "pdf")
		}
		if xml.Checked {
			r.Formats = append(r.Formats, "xml")
		}
		if els.Checked {
			r.Sources = append(r.Sources, "elsevier")
		}
		if oa.Checked {
			r.Sources = append(r.Sources, "oa")
		}
		for _, k := range []string{"not_oa", "no_entitlement", "not_available", "error"} {
			if retry[k].Checked {
				r.Retry = append(r.Retry, k)
			}
		}
		return r, nil
	}, "download full text")
}

var _ = time.Second
