package tui

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/guidocauli/scopuseye/internal/export"
	"github.com/guidocauli/scopuseye/internal/service"
	"github.com/guidocauli/scopuseye/internal/store"
)

type wizMode int

const (
	wizNew  wizMode = iota // nuovo job (eventualmente da una ricerca)
	wizDup                 // copia di un job esistente
	wizEdit                // modifica di un job esistente
)

// jobDraft: i valori raccolti dalla procedura guidata.
type jobDraft struct {
	name, query, view, split string
	yf, yt                   int
	out                      string
	formats                  []string
}

func draftOf(j *store.Job) jobDraft {
	return jobDraft{name: j.Name, query: j.Query, view: j.View, split: j.Split, yf: j.YearFrom, yt: j.YearTo,
		out: j.OutputDir, formats: append([]string{}, j.ExportFormats...)}
}

// defChanged: cambiano query, vista, divisione o anni (l'estrazione ricomincia).
func (a jobDraft) defChanged(b jobDraft) bool {
	if strings.TrimSpace(a.query) != strings.TrimSpace(b.query) || a.view != b.view || a.split != b.split {
		return true
	}
	return a.split == "year" && (a.yf != b.yf || a.yt != b.yt)
}

// jobWizard apre la procedura guidata: Query, Estrazione, Costo, Output, Riepilogo.
func (m *Model) jobWizard(mode wizMode, j *store.Job, query string) {
	orig := jobDraft{query: query, view: "STANDARD", split: "none"}
	if j != nil {
		orig = draftOf(j)
		if mode == wizDup {
			if j.Name != "" {
				orig.name = j.Name + " (copia)"
			} else {
				orig.name = fmt.Sprintf("copia del job %d", j.ID)
			}
		}
	}
	yearText := func(y int) string {
		if y <= 0 {
			return ""
		}
		return fmt.Sprint(y)
	}
	name, q := textField("Nome", orig.name), textField("Query Scopus", orig.query)
	viewSel := 0
	if orig.view == "COMPLETE" {
		viewSel = 1
	}
	view := choiceField("Vista", viewSel, "STANDARD", "COMPLETE")
	byYear := boolField("Dividi per anno", orig.split == "year")
	yf, yt := textField("Dall'anno", yearText(orig.yf)), textField("All'anno", yearText(orig.yt))
	out := dirField("Cartella di output (vuota = predefinita)", orig.out, &dirSpec{backend: true})
	fmts := multiField("Esportazione automatica", export.Formats, orig.formats)
	run := boolField("Avvia subito", mode != wizEdit)
	if mode == wizEdit {
		run.label = "Esegui di nuovo dall'inizio dopo il salvataggio"
	}

	var draft jobDraft
	read := func() error {
		draft = jobDraft{name: name.text(), query: q.text(), view: view.choice(), split: "none", out: m.localPath(out.text()), formats: fmts.selected()}
		if byYear.on {
			draft.split = "year"
			var err error
			if draft.yf, err = intField(yf, "anno iniziale"); err != nil {
				return err
			}
			if draft.yt, err = intField(yt, "anno finale"); err != nil {
				return err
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

	titles := map[wizMode]string{wizNew: "Nuovo job", wizDup: "Duplica il job", wizEdit: "Modifica il job"}
	title := titles[mode]
	if j != nil {
		title += fmt.Sprintf(" %d", j.ID)
	}
	f := &form{title: title}
	sQuery := &wstep{title: "Query", fields: []*field{q, name},
		note: func() string {
			return "Sintassi della ricerca avanzata di Scopus, ad es. TITLE-ABS-KEY(pangenome) AND PUBYEAR > 2018.\nCtrl+T conta i risultati con una sola chiamata."
		},
		check: func() error {
			if q.text() == "" {
				f.idx = 0 // il cursore torna sulla query
				return errors.New("scrivi la query")
			}
			return nil
		},
		aHelp: "conta i risultati",
	}
	sQuery.action = func() tea.Cmd {
		qq := q.text()
		if qq == "" {
			f.err = "scrivi la query"
			return nil
		}
		f.info, f.err = "conteggio in corso…", ""
		return func() tea.Msg {
			r, err := m.be.Search(m.ctx(), service.SearchReq{Query: qq, CountOnly: true})
			if err != nil {
				return wizInfoMsg{f: f, step: 0, text: "Conteggio non riuscito: " + err.Error()}
			}
			return wizInfoMsg{f: f, step: 0, text: fmt.Sprintf("%d risultati.", r.Total)}
		}
	}
	sExtract := &wstep{title: "Estrazione", fields: []*field{view, byYear, yf, yt},
		note: func() string {
			return "STANDARD: 200 record per chiamata, solo il primo autore (poi si arricchisce ciò che serve).\n" +
				"COMPLETE: 25 per chiamata, tutti gli autori e l'abstract.\n" +
				"La divisione per anno crea una parte per anno: più piccole, riprese più rapide."
		},
		check: read,
	}
	sCost := &wstep{title: "Costo",
		note: func() string {
			return "Stima delle chiamate e delle settimane di quota necessarie. Non scarica nulla."
		},
	}
	sCost.enter = func() tea.Cmd {
		d := draft
		f.info = "stima in corso…"
		return func() tea.Msg {
			e, err := m.be.Estimate(m.ctx(), service.EstimateReq{Query: d.query, View: d.view})
			if err != nil {
				return wizInfoMsg{f: f, step: 2, text: "Stima non disponibile: " + err.Error()}
			}
			t := fmt.Sprintf("%d risultati.\nEstrazione (%s): ~%d chiamate, %.1f settimane di quota Search.\nArricchimento di tutti i documenti: ~%d chiamate, %.1f settimane di quota Abstract.",
				e.Total, d.view, e.SearchCalls, e.SearchWeeks, e.EnrichCalls, e.EnrichWeeks)
			if n := e.QuotaNote(); n != "" {
				t += "\nNota: " + n + "."
			}
			return wizInfoMsg{f: f, step: 2, text: t}
		}
	}
	sOut := &wstep{title: "Output", fields: []*field{out, fmts},
		note: func() string {
			n := "Nella cartella finiscono il full text (<cartella>/<anno>/) e le esportazioni automatiche (job-N.<formato>), riscritte a ogni aggiornamento."
			if m.Remote {
				n += "\nCon un server remoto la cartella è sul server, relativa alla sua radice dei dati."
			}
			return n
		},
		check: read,
	}
	sSum := &wstep{title: "Riepilogo", fields: []*field{run}}
	sSum.note = func() string {
		d := draft
		var b strings.Builder
		fmt.Fprintf(&b, "Nome: %s\nQuery: %s\nVista: %s", orDash(d.name), d.query, d.view)
		if d.split == "year" {
			fmt.Fprintf(&b, " · divisa per anno %d–%d (%d parti)", d.yf, d.yt, d.yt-d.yf+1)
		}
		fmt.Fprintf(&b, "\nCartella: %s\nEsportazione automatica: %s", orDefault(d.out), orNone(strings.Join(d.formats, ", ")))
		if mode == wizEdit && d.defChanged(orig) {
			b.WriteString("\n\nAttenzione: query, vista o divisione sono cambiate. L'estrazione ricomincia da zero;\ni documenti già scaricati restano nell'archivio ma vengono tolti da questo job finché non vengono ritrovati.")
		}
		return b.String()
	}
	f.steps = []*wstep{sQuery, sExtract, sCost, sOut, sSum}
	f.submit = func() (tea.Cmd, error) {
		if err := read(); err != nil {
			return nil, err
		}
		d, start := draft, run.on
		if mode == wizDup {
			// copia fatta dal backend (cartella esatta anche se il server la mostra
			// abbreviata), poi solo i campi cambiati nella procedura guidata
			src := j.ID
			base := orig
			base.name = d.name
			req, changed := editReq(base, d)
			return func() tea.Msg {
				id, err := m.be.DuplicateJob(m.ctx(), src, service.DuplicateJobReq{Name: d.name})
				if err != nil {
					return actionMsg{err: err}
				}
				if changed {
					if _, err := m.be.EditJob(m.ctx(), id, req); err != nil {
						return actionMsg{err: err, selJob: id}
					}
				}
				if start {
					if _, err := m.be.StartTask(m.ctx(), service.TaskReq{Kind: service.TaskJobRun, JobID: id}); err != nil {
						return actionMsg{err: err, selJob: id}
					}
					return actionMsg{text: fmt.Sprintf("job %d creato come copia del job %d e avviato", id, src), selJob: id}
				}
				return actionMsg{text: fmt.Sprintf("job %d creato come copia del job %d", id, src), selJob: id}
			}, nil
		}
		if mode != wizEdit {
			req := service.NewJobReq{Name: d.name, Query: d.query, View: d.view, Split: d.split, YearFrom: d.yf, YearTo: d.yt, OutputDir: d.out, ExportFormats: d.formats}
			return func() tea.Msg {
				id, err := m.be.NewJob(m.ctx(), req)
				if err != nil {
					return actionMsg{err: err}
				}
				if start {
					if _, err := m.be.StartTask(m.ctx(), service.TaskReq{Kind: service.TaskJobRun, JobID: id}); err != nil {
						return actionMsg{err: err, selJob: id}
					}
					return actionMsg{text: fmt.Sprintf("job %d creato e avviato", id), selJob: id}
				}
				return actionMsg{text: fmt.Sprintf("job %d creato: premi x per avviarlo", id), selJob: id}
			}, nil
		}
		req, changed := editReq(orig, d)
		id := j.ID
		if !changed && !start {
			return func() tea.Msg { return actionMsg{text: "nessuna modifica"} }, nil
		}
		return func() tea.Msg {
			restarted := false
			if changed {
				r, err := m.be.EditJob(m.ctx(), id, req)
				if err != nil {
					return actionMsg{err: err}
				}
				restarted = r.Restarted
			}
			if start {
				if !restarted {
					if err := m.be.ResetJob(m.ctx(), id); err != nil {
						return actionMsg{err: err}
					}
				}
				if _, err := m.be.StartTask(m.ctx(), service.TaskReq{Kind: service.TaskJobRun, JobID: id}); err != nil {
					return actionMsg{err: err}
				}
				return actionMsg{text: fmt.Sprintf("job %d modificato e rieseguito", id), selJob: id}
			}
			if restarted {
				return actionMsg{text: fmt.Sprintf("job %d modificato: l'estrazione ricomincia (premi x per avviarla)", id), selJob: id}
			}
			return actionMsg{text: fmt.Sprintf("job %d modificato", id), selJob: id}
		}, nil
	}
	m.fm = f
	f.goStep(0)
}

// editReq contiene solo i campi cambiati: così, ad esempio, una cartella
// mostrata in forma abbreviata dal server non viene riscritta.
func editReq(a, b jobDraft) (service.EditJobReq, bool) {
	var r service.EditJobReq
	ch := false
	if a.name != b.name {
		r.Name, ch = &b.name, true
	}
	if a.defChanged(b) {
		r.Query, r.View, r.Split = &b.query, &b.view, &b.split
		r.YearFrom, r.YearTo = &b.yf, &b.yt
		ch = true
	}
	if a.out != b.out {
		r.OutputDir, ch = &b.out, true
	}
	if !slices.Equal(a.formats, b.formats) {
		f := b.formats
		if f == nil {
			f = []string{}
		}
		r.ExportFormats, ch = &f, true
	}
	return r, ch
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func orDefault(s string) string {
	if s == "" {
		return "predefinita"
	}
	return s
}

func orNone(s string) string {
	if s == "" {
		return "nessuna"
	}
	return s
}
