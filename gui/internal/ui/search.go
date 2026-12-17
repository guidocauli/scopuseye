package ui

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"github.com/guidocauli/scopuseye/internal/listsort"
	"github.com/guidocauli/scopuseye/internal/service"
)

type searchTab struct {
	a     *App
	query *widget.Entry
	view  *widget.Select
	limit *widget.Entry
	info  *widget.Label
	table *widget.Table
	res   *service.SearchResult
	last  string // query dell'ultimo risultato mostrato
	busy  bool
	bJob  *widget.Button
	btns  []*widget.Button
	sort  *tableSorter
}

func newSearchTab(a *App) *searchTab { return &searchTab{a: a} }

var searchCols = []gcol{
	{Title: "Anno", Key: "year", W: 70, Desc0: true},
	{Title: "Citazioni", Key: "cited", W: 95, Desc0: true},
	{Title: "Primo autore", Key: "creator", W: 150},
	{Title: "Titolo", Key: "title", W: 500},
	{Title: "Fonte", Key: "source", W: 220},
}

func (t *searchTab) content() fyne.CanvasObject {
	t.query = widget.NewMultiLineEntry()
	t.query.Wrapping = fyne.TextWrapWord
	t.query.SetMinRowsVisible(3)
	t.query.SetPlaceHolder(`Query Scopus, es.: TITLE-ABS-KEY("machine learning") AND AFFILCOUNTRY(Italy) AND PUBYEAR > 2019`)
	t.view = widget.NewSelect([]string{"STANDARD", "COMPLETE"}, nil)
	t.view.SetSelected("STANDARD")
	t.limit = widget.NewEntry()
	t.limit.SetText("25")
	t.info = widget.NewLabel("")
	t.info.Wrapping = fyne.TextWrapWord

	t.table = widget.NewTableWithHeaders(
		func() (int, int) {
			if t.res == nil {
				return 0, len(searchCols)
			}
			return len(t.res.Docs), len(searchCols)
		},
		func() fyne.CanvasObject { l := widget.NewLabel(""); l.Truncation = fyne.TextTruncateEllipsis; return l },
		func(id widget.TableCellID, o fyne.CanvasObject) {
			l := o.(*widget.Label)
			if t.res == nil || id.Row >= len(t.res.Docs) {
				l.SetText("")
				return
			}
			d := t.res.Docs[id.Row]
			l.SetText([]string{strconv.Itoa(d.Year), strconv.Itoa(d.CitedBy), d.Creator, d.Title, d.Source}[id.Col])
		})
	// senza un ordinamento scelto restano nell'ordine restituito da Scopus
	t.sort = t.a.newTableSorter("search", t.table, searchCols, "", false)
	t.sort.OnSort = func() { t.sortRes(); t.table.Refresh() }
	t.table.OnSelected = func(id widget.TableCellID) {
		if t.res != nil && id.Row >= 0 && id.Row < len(t.res.Docs) {
			t.a.showDoc(&service.DocDetail{Doc: t.res.Docs[id.Row]})
		}
		t.table.UnselectAll()
	}

	bSearch := widget.NewButton("Cerca", func() { t.run(false) })
	bSearch.Importance = widget.HighImportance
	bCount := widget.NewButton("Solo conteggio", func() { t.run(true) })
	bEst := widget.NewButton("Stima", t.estimate)
	t.bJob = widget.NewButton("Crea job da questa query…", func() {
		if q := strings.TrimSpace(t.query.Text); q != "" {
			t.a.jobWizard(wizNew, nil, q)
		}
	})
	t.btns = []*widget.Button{bSearch, bCount, bEst}
	top := container.NewBorder(nil, nil, nil, nil, container.NewVBox(
		t.query,
		container.NewHScroll(container.NewHBox(widget.NewLabel("Vista"), t.view, widget.NewLabel("Risultati da mostrare"), fixedW(t.limit, 80),
			bSearch, bCount, bEst, t.bJob)),
		t.info,
	))
	return container.NewBorder(top, nil, nil, nil, t.sort.View())
}

func (t *searchTab) setBusy(b bool) {
	t.busy = b
	for _, x := range t.btns {
		if b {
			x.Disable()
		} else {
			x.Enable()
		}
	}
}

func (t *searchTab) run(countOnly bool) {
	q := strings.TrimSpace(t.query.Text)
	if q == "" {
		t.a.showError(fmt.Errorf("scrivi una query"))
		return
	}
	n := 25
	if s := strings.TrimSpace(t.limit.Text); s != "" {
		v, err := strconv.Atoi(s)
		if err != nil || v < 1 {
			t.a.showError(fmt.Errorf("risultati da mostrare: %q non è un numero valido", s))
			return
		}
		n = v
	}
	if t.busy {
		return
	}
	t.setBusy(true)
	t.info.SetText("Ricerca in corso…")
	r := service.SearchReq{Query: q, View: t.view.Selected, Limit: n, CountOnly: countOnly}
	t.a.bg(func() func() {
		res, err := t.a.B.Search(context.Background(), r)
		return func() {
			t.setBusy(false)
			if err != nil {
				t.info.SetText("")
				t.a.showError(err)
				return
			}
			if countOnly {
				t.info.SetText(fmt.Sprintf("%d risultati totali.", res.Total))
				return
			}
			t.res, t.last = res, q
			t.sortRes()
			t.table.Refresh()
			t.info.SetText(fmt.Sprintf("%d risultati totali, mostrati %d. Seleziona una riga per il dettaglio; «Crea job» per estrarli tutti.", res.Total, len(res.Docs)))
		}
	})
}

func (t *searchTab) estimate() {
	q := strings.TrimSpace(t.query.Text)
	if q == "" {
		t.a.showError(fmt.Errorf("scrivi una query"))
		return
	}
	if t.busy {
		return
	}
	t.setBusy(true)
	t.info.SetText("Stima in corso…")
	view := t.view.Selected
	t.a.bg(func() func() {
		e, err := t.a.B.Estimate(context.Background(), service.EstimateReq{Query: q, View: view})
		return func() {
			t.setBusy(false)
			if err != nil {
				t.info.SetText("")
				t.a.showError(err)
				return
			}
			t.info.SetText(fmt.Sprintf("%d risultati. Ricerca: %d chiamate (~%.1f settimane di quota, %d/settimana). Arricchimento: %d chiamate (~%.1f settimane, %d/settimana).",
				e.Total, e.SearchCalls, e.SearchWeeks, e.SearchQuotaWeek, e.EnrichCalls, e.EnrichWeeks, e.EnrichQuotaWeek) + noteSuffix(e.QuotaNote()))
		}
	})
}

func noteSuffix(n string) string {
	if n == "" {
		return ""
	}
	return " Nota: " + n + "."
}

func (t *searchTab) sortRes() {
	if t.res != nil {
		listsort.Sort(t.res.Docs, t.sort.Key, t.sort.Desc, listsort.Docs)
	}
}
