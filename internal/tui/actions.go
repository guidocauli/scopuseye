package tui

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/guidocauli/scopuseye/internal/export"
	"github.com/guidocauli/scopuseye/internal/model"
	"github.com/guidocauli/scopuseye/internal/service"
	"github.com/guidocauli/scopuseye/internal/store"
)

// ---- conferma generica (s/n) ----

type ask struct {
	msg string
	yes tea.Cmd
}

func (m *Model) confirmThen(msg string, yes tea.Cmd) {
	m.ask = &ask{msg: msg, yes: yes}
	m.status = stWarn.Render(msg + " s/n")
}

func (m *Model) askKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	a := m.ask
	m.ask = nil
	if s := k.String(); s == "s" || s == "y" || s == "S" || s == "Y" {
		m.status = ""
		return m, a.yes
	}
	m.status = "annullato"
	return m, nil
}

func expandHome(p string) string {
	if strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, p[2:])
		}
	}
	return p
}

func homeDir() string {
	if h, err := os.UserHomeDir(); err == nil {
		return h
	}
	return "."
}

// ---- nuovo job ----

func (m *Model) openForm(query, name string) {
	q, n := textField("Query Scopus", query), textField("Nome", name)
	yf, yt := textField("Dall'anno (vuoto = tutti)", ""), textField("All'anno", "")
	view := choiceField("Vista", 1, "STANDARD", "COMPLETE")
	out := textField("Cartella di output (vuota = predefinita)", "")
	fmts := textField("Esportazione automatica (es. csv,ris,xlsx)", "")
	run := boolField("Avvia subito", false)
	f := &form{title: "Nuovo job", fields: []*field{q, n, yf, yt, view, out, fmts, run},
		note: "Con anno iniziale e finale il job viene diviso per anno: parti più piccole, riprese più rapide.\nVista STANDARD: 200 record per chiamata, solo l'autore principale. COMPLETE: 25 per chiamata, tutti gli autori."}
	f.submit = func() (tea.Cmd, error) {
		from, err := intField(yf, "anno iniziale")
		if err != nil {
			return nil, err
		}
		to, err := intField(yt, "anno finale")
		if err != nil {
			return nil, err
		}
		ef, err := service.NormFormats([]string{fmts.text()})
		if err != nil {
			return nil, err
		}
		req := service.NewJobReq{Query: q.text(), Name: n.text(), View: view.choice(), Split: "none",
			YearFrom: from, YearTo: to, OutputDir: m.localPath(out.text()), ExportFormats: ef}
		if from > 0 && to > 0 {
			req.Split = "year"
		}
		start := run.on
		return func() tea.Msg {
			id, err := m.be.NewJob(m.ctx(), req)
			if err != nil {
				return actionMsg{err: err}
			}
			if start {
				if _, err := m.be.StartTask(m.ctx(), service.TaskReq{Kind: service.TaskJobRun, JobID: id}); err != nil {
					return actionMsg{err: err}
				}
				return actionMsg{text: fmt.Sprintf("job %d creato e avviato", id), selJob: id}
			}
			return actionMsg{text: fmt.Sprintf("job %d creato: premi x per avviarlo", id), selJob: id}
		}, nil
	}
	m.openFormSpec(f)
}

// localPath espande ~ solo in locale: con un server remoto il percorso è
// relativo alla radice dei dati del server.
func (m *Model) localPath(p string) string {
	if m.Remote {
		return p
	}
	return expandHome(p)
}

// ---- opzioni comuni di arricchimento e full text ----

type taskFields struct {
	scope, minc, yf, yt, limit, workers, wait *field
}

func newTaskFields(j *store.Job) *taskFields {
	sc := choiceField("Documenti", 1, "tutto l'archivio", "solo il job")
	if j == nil {
		sc = choiceField("Documenti", 0, "tutto l'archivio")
	}
	return &taskFields{scope: sc, minc: textField("Citazioni minime", ""), yf: textField("Dall'anno", ""),
		yt: textField("All'anno", ""), limit: textField("Massimo documenti (0 = tutti)", ""),
		workers: textField("Richieste parallele (0 = predefinito)", ""), wait: boolField("A quota esaurita attendi il reset", false)}
}

func (t *taskFields) list() []*field {
	return []*field{t.scope, t.minc, t.yf, t.yt, t.limit, t.workers, t.wait}
}

func (t *taskFields) fill(r *service.TaskReq, j *store.Job) error {
	var err error
	for _, x := range []struct {
		f    *field
		d    *int
		name string
	}{{t.minc, &r.MinCited, "citazioni minime"}, {t.yf, &r.YearFrom, "anno iniziale"}, {t.yt, &r.YearTo, "anno finale"},
		{t.limit, &r.Limit, "massimo documenti"}, {t.workers, &r.Workers, "richieste parallele"}} {
		if *x.d, err = intField(x.f, x.name); err != nil {
			return err
		}
	}
	if j != nil && t.scope.choice() == "solo il job" {
		r.JobID = j.ID
	}
	r.Wait = t.wait.on
	return nil
}

