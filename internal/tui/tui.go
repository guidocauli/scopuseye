// Package tui è l'interfaccia testuale di scopuseye (Bubble Tea). Lavora su
// service.Backend: locale o remota è indifferente.
package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/guidocauli/scopuseye/internal/service"
	"github.com/guidocauli/scopuseye/internal/store"
)

type screen int

const (
	scJobs screen = iota
	scDocs
	scSearch
	scInfo
	scJobDetail
	scDocDetail
)

var tabNames = []string{"Job", "Documenti", "Cerca", "Stato"}

var (
	stTitle  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("39"))
	stTabOn  = lipgloss.NewStyle().Bold(true).Reverse(true).Padding(0, 1)
	stTabOff = lipgloss.NewStyle().Padding(0, 1).Foreground(lipgloss.Color("245"))
	stSel    = lipgloss.NewStyle().Reverse(true)
	stDim    = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	stErr    = lipgloss.NewStyle().Foreground(lipgloss.Color("196")).Bold(true)
	stOK     = lipgloss.NewStyle().Foreground(lipgloss.Color("42"))
	stWarn   = lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
	stBox    = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1)
)

// ---- messaggi ----

type tickMsg time.Time
type jobsMsg struct {
	jobs []store.Job
	err  error
}
type tasksMsg struct {
	tasks []service.TaskInfo
	err   error
}
type infoMsg struct {
	quota []service.QuotaInfo
	stats *service.StatsInfo
	err   error
}
type taskLogMsg struct {
	id  string
	log []string
}
type docsMsg struct {
	gen  int
	page *service.DocPage
	err  error
}
type docMsg struct {
	doc *service.DocDetail
	err error
}
type jobDetailMsg struct {
	jd  *service.JobDetail
	err error
}
type searchMsg struct {
	res *service.SearchResult
	err error
}
type actionMsg struct {
	text   string
	err    error
	selJob int64 // se >0, seleziona il job dopo l'aggiornamento
}
type estimateMsg struct {
	text string
	err  error
}

// ---- modello ----

type Model struct {
	be     service.Backend
	w, h   int
	sc     screen
	prev   screen
	status string
	errDlg string // finestra d'errore: si chiude con Invio

	jobs   []store.Job
	jcur   int
	tasks  []service.TaskInfo
	quota  []service.QuotaInfo
	stats  *service.StatsInfo
	detail *service.JobDetail

	// documenti
	dq      store.DocQuery
	dpage   *service.DocPage
	dcur    int
	dgen    int
	dfilter input
	dedit   bool
	doc     *service.DocDetail
	dscroll int

	// ricerca
	sq      input
	sres    *service.SearchResult
	scur    int
	sedit   bool
	sbusy   bool
	sjobFor string
	sview   int    // 0 STANDARD, 1 COMPLETE
	slimit  int    // indice in searchLimits
	sinfo   string // esito di stima o conteggio

	fm   *form // modulo aperto
	ask  *ask  // conferma in attesa (s/n)
	help bool  // finestra di aiuto

	// Remote: lavora su un server remoto (i percorsi delle cartelle di output
	// sono relativi alla sua radice; esportazioni e file si salvano qui).
	Remote  bool
	pendSel int64 // job da selezionare al prossimo aggiornamento

	logTask int
	logID   string
	log     []string

	// ordinamento degli elenchi e zone cliccabili delle intestazioni
	jsort, psort, ssort, tsort sortState
	hdrs                       []hdrZone

	dp *dirPicker // selettore di cartella aperto
}

func New(be service.Backend) *Model {
	return &Model{
		be: be, sq: newInput("Query", ""), dfilter: newInput("Filtro", ""),
		jsort: sortState{key: "id"}, psort: sortState{key: "label"}, tsort: sortState{key: "id"},
		dq: store.DocQuery{Sort: "-cited", Limit: 200}, sedit: true,
	}
}

func (m *Model) Init() tea.Cmd {
	return tea.Batch(m.loadJobs(), m.loadTasks(), m.loadInfo(), m.loadDocs(), tick())
}

