package ui

// Procedura guidata dei job: Query, Estrazione, Costo, Output, Riepilogo.
// La stessa finestra crea un job nuovo, ne duplica uno o lo modifica.
//
// scopuseye - Guido Cauli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/guidocauli/scopuseye/internal/export"
	"github.com/guidocauli/scopuseye/internal/service"
	"github.com/guidocauli/scopuseye/internal/store"
)

type wizMode int

const (
	wizNew wizMode = iota
	wizDup
	wizEdit
)

type jobDraft struct {
	name, query, view, split string
	yf, yt                   int
	out                      string
	formats                  []string
}

func (a jobDraft) defChanged(b jobDraft) bool {
	if strings.TrimSpace(a.query) != strings.TrimSpace(b.query) || a.view != b.view || a.split != b.split {
		return true
	}
	return a.split == "year" && (a.yf != b.yf || a.yt != b.yt)
}

// editReq: solo i campi cambiati (una cartella abbreviata dal server non
// viene riscritta se non la si tocca).
func editReq(a, b jobDraft) (service.EditJobReq, bool) {
	var r service.EditJobReq
	ch := false
	if a.name != b.name {
		r.Name, ch = &b.name, true
	}
	if a.defChanged(b) {
		r.Query, r.View, r.Split, r.YearFrom, r.YearTo = &b.query, &b.view, &b.split, &b.yf, &b.yt
		ch = true
	}
	if a.out != b.out {
		r.OutputDir, ch = &b.out, true
	}
	x, y := slices.Clone(a.formats), slices.Clone(b.formats)
	slices.Sort(x)
	slices.Sort(y)
	if !slices.Equal(x, y) {
		f := b.formats
		if f == nil {
			f = []string{}
		}
		r.ExportFormats, ch = &f, true
	}
	return r, ch
}

type wizStep struct {
	title   string
	content fyne.CanvasObject
	enter   func()
	check   func() error
}