func scopeTitle(j *store.Job) string {
	if j == nil {
		return ""
	}
	return fmt.Sprintf(" (job %d)", j.ID)
}

func (m *Model) enrichForm(j *store.Job) {
	t := newTaskFields(j)
	f := &form{title: "Arricchisci: abstract e riferimenti" + scopeTitle(j), fields: t.list(),
		note: "I documenti più citati vengono arricchiti per primi."}
	f.submit = func() (tea.Cmd, error) {
		r := service.TaskReq{Kind: service.TaskEnrich}
		if err := t.fill(&r, j); err != nil {
			return nil, err
		}
		return m.startTask(r, "arricchimento"), nil
	}
	m.openFormSpec(f)
}

var retryChoices = []struct {
	label string
	vals  []string
}{
	{"solo errori", []string{"error"}},
	{"nessuno", nil},
	{"errori e non open access", []string{"error", "not_oa"}},
	{"tutto tranne ok", []string{"all"}},
}

func (m *Model) fetchForm(j *store.Job) {
	t := newTaskFields(j)
	pdf, xml := boolField("PDF", true), boolField("XML (solo Elsevier)", false)
	els, oa := boolField("Fonte Elsevier (abbonamento)", true), boolField("Fonte open access (Unpaywall)", true)
	var labels []string
	for _, c := range retryChoices {
		labels = append(labels, c.label)
	}
	retry := choiceField("Ritenta", 0, labels...)
	note := "Destinazione: cartella di output del job, altrimenti quella predefinita."
	if j != nil && j.OutputDir != "" {
		note = "Destinazione per i documenti del job: " + j.OutputDir
	}
	fields := append([]*field{pdf, xml, els, oa, retry}, t.list()...)
	f := &form{title: "Scarica full text" + scopeTitle(j), fields: fields, note: note}
	f.submit = func() (tea.Cmd, error) {
		r := service.TaskReq{Kind: service.TaskFetch}
		if pdf.on {
			r.Formats = append(r.Formats, "pdf")
		}
		if xml.on {
			r.Formats = append(r.Formats, "xml")
		}
		if len(r.Formats) == 0 {
			return nil, errors.New("scegli almeno un formato (PDF o XML)")
		}
		if els.on {
			r.Sources = append(r.Sources, "elsevier")
		}
		if oa.on {
			r.Sources = append(r.Sources, "oa")
		}
		if len(r.Sources) == 0 {
			return nil, errors.New("scegli almeno una fonte")
		}
		r.Retry = retryChoices[retry.sel].vals
		if err := t.fill(&r, j); err != nil {
			return nil, err
		}
		return m.startTask(r, "download full text"), nil
	}
	m.openFormSpec(f)
}

// ---- cartella di output ----

func (m *Model) outDirForm(j *store.Job) {
	d := textField("Cartella di output", j.OutputDir)
	note := "Vuota = cartella predefinita. I file già scaricati restano dove sono."
	if m.Remote {
		note += "\nCon un server remoto la cartella è relativa alla radice dei dati del server."
	}
	id := j.ID
	f := &form{title: fmt.Sprintf("Cartella di output del job %d", id), fields: []*field{d}, note: note}
	f.submit = func() (tea.Cmd, error) {
		v := m.localPath(d.text())
		return func() tea.Msg {
			got, err := m.be.SetJobOutputDir(m.ctx(), id, v)
			if err != nil {
				return actionMsg{err: err}
			}
			if got == "" {
				return actionMsg{text: fmt.Sprintf("job %d: cartella predefinita", id)}
			}
			return actionMsg{text: fmt.Sprintf("job %d: output in %s", id, got)}
		}, nil
	}
	m.openFormSpec(f)
}

// ---- esportazione (scritta sul computer locale anche con un server remoto) ----

func (m *Model) exportForm(j *store.Job) {
	format := choiceField("Formato", 0, export.Formats...)
	refs := boolField("Abstract e riferimenti (jsonl, json, xlsx, csljson)", true)
	scope := choiceField("Documenti", 1, "tutto l'archivio", "solo il job")
	if j == nil {
		scope = choiceField("Documenti", 0, "tutto l'archivio")
	}
	path := textField("File", "")
	defaultPath := func() string {
		ext := export.Ext(format.choice())
		if j != nil && j.OutputDir != "" && !m.Remote && scope.choice() == "solo il job" {
			return filepath.Join(j.OutputDir, fmt.Sprintf("job-%d.%s", j.ID, ext))
		}
		return filepath.Join(homeDir(), "scopuseye-export."+ext)
	}
	f := &form{title: "Esporta documenti" + scopeTitle(j), fields: []*field{format, refs, scope, path},
		note: "File vuoto = " + defaultPath() + " (o l'analogo per il formato scelto)."}
	f.submit = func() (tea.Cmd, error) {
		p := expandHome(path.text())
		if p == "" {
			p = defaultPath()
		}
		var id int64
		if j != nil && scope.choice() == "solo il job" {
			id = j.ID
		}
		fm, withRefs := format.choice(), refs.on
		write := func(w io.Writer) error { return m.be.Export(m.ctx(), w, fm, id, withRefs) }
		return m.saveTo(p, "esportazione", write), nil
	}
	m.openFormSpec(f)
}

