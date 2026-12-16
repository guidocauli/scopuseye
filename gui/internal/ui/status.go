package ui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync/atomic"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"github.com/guidocauli/scopuseye/internal/service"
)

type statusTab struct {
	a      *App
	quota  *widget.Label
	stats  *widget.Label
	tasks  []service.TaskInfo
	selID  string
	table  *widget.Table
	log    *widget.Label
	bCan   *widget.Button
	tbusy  atomic.Bool
	ibusy  atomic.Bool
	lbusy  atomic.Bool
	logFor string
}

func newStatusTab(a *App) *statusTab { return &statusTab{a: a} }

var taskCols = []string{"Task", "Tipo", "Job", "Stato", "Riepilogo"}

func taskKindIT(k string) string {
	switch k {
	case service.TaskJobRun:
		return "estrazione"
	case service.TaskEnrich:
		return "arricchimento"
	case service.TaskFetch:
		return "full text"
	}
	return k
}

func taskStatusIT(s string) string {
	switch s {
	case service.TaskRunning:
		return "in corso"
	case service.TaskDone:
		return "completato"
	case service.TaskPausedQuota:
		return "pausa (quota)"
	case service.TaskCanceled:
		return "annullato"
	case service.TaskError:
		return "errore"
	}
	return s
}

func (t *statusTab) content() fyne.CanvasObject {
	t.quota = widget.NewLabel("")
	t.quota.Wrapping = fyne.TextWrapWord
	t.quota.Selectable = true
	t.stats = widget.NewLabel("")
	t.stats.Wrapping = fyne.TextWrapWord
	t.stats.Selectable = true
	t.log = widget.NewLabel("")
	t.log.Selectable = true
	t.log.Wrapping = fyne.TextWrapWord

	t.table = widget.NewTableWithHeaders(
		func() (int, int) { return len(t.tasks), len(taskCols) },
		func() fyne.CanvasObject { l := widget.NewLabel(""); l.Truncation = fyne.TextTruncateEllipsis; return l },
		func(id widget.TableCellID, o fyne.CanvasObject) {
			l := o.(*widget.Label)
			if id.Row >= len(t.tasks) {
				l.SetText("")
				return
			}
			x := t.tasks[id.Row]
			switch id.Col {
			case 0:
				l.SetText(x.ID)
			case 1:
				l.SetText(taskKindIT(x.Kind))
			case 2:
				if x.JobID > 0 {
					l.SetText(fmt.Sprint(x.JobID))
				} else {
					l.SetText("tutti")
				}
			case 3:
				l.SetText(taskStatusIT(x.Status))
			case 4:
				l.SetText(strings.TrimSpace(x.Summary + " " + x.Error))
			}
		})
	t.table.CreateHeader = func() fyne.CanvasObject { return widget.NewLabel("") }
	t.table.UpdateHeader = func(id widget.TableCellID, o fyne.CanvasObject) {
		l := o.(*widget.Label)
		if id.Row < 0 && id.Col >= 0 && id.Col < len(taskCols) {
			l.SetText(taskCols[id.Col])
		} else {
			l.SetText("")
		}
	}
	for i, w := range []float32{70, 120, 60, 120, 600} {
		t.table.SetColumnWidth(i, w)
	}
	t.table.OnSelected = func(id widget.TableCellID) {
		if id.Row >= 0 && id.Row < len(t.tasks) {
			t.selID = t.tasks[id.Row].ID
			t.log.SetText("")
			t.updateCancel()
			t.refreshLog()
		}
	}
	t.bCan = widget.NewButton("Annulla task", t.cancel)
	t.bCan.Disable()
	bForget := widget.NewButton("Azzera stato quote", func() {
		t.a.bg(func() func() {
			err := t.a.B.ForgetQuota(context.Background())
			return func() {
				if err != nil {
					t.a.showError(err)
					return
				}
				t.a.setStatus("Stato delle quote azzerato: la prossima chiamata lo rilegge dal server")
				t.refreshInfo()
			}
		})
	})
	bRef := widget.NewButton("Aggiorna", func() { t.refreshInfo(); t.refreshTasks() })

	info := container.NewVBox(
		widget.NewLabelWithStyle("Quote", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}), t.quota,
		widget.NewLabelWithStyle("Archivio", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}), t.stats,
		widget.NewLabelWithStyle("Task", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
	)
	bar := container.NewHScroll(container.NewHBox(t.bCan, bForget, bRef))
	lower := container.NewBorder(widget.NewLabelWithStyle("Log del task selezionato", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}), nil, nil, nil, container.NewVScroll(t.log))
	return container.NewBorder(info, bar, nil, nil, container.NewVSplit(t.table, lower))
}