func tick() tea.Cmd {
	return tea.Tick(1500*time.Millisecond, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// ctx: le chiamate sono brevi (i lavori lunghi sono task asincroni); il
// client remoto ha comunque un timeout proprio.
func (m *Model) ctx() context.Context { return context.Background() }

func (m *Model) loadJobs() tea.Cmd {
	return func() tea.Msg { j, err := m.be.Jobs(m.ctx()); return jobsMsg{j, err} }
}
func (m *Model) loadTasks() tea.Cmd {
	return func() tea.Msg { t, err := m.be.Tasks(m.ctx()); return tasksMsg{t, err} }
}
func (m *Model) loadInfo() tea.Cmd {
	return func() tea.Msg {
		q, err := m.be.Quota(m.ctx())
		if err != nil {
			return infoMsg{err: err}
		}
		s, err := m.be.Stats(m.ctx(), 0)
		return infoMsg{q, s, err}
	}
}
func (m *Model) loadTaskLog() tea.Cmd {
	if m.logTask >= len(m.tasks) {
		return nil
	}
	id := m.tasks[m.logTask].ID
	return func() tea.Msg {
		t, err := m.be.Task(m.ctx(), id)
		if err != nil {
			return nil
		}
		return taskLogMsg{id, t.Log}
	}
}
func (m *Model) loadDocs() tea.Cmd {
	m.dgen++
	gen, q := m.dgen, m.dq
	return func() tea.Msg { p, err := m.be.Docs(m.ctx(), q); return docsMsg{gen, p, err} }
}
func (m *Model) loadDoc(id string) tea.Cmd {
	return func() tea.Msg { d, err := m.be.Doc(m.ctx(), id); return docMsg{d, err} }
}
func (m *Model) loadJobDetail(id int64) tea.Cmd {
	return func() tea.Msg { d, err := m.be.Job(m.ctx(), id); return jobDetailMsg{d, err} }
}

func (m *Model) startTask(r service.TaskReq, what string) tea.Cmd {
	return func() tea.Msg {
		_, err := m.be.StartTask(m.ctx(), r)
		if err != nil {
			return actionMsg{err: err}
		}
		return actionMsg{text: what + " avviato"}
	}
}

// ---- update ----

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = v.Width, v.Height
	case tickMsg:
		cmds := []tea.Cmd{tick(), m.loadJobs(), m.loadTasks()}
		if m.sc == scInfo {
			cmds = append(cmds, m.loadInfo(), m.loadTaskLog())
		}
		if m.sc == scJobDetail && m.detail != nil {
			cmds = append(cmds, m.loadJobDetail(m.detail.Job.ID))
		}
		return m, tea.Batch(cmds...)
	case jobsMsg:
		if v.err == nil {
			var prev int64
			if j := m.selJob(); j != nil {
				prev = j.ID
			}
			m.jobs = v.jobs
			sortBy(m.jobs, m.jsort, jobCmp)
			for i, j := range m.jobs { // la selezione segue il job, non la riga
				if j.ID == prev {
					m.jcur = i
				}
			}
			if m.pendSel > 0 { // dopo una creazione: seleziona il nuovo job
				for i, j := range m.jobs {
					if j.ID == m.pendSel {
						m.jcur = i
					}
				}
				m.pendSel = 0
			}
			if m.jcur >= len(m.jobs) {
				m.jcur = max(0, len(m.jobs)-1)
			}
		} else {
			m.status = stErr.Render("job: " + v.err.Error())
		}
	case tasksMsg:
		if v.err == nil {
			prev := ""
			if m.logTask < len(m.tasks) {
				prev = m.tasks[m.logTask].ID
			}
			m.tasks = v.tasks
			sortBy(m.tasks, m.tsort, taskCmp)
			for i, t := range m.tasks {
				if t.ID == prev {
					m.logTask = i
				}
			}
			if m.logTask >= len(m.tasks) {
				m.logTask = max(0, len(m.tasks)-1)
			}
		}
	case taskLogMsg:
		if m.logTask < len(m.tasks) && m.tasks[m.logTask].ID == v.id {
			m.logID, m.log = v.id, v.log
		}
	case infoMsg:
		if v.err == nil {
			m.quota, m.stats = v.quota, v.stats
		}
	case docsMsg:
		if v.gen != m.dgen {
			break // risposta superata da una richiesta più recente
		}
		if v.err != nil {
			m.errDlg = "Documenti: " + v.err.Error()
			break
		}
		m.dpage = v.page
		if m.dcur >= len(m.dpage.Docs) {
			m.dcur = max(0, len(m.dpage.Docs)-1)
		}
	case docMsg:
		if v.err != nil {
			m.errDlg = "Documento: " + v.err.Error()
			break
		}
		m.doc, m.dscroll = v.doc, 0
		m.prev, m.sc = m.sc, scDocDetail
	case jobDetailMsg:
		if v.err != nil {
			if m.sc == scJobDetail {
				m.errDlg = "Job: " + v.err.Error()
				m.sc = scJobs
			}
			break
		}
		m.detail = v.jd
		sortBy(m.detail.Parts, m.psort, partCmp)
		if m.sc != scJobDetail {
			m.sc = scJobDetail
		}
	case searchMsg:
		m.sbusy = false
		if v.err != nil {
			m.errDlg = "Ricerca: " + v.err.Error()
			break
		}
		m.sres, m.scur, m.sedit = v.res, 0, false
		m.sortSearch()
		m.scur = 0
		m.sjobFor = strings.TrimSpace(m.sq.String())
	case actionMsg:
		if v.err != nil {
			m.errDlg = v.err.Error()
		} else {
			m.status = stOK.Render(v.text)
		}
		if v.selJob > 0 {
			m.pendSel = v.selJob
		}
		cmds := []tea.Cmd{m.loadJobs(), m.loadTasks()}
		if m.sc == scJobDetail && m.detail != nil {
			cmds = append(cmds, m.loadJobDetail(m.detail.Job.ID))
		}
		return m, tea.Batch(cmds...)
	case askMsg:
		m.confirmThen(v.msg, v.yes)
	case wizInfoMsg:
		if m.fm == v.f && m.fm.step == v.step {
			m.fm.info = v.text
		}
	case dirListMsg:
		return m, m.dirLoaded(v)
	case estimateMsg:
		m.sbusy = false
		if v.err != nil {
			m.errDlg = "Stima: " + v.err.Error()
			break
		}
		m.sinfo = v.text
	case tea.MouseMsg:
		return m.mouse(v)
	case tea.KeyMsg:
		return m.key(v)
	}
	return m, nil
}