// jobFormatsForm: formati di esportazione automatica del job ed eventuale
// esportazione immediata nella sua cartella.
func (m *Model) jobFormatsForm(j *store.Job) {
	fl := textField("Formati (vuoto = nessuno)", strings.Join(j.ExportFormats, ","))
	now := boolField("Esporta subito nella cartella del job", true)
	var lines []string
	for _, f := range export.Formats {
		lines = append(lines, fmt.Sprintf("%-8s %s", f, export.Describe(f)))
	}
	id := j.ID
	note := "Separati da virgola. Vengono riscritti nella cartella del job a ogni aggiornamento.\n" + strings.Join(lines, "\n")
	if m.Remote {
		note += "\nCon un server remoto i file restano sul server."
	}
	f := &form{title: fmt.Sprintf("Esportazione automatica del job %d", id), fields: []*field{fl, now}, note: note}
	f.submit = func() (tea.Cmd, error) {
		list, err := service.NormFormats([]string{fl.text()})
		if err != nil {
			return nil, err
		}
		exportNow := now.on && len(list) > 0
		return func() tea.Msg {
			got, err := m.be.SetJobExportFormats(m.ctx(), id, list)
			if err != nil {
				return actionMsg{err: err}
			}
			if !exportNow {
				if len(got) == 0 {
					return actionMsg{text: fmt.Sprintf("job %d: nessuna esportazione automatica", id)}
				}
				return actionMsg{text: fmt.Sprintf("job %d: esportazione automatica %s", id, strings.Join(got, ", "))}
			}
			files, err := m.be.ExportJob(m.ctx(), id, nil)
			if err != nil {
				return actionMsg{err: err}
			}
			return actionMsg{text: fmt.Sprintf("job %d esportato: %s", id, strings.Join(files, ", "))}
		}, nil
	}
	m.openFormSpec(f)
}

// saveTo scrive in p in modo atomico; se il file esiste chiede conferma.
func (m *Model) saveTo(p, what string, write func(io.Writer) error) tea.Cmd {
	do := func() tea.Msg {
		if err := atomicWrite(p, write); err != nil {
			return actionMsg{err: fmt.Errorf("%s: %w", what, err)}
		}
		return actionMsg{text: what + " salvata in " + p}
	}
	if st, err := os.Stat(p); err == nil {
		if st.IsDir() {
			return func() tea.Msg { return actionMsg{err: fmt.Errorf("%s è una cartella", p)} }
		}
		return func() tea.Msg { return askMsg{msg: p + " esiste già: sovrascrivere?", yes: do} }
	}
	return do
}

type askMsg struct {
	msg string
	yes tea.Cmd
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

// ---- salvataggio di un full text dal dettaglio del documento ----

func safeBase(s string) string {
	r := strings.Map(func(c rune) rune {
		if c == '/' || c == '\\' || c == ':' || c < 32 {
			return '_'
		}
		return c
	}, s)
	return strings.Trim(r, ". ")
}

func (m *Model) saveFileForm(d *service.DocDetail) {
	var fmts []string
	for _, f := range d.Files {
		if f.Status == store.FileOK {
			fmts = append(fmts, f.Fmt)
		}
	}
	if len(fmts) == 0 {
		m.status = stWarn.Render("nessun full text scaricato per questo documento")
		return
	}
	doc := d.Doc
	format := choiceField("Formato", 0, fmts...)
	path := textField("File", "")
	name := safeBase(doc.DOI)
	if name == "" {
		name = doc.EID
	}
	f := &form{title: "Salva full text " + doc.EID, fields: []*field{format, path},
		note: "File vuoto = " + filepath.Join(homeDir(), name+"."+fmts[0])}
	f.submit = func() (tea.Cmd, error) {
		fm := format.choice()
		p := expandHome(path.text())
		if p == "" {
			p = filepath.Join(homeDir(), name+"."+fm)
		}
		return m.saveTo(p, "file", func(w io.Writer) error {
			rc, _, err := m.be.File(m.ctx(), doc.EID, fm)
			if err != nil {
				return err
			}
			defer rc.Close()
			_, err = io.Copy(w, rc)
			return err
		}), nil
	}
	m.openFormSpec(f)
}

// docFromSearch mostra il dettaglio di un risultato di ricerca (non salvato).
func (m *Model) docFromSearch(d model.Document) {
	m.doc, m.dscroll = &service.DocDetail{Doc: d}, 0
	m.prev, m.sc = m.sc, scDocDetail
}
