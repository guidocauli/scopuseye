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

func atoiOr0(s string) (int, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	return strconv.Atoi(s)
}

// ---- documenti ----

func (m *Model) docFilterKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.Type {
	case tea.KeyEsc:
		m.dedit = false
	case tea.KeyTab:
		m.dedit = false
		m.sc = (m.sc + 1) % 4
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
	case "J": // filtro per job: tutti, poi ogni job in ordine
		next := int64(0)
		for i, j := range m.jobs {
			if j.ID == m.dq.JobID && i+1 < len(m.jobs) {
				next = m.jobs[i+1].ID
			}
		}
		if m.dq.JobID == 0 && len(m.jobs) > 0 {
			next = m.jobs[0].ID
		}
		m.dq.JobID, m.dq.Offset, m.dcur = next, 0, 0
		return m, m.loadDocs()
	case "w":
		var j *store.Job
		for i := range m.jobs {
			if m.jobs[i].ID == m.dq.JobID {
				j = &m.jobs[i]
			}
		}
		m.exportForm(j)
	case "home", "g":
		m.dcur = 0
	case "end", "G":
		m.dcur = max(0, n-1)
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
		m.sedit = false // esce dalla modifica anche senza risultati
	case tea.KeyTab:
		m.sedit = false
		m.sc = (m.sc + 1) % 4
	case tea.KeyEnter:
		q := strings.TrimSpace(m.sq.String())
		if q == "" || m.sbusy {
			return m, nil
		}
		m.sbusy, m.sinfo = true, ""
		view, limit := searchViews[m.sview], searchLimits[m.slimit]
		return m, func() tea.Msg {
			r, err := m.be.Search(m.ctx(), service.SearchReq{Query: q, View: view, Limit: limit})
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
	case "home", "g":
		m.scur = 0
	case "end", "G":
		m.scur = max(0, n-1)
	case "down", "j":
		m.scur = min(m.scur+1, max(0, n-1))
	case "up", "k":
		m.scur = max(0, m.scur-1)
	case "n": // trasforma la ricerca in job per l'estrazione completa
		if m.sjobFor != "" {
			m.openForm(m.sjobFor, "")
			m.sc = scJobs
		}
	case "enter":
		if m.sres != nil && m.scur < n {
			m.docFromSearch(m.sres.Docs[m.scur])
		}
	case "v":
		m.sview = (m.sview + 1) % len(searchViews)
	case "l":
		m.slimit = (m.slimit + 1) % len(searchLimits)
	case "e":
		q := strings.TrimSpace(m.sq.String())
		if q == "" || m.sbusy {
			break
		}
		m.sbusy = true
		view := searchViews[m.sview]
		return m, func() tea.Msg {
			e, err := m.be.Estimate(m.ctx(), service.EstimateReq{Query: q, View: view})
			if err != nil {
				return estimateMsg{err: err}
			}
			t := fmt.Sprintf("%d risultati. Estrazione (%s): ~%d chiamate, %.1f settimane di quota Search. Arricchimento: ~%d chiamate, %.1f settimane.",
				e.Total, view, e.SearchCalls, e.SearchWeeks, e.EnrichCalls, e.EnrichWeeks)
			if n := e.QuotaNote(); n != "" {
				t += " Nota: " + n + "."
			}
			return estimateMsg{text: t}
		}
	}
	return m, nil
}

var (
	searchViews  = []string{"STANDARD", "COMPLETE"}
	searchLimits = []int{25, 100, 200}
)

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