func (m *Model) key(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.errDlg != "" { // finestra d'errore: Invio/Esc la chiude
		if k.Type == tea.KeyEnter || k.Type == tea.KeyEsc || k.String() == " " {
			m.errDlg = ""
		}
		return m, nil
	}
	if m.help {
		m.help = false
		return m, nil
	}
	if m.ask != nil {
		return m.askKey(k)
	}
	if m.dp != nil {
		return m.dirKey(k)
	}
	if m.fm != nil {
		return m.formKeySpec(k)
	}
	if m.sc == scDocs && m.dedit {
		return m.docFilterKey(k)
	}
	if m.sc == scSearch && m.sedit {
		return m.searchKey(k)
	}
	switch k.String() {
	case "ctrl+c", "q":
		if k.String() == "q" && (m.sc == scJobDetail || m.sc == scDocDetail) {
			break
		}
		return m.quit()
	case "?":
		m.help = true
		return m, nil
	case "1", "2", "3", "4":
		m.sc = screen(k.String()[0] - '1')
		m.status = ""
		if m.sc == scInfo {
			return m, tea.Batch(m.loadInfo(), m.loadTaskLog())
		}
		return m, nil
	case "tab":
		if m.sc <= scInfo {
			m.sc = (m.sc + 1) % 4
		}
		return m, nil
	}
	switch m.sc {
	case scJobs:
		return m.jobsKey(k)
	case scJobDetail:
		switch k.String() {
		case "esc", "q", "backspace":
			m.sc = scJobs
		case "s", "S":
			cmd, _ := m.sortKey("parts", k.String())
			return m, cmd
		default:
			if m.detail != nil {
				j := m.detail.Job
				return m.jobAction(k.String(), &j)
			}
		}
	case scDocs:
		return m.docsKey(k)
	case scDocDetail:
		switch k.String() {
		case "esc", "q", "backspace":
			m.sc = m.prev
		case "down", "j":
			m.dscroll++
		case "up", "k":
			m.dscroll = max(0, m.dscroll-1)
		case "pgdown", " ":
			m.dscroll += max(1, m.h-6)
		case "pgup":
			m.dscroll = max(0, m.dscroll-(m.h-6))
		case "home", "g":
			m.dscroll = 0
		case "s":
			if m.doc != nil {
				m.saveFileForm(m.doc)
			}
		}
	case scSearch:
		return m.searchResKey(k)
	case scInfo:
		return m.infoKey(k)
	}
	return m, nil
}

func (m *Model) selJob() *store.Job {
	if m.jcur < len(m.jobs) {
		return &m.jobs[m.jcur]
	}
	return nil
}

