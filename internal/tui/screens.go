package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/guidocauli/scopuseye/internal/service"
	"github.com/guidocauli/scopuseye/internal/store"
)

func (m *Model) jobTask(kind string, j *store.Job, what string) tea.Cmd {
	r := service.TaskReq{Kind: kind, JobID: j.ID}
	if kind == service.TaskFetch {
		r.Formats = []string{"pdf"}
	}
	return m.startTask(r, what)
}

// ---- form nuovo job ----

func (m *Model) openForm(query, name string) {
	m.form = []input{newInput("Query Scopus", query), newInput("Nome", name), newInput("Dal anno (vuoto = tutti)", ""),
		newInput("Al anno", ""), newInput("Vista (STANDARD|COMPLETE)", "COMPLETE"),
		newInput("Cartella di output (vuota = predefinita)", "")}
	m.formOn, m.formIdx = true, 0
}

func (m *Model) formKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.Type {
	case tea.KeyEsc:
		m.formOn = false
		return m, nil
	case tea.KeyTab, tea.KeyDown:
		m.formIdx = (m.formIdx + 1) % len(m.form)
		return m, nil
	case tea.KeyShiftTab, tea.KeyUp:
		m.formIdx = (m.formIdx + len(m.form) - 1) % len(m.form)
		return m, nil
	case tea.KeyEnter:
		if m.formIdx < len(m.form)-1 {
			m.formIdx++
			return m, nil
		}
		return m.submitForm()
	}
	m.form[m.formIdx].handle(k)
	return m, nil
}

func atoiOr0(s string) (int, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	return strconv.Atoi(s)
}

func (m *Model) submitForm() (tea.Model, tea.Cmd) {
	yf, e1 := atoiOr0(m.form[2].String())
	yt, e2 := atoiOr0(m.form[3].String())
	if e1 != nil || e2 != nil {
		m.errDlg = "Gli anni devono essere numeri"
		return m, nil
	}
	req := service.NewJobReq{Query: strings.TrimSpace(m.form[0].String()), Name: strings.TrimSpace(m.form[1].String()),
		View: strings.TrimSpace(m.form[4].String()), Split: "none", YearFrom: yf, YearTo: yt,
		OutputDir: strings.TrimSpace(m.form[5].String())}
	if yf > 0 && yt > 0 {
		req.Split = "year"
	}
	m.formOn = false
	return m, func() tea.Msg {
		id, err := m.be.NewJob(m.ctx(), req)
		if err != nil {
			return actionMsg{err: err}
		}
		return actionMsg{text: fmt.Sprintf("job %d creato: premi x per avviarlo", id)}
	}
}

// ---- documenti ----

func (m *Model) docFilterKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.Type {
	case tea.KeyEsc:
		m.dedit = false
	case tea.KeyEnter:
		m.dedit = false
		m.dq.Text, m.dq.Offset = strings.TrimSpace(m.dfilter.String()), 0
		return m, m.loadDocs()
	default:
		m.dfilter.handle(k)
	}
	return m, nil
}

var sorts = []string{"-cited", "cited", "-year", "year", "title"}

func (m *Model) docsKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	n := 0
	if m.dpage != nil {
		n = len(m.dpage.Docs)
	}
	switch k.String() {
	case "down", "j":
		m.dcur = min(m.dcur+1, max(0, n-1))
	case "up", "k":
		m.dcur = max(0, m.dcur-1)
	case "/":
		m.dedit = true
	case "s":
		i := 0
		for j, s := range sorts {
			if s == m.dq.Sort {
				i = j
			}
		}
		m.dq.Sort, m.dq.Offset, m.dcur = sorts[(i+1)%len(sorts)], 0, 0
		return m, m.loadDocs()
	case "p":
		m.dq.HasPDF = map[string]string{"": "yes", "yes": "no", "no": ""}[m.dq.HasPDF]
		m.dq.Offset, m.dcur = 0, 0
		return m, m.loadDocs()
	case "a":
		m.dq.Enriched = map[string]string{"": "yes", "yes": "no", "no": ""}[m.dq.Enriched]
		m.dq.Offset, m.dcur = 0, 0
		return m, m.loadDocs()
	case "c":
		m.dq.MinCited = map[int]int{0: 10, 10: 100, 100: 1000}[m.dq.MinCited]
		m.dq.Offset, m.dcur = 0, 0
		return m, m.loadDocs()
	case "pgdown", "right":
		if m.dpage != nil && m.dq.Offset+m.dq.Limit < m.dpage.Total {
			m.dq.Offset += m.dq.Limit
			m.dcur = 0
			return m, m.loadDocs()
		}
	case "pgup", "left":
		if m.dq.Offset > 0 {
			m.dq.Offset = max(0, m.dq.Offset-m.dq.Limit)
			m.dcur = 0
			return m, m.loadDocs()
		}
	case "x":
		m.dq = store.DocQuery{Sort: "-cited", Limit: m.dq.Limit}
		m.dfilter = newInput("Filtro", "")
		m.dcur = 0
		return m, m.loadDocs()
	case "enter":
		if m.dpage != nil && n > 0 {
			return m, m.loadDoc(m.dpage.Docs[m.dcur].EID)
		}
	case "r":
		return m, m.loadDocs()
	}
	return m, nil
}

// ---- ricerca ----

func (m *Model) searchKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.Type {
	case tea.KeyEsc:
		if m.sres != nil {
			m.sedit = false
		}
	case tea.KeyEnter:
		q := strings.TrimSpace(m.sq.String())
		if q == "" || m.sbusy {
			return m, nil
		}
		m.sbusy = true
		return m, func() tea.Msg {
			r, err := m.be.Search(m.ctx(), service.SearchReq{Query: q, Limit: 25})
			return searchMsg{r, err}
		}
	default:
		m.sq.handle(k)
	}
	return m, nil
}

func (m *Model) searchResKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	n := 0
	if m.sres != nil {
		n = len(m.sres.Docs)
	}
	switch k.String() {
	case "/", "i":
		m.sedit = true
	case "down", "j":
		m.scur = min(m.scur+1, max(0, n-1))
	case "up", "k":
		m.scur = max(0, m.scur-1)
	case "n": // trasforma la ricerca in job per l'estrazione completa
		if m.sjobFor != "" {
			m.openForm(m.sjobFor, "")
			m.sc = scJobs
		}
	}
	return m, nil
}

// ---- stato ----

func (m *Model) infoKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "down", "j":
		m.logTask = min(m.logTask+1, max(0, len(m.tasks)-1))
		m.log = nil
		return m, m.loadTaskLog()
	case "up", "k":
		m.logTask = max(0, m.logTask-1)
		m.log = nil
		return m, m.loadTaskLog()
	case "c":
		if m.logTask < len(m.tasks) && m.tasks[m.logTask].Status == service.TaskRunning {
			id := m.tasks[m.logTask].ID
			return m, func() tea.Msg {
				if err := m.be.CancelTask(m.ctx(), id); err != nil {
					return actionMsg{err: err}
				}
				return actionMsg{text: "annullamento richiesto"}
			}
		}
	case "u":
		return m, func() tea.Msg {
			if err := m.be.ForgetQuota(m.ctx()); err != nil {
				return actionMsg{err: err}
			}
			return actionMsg{text: "stato delle quote azzerato"}
		}
	case "r":
		return m, m.loadInfo()
	}
	return m, nil
}

func fmtTime(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Local().Format("02/01 15:04")
}