func (t *statusTab) updateCancel() {
	for _, x := range t.tasks {
		if x.ID == t.selID && x.Status == service.TaskRunning {
			t.bCan.Enable()
			return
		}
	}
	t.bCan.Disable()
}

func (t *statusTab) cancel() {
	id := t.selID
	if id == "" {
		return
	}
	t.a.bg(func() func() {
		err := t.a.B.CancelTask(context.Background(), id)
		return func() {
			if err != nil {
				t.a.showError(err)
				return
			}
			t.a.setStatus("Annullamento richiesto: il lavoro viene salvato e potrà riprendere")
			t.refreshTasks()
		}
	})
}

func (t *statusTab) refreshTasks() {
	if !t.tbusy.CompareAndSwap(false, true) {
		return
	}
	t.a.bg(func() func() {
		ts, err := t.a.B.Tasks(context.Background())
		return func() {
			t.tbusy.Store(false)
			if err != nil {
				return
			}
			sort.SliceStable(ts, func(i, j int) bool { return ts[i].Started.After(ts[j].Started) })
			t.tasks = ts
			t.table.Refresh()
			t.updateCancel()
			if t.selID != "" {
				t.refreshLog()
			}
		}
	})
}

func (t *statusTab) refreshLog() {
	id := t.selID
	if id == "" || !t.lbusy.CompareAndSwap(false, true) {
		return
	}
	t.a.bg(func() func() {
		ti, err := t.a.B.Task(context.Background(), id)
		return func() {
			t.lbusy.Store(false)
			if err != nil || id != t.selID {
				return
			}
			from := 0
			if len(ti.Log) > 200 {
				from = len(ti.Log) - 200
			}
			txt := strings.Join(ti.Log[from:], "\n")
			if ti.Error != "" {
				txt += "\nErrore: " + ti.Error
			}
			if t.log.Text != txt {
				t.log.SetText(txt)
			}
		}
	})
}

func (t *statusTab) refreshInfo() {
	if !t.ibusy.CompareAndSwap(false, true) {
		return
	}
	t.a.bg(func() func() {
		q, qerr := t.a.B.Quota(context.Background())
		st, serr := t.a.B.Stats(context.Background(), 0)
		return func() {
			t.ibusy.Store(false)
			if qerr == nil {
				if len(q) == 0 {
					t.quota.SetText("Nessuna quota ancora nota: compare dopo la prima chiamata a Elsevier.")
				} else {
					var b strings.Builder
					for _, x := range q {
						fmt.Fprintf(&b, "%s: %d / %d residue, reset %s\n", x.API, x.Remaining, x.Limit, fmtTime(x))
					}
					t.quota.SetText(strings.TrimRight(b.String(), "\n"))
				}
			}
			if serr == nil {
				var b strings.Builder
				fmt.Fprintf(&b, "Documenti %d · arricchiti %d · non disponibili %d · riferimenti %d", st.Docs.Docs, st.Docs.Enriched, st.Docs.Unavailable, st.Docs.Refs)
				var fm []string
				for f := range st.Files {
					fm = append(fm, f)
				}
				sort.Strings(fm)
				for _, f := range fm {
					var parts []string
					var ks []string
					for k := range st.Files[f] {
						ks = append(ks, k)
					}
					sort.Strings(ks)
					for _, k := range ks {
						parts = append(parts, fmt.Sprintf("%s %d", fileStatusIT(k), st.Files[f][k]))
					}
					if len(parts) == 0 {
						continue
					}
					label := f
					if f == "pdf" || f == "xml" {
						label = strings.ToUpper(f)
					}
					if len(parts) > 0 {
						fmt.Fprintf(&b, "\nFile %s: %s", label, strings.Join(parts, ", "))
					}
				}
				t.stats.SetText(b.String())
			}
		}
	})
}

func fmtTime(q service.QuotaInfo) string {
	if q.Reset.IsZero() {
		return "—"
	}
	return q.Reset.Local().Format("02/01 15:04")
}
