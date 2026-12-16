// Package tui è l'interfaccia testuale di scopuseye (Bubble Tea). Lavora su
// service.Backend: locale o remota è indifferente.
package tui

import (
	"context"
	"fmt"
	"strconv"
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
	text string
	err  error
	// refresh dei dati dopo l'azione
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

	// form nuovo job
	form    []input
	formOn  bool
	formIdx int

	confirm string // "del:<id>"

	logTask int
	logID   string
	log     []string
}

func New(be service.Backend) *Model {
	return &Model{
		be: be, sq: newInput("Query", ""), dfilter: newInput("Filtro", ""),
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
			m.jobs = v.jobs
			if m.jcur >= len(m.jobs) {
				m.jcur = max(0, len(m.jobs)-1)
			}
		} else {
			m.status = stErr.Render("job: " + v.err.Error())
		}
	case tasksMsg:
		if v.err == nil {
			m.tasks = v.tasks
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
		m.sjobFor = strings.TrimSpace(m.sq.String())
	case actionMsg:
		if v.err != nil {
			m.errDlg = v.err.Error()
		} else {
			m.status = stOK.Render(v.text)
		}
		return m, tea.Batch(m.loadJobs(), m.loadTasks())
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
	if m.confirm != "" {
		id, _ := strconv.ParseInt(strings.TrimPrefix(m.confirm, "del:"), 10, 64)
		m.confirm = ""
		if k.String() == "s" || k.String() == "y" {
			return m, func() tea.Msg {
				if err := m.be.DeleteJob(m.ctx(), id); err != nil {
					return actionMsg{err: err}
				}
				return actionMsg{text: fmt.Sprintf("job %d eliminato", id)}
			}
		}
		m.status = "annullato"
		return m, nil
	}
	if m.formOn {
		return m.formKey(k)
	}
	if m.sc == scDocs && m.dedit {
		return m.docFilterKey(k)
	}
	if m.sc == scSearch && m.sedit {
		return m.searchKey(k)
	}
	switch k.String() {
	case "ctrl+c", "q":
		if m.sc == scJobDetail || m.sc == scDocDetail {
			break
		}
		return m, tea.Quit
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
	case "enter":
		if j != nil {
			return m, m.loadJobDetail(j.ID)
		}
	case "n":
		m.openForm("", "")
	case "x":
		if j != nil {
			return m, m.jobTask(service.TaskJobRun, j, "job")
		}
	case "e":
		if j != nil {
			return m, m.jobTask(service.TaskEnrich, j, "arricchimento")
		}
	case "f":
		if j != nil {
			return m, m.jobTask(service.TaskFetch, j, "download full text")
		}
	case "d":
		if j != nil {
			m.confirm = fmt.Sprintf("del:%d", j.ID)
			m.status = stWarn.Render(fmt.Sprintf("Eliminare il job %d (i documenti restano)? s/n", j.ID))
		}
	case "r":
		return m, m.loadJobs()
	}
	return m, nil
}
