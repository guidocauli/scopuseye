// Package ui è l'interfaccia grafica di scopuseye (Fyne). Come CLI e TUI
// lavora su service.Backend: locale o server remoto è indifferente, e ogni
// funzione della CLI è raggiungibile da qui.
//
// scopuseye - Guido Cauli
package ui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"github.com/guidocauli/scopuseye/internal/boot"
	"github.com/guidocauli/scopuseye/internal/selftest"
	"github.com/guidocauli/scopuseye/internal/service"
	"github.com/guidocauli/scopuseye/internal/version"
)

// App è l'applicazione grafica.
type App struct {
	FA fyne.App
	W  fyne.Window
	B  service.Backend
	Op *boot.Opened
	// Sync esegue lavoro e aggiornamenti sul thread chiamante (solo test).
	Sync bool

	modals []*modal
	tabs   *container.AppTabs
	jobs   *jobsTab
	docs   *docsTab
	search *searchTab
	status *statusTab
	bar    *widget.Label

	stop     chan struct{}
	stopOnce sync.Once
}

// New crea la finestra principale.
func New(fa fyne.App, op *boot.Opened) *App {
	fa.Settings().SetTheme(NewTheme())
	a := &App{FA: fa, Op: op, B: op.Backend, stop: make(chan struct{})}
	a.W = fa.NewWindow(version.Banner())
	a.bar = widget.NewLabel("")
	a.bar.Truncation = fyne.TextTruncateEllipsis
	a.jobs, a.docs, a.search, a.status = newJobsTab(a), newDocsTab(a), newSearchTab(a), newStatusTab(a)
	a.tabs = container.NewAppTabs(
		container.NewTabItem("Job", a.jobs.content()),
		container.NewTabItem("Documenti", a.docs.content()),
		container.NewTabItem("Cerca", a.search.content()),
		container.NewTabItem("Stato", a.status.content()),
	)
	a.tabs.OnSelected = func(*container.TabItem) { a.onTabChanged() }
	a.W.SetContent(container.NewBorder(nil, a.bar, nil, nil, a.tabs))
	a.W.SetMainMenu(a.mainMenu())
	a.W.Resize(fyne.NewSize(1100, 700))
	a.W.SetOnClosed(a.shutdown)
	if op.Warning != "" {
		a.setStatus("Sola consultazione: " + op.Warning)
	} else {
		a.setStatus("Pronto (" + op.Describe() + ")")
	}
	return a
}

// Run mostra la finestra e avvia l'aggiornamento periodico.
func (a *App) Run() {
	a.W.Show()
	a.RefreshAll()
	go a.poll()
	a.FA.Run()
}

func (a *App) shutdown() {
	a.stopOnce.Do(func() { close(a.stop) })
}

// Close chiude tutto (usato dai test).
func (a *App) Close() {
	for len(a.modals) > 0 {
		a.modals[0].Hide()
	}
	a.shutdown()
}

func (a *App) poll() {
	t := time.NewTicker(1500 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-a.stop:
			return
		case <-t.C:
			a.ui(a.RefreshLive) // legge lo stato dei widget: solo dal thread UI
		}
	}
}

// ui esegue f sul thread dell'interfaccia.
func (a *App) ui(f func()) {
	if a.Sync {
		f()
		return
	}
	fyne.Do(f)
}

// bg esegue work fuori dal thread dell'interfaccia; la funzione restituita
// (se non nil) viene applicata sul thread dell'interfaccia.
func (a *App) bg(work func() func()) {
	run := func() {
		if done := work(); done != nil {
			a.ui(done)
		}
	}
	if a.Sync {
		run()
		return
	}
	go run()
}

func (a *App) setStatus(s string) {
	a.bar.SetText(s)
}

func (a *App) onTabChanged() {
	a.RefreshAll()
}

// RefreshLive aggiorna ciò che cambia mentre i task girano. Ogni tipo di
// aggiornamento salta il giro se il precedente non è ancora terminato.
func (a *App) RefreshLive() {
	a.jobs.refresh()
	a.status.refreshTasks()
	if a.tabs.Selected() == a.tabs.Items[3] {
		a.status.refreshInfo()
	}
}

// RefreshAll ricarica i dati della scheda visibile.
func (a *App) RefreshAll() {
	a.jobs.refresh()
	switch a.tabs.Selected() {
	case a.tabs.Items[1]:
		a.docs.reload()
	case a.tabs.Items[3]:
		a.status.refreshTasks()
		a.status.refreshInfo()
	}
}

func (a *App) mainMenu() *fyne.MainMenu {
	file := fyne.NewMenu("File",
		fyne.NewMenuItem("Impostazioni…", func() { a.openSettings() }),
		fyne.NewMenuItem("Token API…", func() { a.openTokens() }),
		fyne.NewMenuItemSeparator(),
		fyne.NewMenuItem("Esci", func() { a.FA.Quit() }),
	)
	help := fyne.NewMenu("Aiuto",
		fyne.NewMenuItem("Guida rapida", func() { a.showInfo("Guida rapida", guide) }),
		fyne.NewMenuItem("Verifica le API Elsevier…", func() { a.runSelftest() }),
		fyne.NewMenuItem("Informazioni", func() {
			a.showInfo("Informazioni", fmt.Sprintf("%s\n\nClient per le API Scopus ed Elsevier: ricerche massive riprendibili, abstract, riferimenti e full text.\n\nModalità: %s", version.Banner(), a.Op.Describe()))
		}),
	)
	return fyne.NewMainMenu(file, help)
}

const guide = `1. Scheda Cerca: scrivi una query Scopus (es. TITLE-ABS-KEY("machine learning") AND AFFILCOUNTRY(Italy)), controlla il numero di risultati e premi «Crea job».

2. Scheda Job: seleziona il job e premi «Avvia». I job sono riprendibili: se la quota settimanale finisce il job si ferma e si riprende dopo il reset.

3. «Arricchisci» scarica abstract e riferimenti, a partire dai documenti più citati. «Full text» scarica i PDF dove possibile (Elsevier e open access).

4. Scheda Documenti: filtra, ordina, apri il dettaglio, esporta in JSONL, CSV, BibTeX o RIS.

5. Scheda Stato: quote, archivio e task in esecuzione con il relativo log.`

// defaultOutputHint descrive la cartella predefinita del full text.
func (a *App) defaultOutputHint() string {
	if a.Op.Cfg != nil {
		return a.Op.Cfg.FilesDir()
	}
	return "sul server"
}

// runSelftest verifica le API reali con poche chiamate (solo in locale).
func (a *App) runSelftest() {
	if a.Op.Local == nil {
		a.showInfo("Verifica le API", "Con un server remoto la verifica si esegue sul server: scopuseye selftest.")
		return
	}
	cl, oac := a.Op.Local.Clients()
	a.setStatus("Verifica delle API Elsevier in corso (circa 4 chiamate)…")
	a.bg(func() func() {
		steps := selftest.Run(context.Background(), cl, oac, selftest.Opts{}, nil)
		return func() {
			labels := map[string]string{selftest.OK: "OK", selftest.Warn: "ATTENZIONE", selftest.Fail: "ERRORE", selftest.Skip: "SALTATO"}
			var b strings.Builder
			for _, s := range steps {
				fmt.Fprintf(&b, "%s — %s\n%s\n\n", labels[s.Status], s.Name, s.Detail)
			}
			if selftest.Failed(steps) {
				a.setStatus("Verifica non superata")
			} else {
				a.setStatus("Verifica completata")
			}
			a.showInfo("Verifica le API Elsevier", strings.TrimSpace(b.String()))
		}
	})
}