// jobWizard apre la procedura guidata. j è il job da duplicare o modificare.
func (a *App) jobWizard(mode wizMode, j *store.Job, query string) {
	orig := jobDraft{query: query, view: "STANDARD", split: "none"}
	if j != nil {
		orig = jobDraft{name: j.Name, query: j.Query, view: j.View, split: j.Split, yf: j.YearFrom, yt: j.YearTo,
			out: j.OutputDir, formats: slices.Clone(j.ExportFormats)}
		if mode == wizDup {
			if j.Name != "" {
				orig.name = j.Name + " (copia)"
			} else {
				orig.name = fmt.Sprintf("copia del job %d", j.ID)
			}
		}
	}
	var m *modal
	win := func() fyne.Window { return m.W }

	// passo 1: query
	name := widget.NewEntry()
	name.SetText(orig.name)
	name.SetPlaceHolder("facoltativo, es. pangenoma 2015-2025")
	q := widget.NewMultiLineEntry()
	q.Wrapping = fyne.TextWrapWord
	q.SetMinRowsVisible(5)
	q.SetText(orig.query)
	q.SetPlaceHolder(`es. TITLE-ABS-KEY(pangenome) AND PUBYEAR > 2018`)
	count := widget.NewLabel("")
	count.Wrapping = fyne.TextWrapWord
	bCount := widget.NewButton("Conta i risultati", func() {
		qq := strings.TrimSpace(q.Text)
		if qq == "" {
			a.showErrorIn(m.W, errors.New("scrivi la query"))
			return
		}
		count.SetText("Conteggio in corso…")
		a.bg(func() func() {
			r, err := a.B.Search(context.Background(), service.SearchReq{Query: qq, CountOnly: true})
			return func() {
				if err != nil {
					count.SetText("Conteggio non riuscito: " + err.Error())
					return
				}
				count.SetText(fmt.Sprintf("%d risultati (1 chiamata).", r.Total))
			}
		})
	})
	stepQuery := &wizStep{title: "Query", content: container.NewVBox(
		widget.NewForm(widget.NewFormItem("Query Scopus", q), widget.NewFormItem("Nome", name)),
		container.NewHBox(bCount), count,
		hint("Sintassi della ricerca avanzata di Scopus: campi come TITLE-ABS-KEY, AUTHKEY, AFFIL, PUBYEAR, DOCTYPE e operatori AND, OR, AND NOT. Il conteggio usa una sola chiamata."),
	), check: func() error {
		if strings.TrimSpace(q.Text) == "" {
			m.W.Canvas().Focus(q)
			return errors.New("scrivi la query")
		}
		return nil
	}}

	// passo 2: estrazione
	view := widget.NewRadioGroup([]string{"STANDARD", "COMPLETE"}, nil)
	view.SetSelected(orig.view)
	view.Required = true
	from, to := widget.NewEntry(), widget.NewEntry()
	from.SetPlaceHolder("es. 2015")
	to.SetPlaceHolder("es. 2025")
	if orig.yf > 0 {
		from.SetText(strconv.Itoa(orig.yf))
		to.SetText(strconv.Itoa(orig.yt))
	}
	byYear := widget.NewCheck("Dividi per anno (una parte per anno: più piccole, riprese più rapide)", func(on bool) {
		if on {
			from.Enable()
			to.Enable()
		} else {
			from.Disable()
			to.Disable()
		}
	})
	byYear.SetChecked(orig.split == "year")
	byYear.OnChanged(byYear.Checked)
	var draft jobDraft
	outE := widget.NewEntry()
	outE.SetText(orig.out)
	if a.Op.Remote != "" {
		outE.SetPlaceHolder("vuota = predefinita; relativa alla radice dei dati del server")
	} else {
		outE.SetPlaceHolder("vuota = predefinita (" + a.defaultOutputHint() + ")")
	}
	fmts := widget.NewCheckGroup(export.Formats, nil)
	fmts.Horizontal = true
	fmts.SetSelected(orig.formats)
	read := func() error {
		draft = jobDraft{name: strings.TrimSpace(name.Text), query: strings.TrimSpace(q.Text), view: view.Selected, split: "none",
			out: strings.TrimSpace(outE.Text), formats: slices.Clone(fmts.Selected)}
		if a.Op.Remote == "" {
			draft.out = expandHome(draft.out)
		}
		if draft.view == "" {
			draft.view = "STANDARD"
		}
		if byYear.Checked {
			draft.split = "year"
			for _, f := range []struct {
				e *widget.Entry
				d *int
			}{{from, &draft.yf}, {to, &draft.yt}} {
				n, err := strconv.Atoi(strings.TrimSpace(f.e.Text))
				if err != nil {
					return fmt.Errorf("l'anno %q non è un numero", strings.TrimSpace(f.e.Text))
				}
				*f.d = n
			}
			if draft.yf <= 0 || draft.yt < draft.yf {
				return errors.New("per dividere per anno servono l'anno iniziale e quello finale (il finale non prima dell'iniziale)")
			}
			if draft.yt-draft.yf >= 300 {
				return errors.New("intervallo di anni troppo ampio")
			}
		}
		return nil
	}
	stepExtract := &wizStep{title: "Estrazione", content: container.NewVBox(
		widget.NewLabelWithStyle("Vista", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}), view,
		hint("STANDARD: 200 record per chiamata, solo il primo autore; poi si arricchiscono i documenti che servono. È la scelta più economica.\nCOMPLETE: 25 record per chiamata, tutti gli autori con le affiliazioni e l'abstract."),
		widget.NewSeparator(),
		byYear,
		widget.NewForm(widget.NewFormItem("Dall'anno", from), widget.NewFormItem("All'anno", to)),
	), check: read}

	// passo 3: costo
	est := widget.NewLabel("")
	est.Wrapping = fyne.TextWrapWord
	runEstimate := func() {
		d := draft
		est.SetText("Stima in corso…")
		a.bg(func() func() {
			e, err := a.B.Estimate(context.Background(), service.EstimateReq{Query: d.query, View: d.view})
			return func() {
				if err != nil {
					est.SetText("Stima non disponibile: " + err.Error())
					return
				}
				est.SetText(fmt.Sprintf("%d risultati.\n\nEstrazione (%s): circa %d chiamate, %.1f settimane di quota Search.\nArricchimento di tutti i documenti: circa %d chiamate, %.1f settimane di quota Abstract.",
					e.Total, d.view, e.SearchCalls, e.SearchWeeks, e.EnrichCalls, e.EnrichWeeks) + noteSuffix(e.QuotaNote()))
			}
		})
	}
	stepCost := &wizStep{title: "Costo", content: container.NewVBox(est,
		container.NewHBox(widget.NewButton("Ricalcola", runEstimate)),
		hint("La stima non scarica nulla. L'arricchimento si può fare dopo, anche solo sui documenti più citati.")),
		enter: runEstimate}

	// passo 4: output
	var lines []string
	for _, f := range export.Formats {
		lines = append(lines, f+": "+export.Describe(f))
	}
	outNote := "Nella cartella finiscono il full text (<cartella>/<anno>/) e le esportazioni automatiche (job-N.<formato>), riscritte a ogni aggiornamento del job."
	if a.Op.Remote != "" {
		outNote += " Con un server remoto la cartella è sul server."
	}
	stepOut := &wizStep{title: "Output", content: container.NewVBox(
		widget.NewLabelWithStyle("Cartella di output", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		a.dirEntry(win, true, outE, nil),
		widget.NewLabelWithStyle("Esportazione automatica", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		fmts, hint(strings.Join(lines, "\n")), hint(outNote),
	), check: read}

	// passo 5: riepilogo
	summary := widget.NewLabel("")
	summary.Wrapping = fyne.TextWrapWord
	summary.Selectable = true
	warn := widget.NewLabel("")
	warn.Wrapping = fyne.TextWrapWord
	warn.Importance = widget.WarningImportance
	runLabel := "Avvia subito l'estrazione"
	if mode == wizEdit {
		runLabel = "Esegui di nuovo dall'inizio dopo il salvataggio"
	}
	run := widget.NewCheck(runLabel, nil)
	run.SetChecked(mode != wizEdit)
	stepSum := &wizStep{title: "Riepilogo", content: container.NewVBox(summary, warn, widget.NewSeparator(), run)}
	stepSum.enter = func() {
		d := draft
		var b strings.Builder
		fmt.Fprintf(&b, "Nome: %s\nQuery: %s\nVista: %s", dashIfEmpty(d.name), d.query, d.view)
		if d.split == "year" {
			fmt.Fprintf(&b, "\nDivisione per anno: %d–%d (%d parti)", d.yf, d.yt, d.yt-d.yf+1)
		} else {
			b.WriteString("\nDivisione: nessuna")
		}
		out := d.out
		if out == "" {
			out = "predefinita"
		}
		f := strings.Join(d.formats, ", ")
		if f == "" {
			f = "nessuna"
		}
		fmt.Fprintf(&b, "\nCartella di output: %s\nEsportazione automatica: %s", out, f)
		summary.SetText(b.String())
		if mode == wizEdit && d.defChanged(orig) {
			warn.SetText("Query, vista o divisione sono cambiate: l'estrazione ricomincia da zero. I documenti già scaricati restano nell'archivio ma escono da questo job finché non vengono ritrovati.")
			warn.Show()
		} else {
			warn.SetText("")
			warn.Hide()
		}
	}

	steps := []*wizStep{stepQuery, stepExtract, stepCost, stepOut, stepSum}
	cur := 0
	chips := container.NewHBox()
	body := container.NewStack()
	bBack := widget.NewButtonWithIcon("Indietro", theme.NavigateBackIcon(), nil)
	bNext := widget.NewButtonWithIcon("Avanti", theme.NavigateNextIcon(), nil)
	bNext.IconPlacement = widget.ButtonIconTrailingText
	finishLabel := map[wizMode]string{wizNew: "Crea", wizDup: "Crea la copia", wizEdit: "Salva"}[mode]
	bDone := widget.NewButtonWithIcon(finishLabel, theme.ConfirmIcon(), nil)
	bDone.Importance = widget.HighImportance
	show := func(i int) {
		cur = i
		chips.Objects = nil
		for k, s := range steps {
			t := canvas.NewText(fmt.Sprintf(" %d %s ", k+1, s.title), theme.Color(theme.ColorNameDisabled))
			if k == i {
				t.Color = theme.Color(theme.ColorNamePrimary)
				t.TextStyle = fyne.TextStyle{Bold: true}
			} else if k < i {
				t.Color = theme.Color(theme.ColorNameForeground)
			}
			chips.Add(t)
			if k < len(steps)-1 {
				chips.Add(canvas.NewText("›", theme.Color(theme.ColorNameDisabled)))
			}
		}
		chips.Refresh()
		body.Objects = []fyne.CanvasObject{container.NewVScroll(container.NewPadded(steps[i].content))}
		body.Refresh()
		if i == 0 {
			bBack.Disable()
		} else {
			bBack.Enable()
		}
		if i == len(steps)-1 {
			bNext.Hide()
			bDone.Show()
		} else {
			bNext.Show()
			bDone.Hide()
		}
		if steps[i].enter != nil {
			steps[i].enter()
		}
		if i == 0 {
			m.W.Canvas().Focus(q)
		}
	}
	next := func() {
		if c := steps[cur].check; c != nil {
			if err := c(); err != nil {
				a.showErrorIn(m.W, err)
				return
			}
		}
		if cur < len(steps)-1 {
			show(cur + 1)
		}
	}
	bBack.OnTapped = func() {
		if cur > 0 {
			show(cur - 1)
		}
	}
	bNext.OnTapped = next
	finish := func() {
		if err := read(); err != nil {
			a.showErrorIn(m.W, err)
			return
		}
		d, start := draft, run.Checked
		if mode == wizDup {
			// copia fatta dal backend (cartella esatta anche se il server la mostra
			// abbreviata), poi solo i campi cambiati nella procedura guidata
			src := j.ID
			base := orig
			base.name = d.name
			req, changed := editReq(base, d)
			a.bg(func() func() {
				id, err := a.B.DuplicateJob(context.Background(), src, service.DuplicateJobReq{Name: d.name})
				if err == nil && changed {
					_, err = a.B.EditJob(context.Background(), id, req)
				}
				return func() {
					if err != nil {
						a.showErrorIn(m.W, err)
						if id > 0 { // la copia esiste: la si mostra comunque
							a.jobs.selID = id
							a.jobs.refresh()
						}
						return
					}
					m.Hide()
					a.setStatus(fmt.Sprintf("Job %d creato come copia del job %d", id, src))
					a.jobs.selID = id
					a.jobs.refresh()
					if start {
						a.startTask(service.TaskReq{Kind: service.TaskJobRun, JobID: id}, fmt.Sprintf("job %d", id))
					}
				}
			})
			return
		}
		if mode != wizEdit {
			req := service.NewJobReq{Name: d.name, Query: d.query, View: d.view, Split: d.split, YearFrom: d.yf, YearTo: d.yt, OutputDir: d.out, ExportFormats: d.formats}
			a.bg(func() func() {
				id, err := a.B.NewJob(context.Background(), req)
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
			return
		}
		req, changed := editReq(orig, d)
		id := j.ID
		if !changed && !start {
			m.Hide()
			a.setStatus("Nessuna modifica")
			return
		}
		a.bg(func() func() {
			restarted := false
			var err error
			if changed {
				var r *service.EditJobResult
				if r, err = a.B.EditJob(context.Background(), id, req); err == nil {
					restarted = r.Restarted
				}
			}
			if err == nil && start && !restarted {
				err = a.B.ResetJob(context.Background(), id)
			}
			return func() {
				if err != nil {
					a.showErrorIn(m.W, err)
					return
				}
				m.Hide()
				switch {
				case restarted:
					a.setStatus(fmt.Sprintf("Job %d modificato: l'estrazione ricomincia", id))
				default:
					a.setStatus(fmt.Sprintf("Job %d modificato", id))
				}
				a.jobs.refresh()
				if start {
					a.startTask(service.TaskReq{Kind: service.TaskJobRun, JobID: id}, fmt.Sprintf("job %d dall'inizio", id))
				}
			}
		})
	}
	bDone.OnTapped = finish
	bCancel := widget.NewButton("Annulla", func() { m.Hide() })
	title := map[wizMode]string{wizNew: "Nuovo job", wizDup: "Duplica il job", wizEdit: "Modifica il job"}[mode]
	if j != nil {
		title += fmt.Sprintf(" %d", j.ID)
	}
	m = a.newModal(nil, title, container.NewBorder(
		container.NewVBox(container.NewHScroll(chips), widget.NewSeparator()),
		container.NewVBox(widget.NewSeparator(), container.NewHBox(bCancel, layout.NewSpacer(), bBack, bNext, bDone)),
		nil, nil, body), fyne.NewSize(720, 560))
	// Invio: passo successivo; sull'ultimo crea, ma non conferma una modifica
	// che ricomincia l'estrazione (serve il clic)
	m.OnEnter = func() {
		if cur < len(steps)-1 {
			next()
			return
		}
		if read() == nil && mode == wizEdit && draft.defChanged(orig) {
			return
		}
		finish()
	}
	m.Show()
	show(0)
}

func hint(t string) *widget.Label {
	l := widget.NewLabel(t)
	l.Wrapping = fyne.TextWrapWord
	l.Importance = widget.LowImportance
	return l
}

func dashIfEmpty(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