func (m *Model) jobsKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	j := m.selJob()
	switch k.String() {
	case "down", "j":
		m.jcur = min(m.jcur+1, max(0, len(m.jobs)-1))
	case "up", "k":
		m.jcur = max(0, m.jcur-1)
	case "home", "g":
		m.jcur = 0
	case "end", "G":
		m.jcur = max(0, len(m.jobs)-1)
	case "enter":
		if j != nil {
			return m, m.loadJobDetail(j.ID)
		}
	case "n":
		m.jobWizard(wizNew, nil, "")
	case "r":
		return m, m.loadJobs()
	case "s", "S":
		cmd, _ := m.sortKey("jobs", k.String())
		return m, cmd
	default:
		if j != nil {
			return m.jobAction(k.String(), j)
		}
	}
	return m, nil
}

// jobAction: azioni su un job, dalla lista o dal dettaglio.
func (m *Model) jobAction(key string, j *store.Job) (tea.Model, tea.Cmd) {
	switch key {
	case "x":
		return m, m.startTask(service.TaskReq{Kind: service.TaskJobRun, JobID: j.ID}, fmt.Sprintf("job %d", j.ID))
	case "m":
		m.jobWizard(wizEdit, j, "")
	case "c":
		m.jobWizard(wizDup, j, "")
	case "R":
		id := j.ID
		m.confirmThen(fmt.Sprintf("Rieseguire il job %d dall'inizio (i documenti già trovati restano)?", id), func() tea.Msg {
			if err := m.be.ResetJob(m.ctx(), id); err != nil {
				return actionMsg{err: err}
			}
			if _, err := m.be.StartTask(m.ctx(), service.TaskReq{Kind: service.TaskJobRun, JobID: id}); err != nil {
				return actionMsg{err: err}
			}
			return actionMsg{text: fmt.Sprintf("job %d rieseguito dall'inizio", id)}
		})
	case "e":
		m.enrichForm(j)
	case "f":
		m.fetchForm(j)
	case "o":
		m.outDirForm(j)
	case "w":
		m.exportForm(j)
	case "F":
		m.jobFormatsForm(j)
	case "d":
		id := j.ID
		m.confirmThen(fmt.Sprintf("Eliminare il job %d (i documenti restano)?", id), func() tea.Msg {
			if err := m.be.DeleteJob(m.ctx(), id); err != nil {
				return actionMsg{err: err}
			}
			return actionMsg{text: fmt.Sprintf("job %d eliminato", id)}
		})
		if m.sc == scJobDetail {
			m.sc = scJobs
		}
	}
	return m, nil
}

// quit: con task in corso in locale chiede conferma (uscendo si interrompono,
// riprendibili); con un server remoto i task continuano sul server.
func (m *Model) quit() (tea.Model, tea.Cmd) {
	n := 0
	for _, t := range m.tasks {
		if t.Status == service.TaskRunning {
			n++
		}
	}
	if n > 0 && !m.Remote {
		m.confirmThen(fmt.Sprintf("%d task in corso: uscendo vengono interrotti (lo stato è salvato, si riprendono). Uscire?", n), tea.Quit)
		return m, nil
	}
	return m, tea.Quit
}

// mouse: rotella per scorrere, clic sulle schede.
func (m *Model) mouse(v tea.MouseMsg) (tea.Model, tea.Cmd) {
	if m.fm != nil || m.ask != nil || m.errDlg != "" || m.help || m.dp != nil {
		return m, nil
	}
	if v.Button == tea.MouseButtonLeft && v.Action == tea.MouseActionPress {
		for _, z := range m.hdrs {
			if z.y != v.Y || z.y >= bodyTop+m.bodyRoom() { // solo intestazioni visibili
				continue
			}
			for i, x := range z.xs {
				if v.X >= x[0] && v.X < x[1] && z.keys[i] != "" {
					cols := visibleCols(m.colsOf(z.list), m.w)
					return m, m.applySort(z.list, clickSort(cols, m.sortOf(z.list), z.keys[i]))
				}
			}
		}
	}
	switch {
	case v.Button == tea.MouseButtonWheelUp:
		return m.key(tea.KeyMsg{Type: tea.KeyUp})
	case v.Button == tea.MouseButtonWheelDown:
		return m.key(tea.KeyMsg{Type: tea.KeyDown})
	case v.Button == tea.MouseButtonLeft && v.Action == tea.MouseActionPress && v.Y == 1:
		x := 0
		for i, n := range tabNames {
			w := lipgloss.Width(stTabOff.Render(fmt.Sprintf("%d %s", i+1, n)))
			if v.X >= x && v.X < x+w {
				return m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{rune('1' + i)}})
			}
			x += w
		}
	}
	return m, nil
}
