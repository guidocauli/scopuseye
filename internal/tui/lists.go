package tui

import (
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/guidocauli/scopuseye/internal/listsort"
	"github.com/guidocauli/scopuseye/internal/model"
	"github.com/guidocauli/scopuseye/internal/service"
	"github.com/guidocauli/scopuseye/internal/store"
)

// ---- colonne ----

func jobCols() []col {
	return []col{
		{title: "ID", key: "id", w: 5, right: true},
		{title: "STATO", key: "status", w: 13, style: statusCell},
		{title: "AVANZAMENTO", key: "progress", w: 15, desc0: true},
		{title: "PARTI", key: "parts", w: 7},
		{title: "NOME / QUERY", key: "name"},
		{title: "AGGIORNATO", key: "updated", w: 11, desc0: true, minW: 100},
	}
}

var partCols = []col{
	{title: "PARTE", key: "label", w: 14},
	{title: "SCARICATI", key: "fetched", w: 10, right: true, desc0: true},
	{title: "TOTALE", key: "total", w: 10, right: true, desc0: true},
	{title: "AVANZAMENTO", key: "progress", w: 32, desc0: true},
}

var docCols = []col{
	{title: "✓", key: "enriched", w: 1, desc0: true},
	{title: "ANNO", key: "year", w: 5, desc0: true},
	{title: "CIT.", key: "cited", w: 6, right: true, desc0: true},
	{title: "PRIMO AUTORE", key: "creator", w: 16},
	{title: "TITOLO", key: "title"},
	{title: "FONTE", key: "source", w: 24, minW: 110},
}

var searchCols = []col{
	{title: "ANNO", key: "year", w: 5, desc0: true},
	{title: "CIT.", key: "cited", w: 6, right: true, desc0: true},
	{title: "PRIMO AUTORE", key: "creator", w: 16},
	{title: "TITOLO", key: "title"},
	{title: "FONTE", key: "source", w: 24, minW: 110},
}

var taskCols = []col{
	{title: "TASK", key: "id", w: 6},
	{title: "TIPO", key: "kind", w: 8},
	{title: "JOB", key: "job", w: 4, right: true},
	{title: "STATO", key: "status", w: 12},
	{title: "AVVIATO", key: "started", w: 11, desc0: true},
	{title: "ESITO", key: "summary"},
}

// ---- confronti (comuni con la GUI) ----

var (
	jobCmp  = listsort.Jobs
	partCmp = listsort.Parts
	docCmp  = listsort.Docs
	taskCmp = listsort.Tasks
)

// statusCell colora una cella di stato già allineata.
func statusCell(s string) string {
	switch strings.TrimSpace(s) {
	case "done":
		return stOK.Render(s)
	case "error":
		return stErr.Render(s)
	case "paused_quota", "paused":
		return stWarn.Render(s)
	}
	return s
}

func jobLabel(j store.Job) string { return listsort.JobLabel(j) }

// ---- applicazione mantenendo la selezione ----

func (m *Model) sortJobs() {
	var id int64
	if j := m.selJob(); j != nil {
		id = j.ID
	}
	sortBy(m.jobs, m.jsort, jobCmp)
	if i := slices.IndexFunc(m.jobs, func(j store.Job) bool { return j.ID == id }); i >= 0 {
		m.jcur = i
	}
}

func (m *Model) sortTasks() {
	id := ""
	if m.logTask < len(m.tasks) {
		id = m.tasks[m.logTask].ID
	}
	sortBy(m.tasks, m.tsort, taskCmp)
	if i := slices.IndexFunc(m.tasks, func(t service.TaskInfo) bool { return t.ID == id }); i >= 0 {
		m.logTask = i
	}
}

func (m *Model) sortSearch() {
	if m.sres == nil {
		return
	}
	eid := ""
	if m.scur < len(m.sres.Docs) {
		eid = m.sres.Docs[m.scur].EID
	}
	sortBy(m.sres.Docs, m.ssort, docCmp)
	if i := slices.IndexFunc(m.sres.Docs, func(d model.Document) bool { return d.EID == eid }); i >= 0 {
		m.scur = i
	}
}

// applySort applica un nuovo ordinamento all'elenco indicato.
func (m *Model) applySort(list string, st sortState) tea.Cmd {
	switch list {
	case "jobs":
		m.jsort = st
		m.sortJobs()
	case "parts":
		m.psort = st
		if m.detail != nil {
			sortBy(m.detail.Parts, m.psort, partCmp)
		}
	case "search":
		m.ssort = st
		m.sortSearch()
	case "tasks":
		m.tsort = st
		m.sortTasks()
		m.log = nil
		return m.loadTaskLog()
	case "docs":
		m.dq.Sort, m.dq.Offset, m.dcur = st.docKey(), 0, 0
		return m.loadDocs()
	}
	m.status = "ordine: " + sortLabel(m.colsOf(list), st)
	return nil
}

func (m *Model) colsOf(list string) []col {
	switch list {
	case "jobs":
		return jobCols()
	case "parts":
		return partCols
	case "search":
		return searchCols
	case "tasks":
		return taskCols
	case "docs":
		return docCols
	}
	return nil
}

func (m *Model) sortOf(list string) sortState {
	switch list {
	case "jobs":
		return m.jsort
	case "parts":
		return m.psort
	case "search":
		return m.ssort
	case "tasks":
		return m.tsort
	case "docs":
		return docSort(m.dq.Sort)
	}
	return sortState{}
}

// sortKey gestisce s (colonna successiva) e S (verso opposto).
func (m *Model) sortKey(list, key string) (tea.Cmd, bool) {
	cols := visibleCols(m.colsOf(list), m.w)
	st := m.sortOf(list)
	switch key {
	case "s":
		return m.applySort(list, nextSort(cols, st)), true
	case "S":
		if st.key == "" {
			return m.applySort(list, nextSort(cols, st)), true
		}
		return m.applySort(list, sortState{key: st.key, desc: !st.desc}), true
	}
	return nil, false
}

func fmtProgress(fetched, total int) string {
	if total <= 0 {
		return fmt.Sprintf("%d/?", fetched)
	}
	return fmt.Sprintf("%d/%d", fetched, total)
}
