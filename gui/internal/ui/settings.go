package ui

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"

	"github.com/guidocauli/scopuseye/internal/api"
	"github.com/guidocauli/scopuseye/internal/config"
	"github.com/guidocauli/scopuseye/internal/listsort"
)

// openSettings: profilo Elsevier (API key, insttoken, ...). Solo in locale:
// con un server remoto le impostazioni stanno sul server.
func (a *App) openSettings() {
	if a.Op.Cfg == nil {
		a.showInfo("Impostazioni", "Modalità server remoto: le impostazioni (API key, token istituzionale) si gestiscono sul server.")
		return
	}
	name := widget.NewEntry()
	name.SetText(a.Op.Cfg.DefaultProfile)
	pr := a.Op.Cfg.Profiles[a.Op.Cfg.DefaultProfile]
	key, inst := widget.NewPasswordEntry(), widget.NewPasswordEntry()
	key.SetText(pr.APIKey)
	inst.SetText(pr.InstToken)
	base, rps, mail := widget.NewEntry(), widget.NewEntry(), widget.NewEntry()
	base.SetPlaceHolder(config.DefaultBaseURL)
	base.SetText(pr.BaseURL)
	rps.SetPlaceHolder("8")
	if pr.RPS > 0 {
		rps.SetText(strconv.FormatFloat(pr.RPS, 'f', -1, 64))
	}
	mail.SetText(pr.UnpaywallEmail)
	def := widget.NewCheck("Usa come profilo predefinito", nil)
	def.SetChecked(true)
	note := widget.NewLabel("File: " + config.Path() + "\nLe modifiche valgono subito; i task già in corso finiscono con le impostazioni precedenti. Il file resta commentato (permessi 0600); eventuali commenti scritti a mano non si conservano.")
	note.Wrapping = fyne.TextWrapWord
	note.Selectable = true

	var m *modal
	bCancel := widget.NewButton("Annulla", func() { m.Hide() })
	bSave := widget.NewButton("Salva", func() {
		p := config.Profile{APIKey: strings.TrimSpace(key.Text), InstToken: strings.TrimSpace(inst.Text),
			BaseURL: strings.TrimSpace(base.Text), UnpaywallEmail: strings.TrimSpace(mail.Text)}
		if s := strings.TrimSpace(rps.Text); s != "" {
			v, err := strconv.ParseFloat(s, 64)
			if err != nil || v <= 0 || v > 9 {
				a.showErrorIn(m.W, fmt.Errorf("richieste al secondo: valore tra 0 e 9 (limite Elsevier)"))
				return
			}
			p.RPS = v
		}
		prof := strings.TrimSpace(name.Text)
		if err := config.SaveProfile(prof, p, def.Checked); err != nil {
			a.showErrorIn(m.W, err)
			return
		}
		m.Hide()
		warn, err := a.Op.Reload(prof)
		switch {
		case err != nil:
			a.showError(err)
		case warn != "":
			a.setStatus("Impostazioni salvate. Sola consultazione: " + warn)
		default:
			a.setStatus("Impostazioni salvate e applicate (profilo " + prof + ")")
		}
	})
	bSave.Importance = widget.HighImportance
	form := widget.NewForm(
		widget.NewFormItem("Profilo", name),
		widget.NewFormItem("API key", key),
		widget.NewFormItem("Insttoken", inst),
		widget.NewFormItem("URL base", base),
		widget.NewFormItem("Richieste/s", rps),
		widget.NewFormItem("Email Unpaywall", mail),
		widget.NewFormItem("", def),
	)
	m = a.newModal(nil, "Impostazioni", container.NewBorder(nil,
		container.NewVBox(note, container.NewHBox(layout.NewSpacer(), bCancel, bSave)), nil, nil, container.NewVScroll(form)), fyne.NewSize(600, 520))
	m.Show()
}

// openTokens: gestione dei token del server API (solo locale).
func (a *App) openTokens() {
	if a.Op.Cfg == nil {
		a.showInfo("Token API", "Modalità server remoto: i token si gestiscono sul server (scopuseye token).")
		return
	}
	ts := &api.TokenStore{Path: a.Op.Cfg.TokensPath()}
	recs, err := ts.List()
	if err != nil {
		a.showError(err)
		return
	}
	sel := -1
	table := widget.NewTableWithHeaders(
		func() (int, int) { return len(recs), 3 },
		func() fyne.CanvasObject { return widget.NewLabel("") },
		func(id widget.TableCellID, o fyne.CanvasObject) {
			l := o.(*widget.Label)
			if id.Row >= len(recs) {
				l.SetText("")
				return
			}
			r := recs[id.Row]
			l.SetText([]string{r.Name, r.Scope, r.Created.Local().Format("02/01/2006 15:04")}[id.Col])
		})
	ts_ := a.newTableSorter("tokens", table, []gcol{
		{Title: "Nome", Key: "name", W: 180}, {Title: "Permessi", Key: "scope", W: 100}, {Title: "Creato", Key: "created", W: 170, Desc0: true},
	}, "name", false)
	sortRecs := func() {
		listsort.Sort(recs, ts_.Key, ts_.Desc, listsort.Cmps[api.TokenRec]{
			"name":    func(x, y *api.TokenRec) int { return listsort.Text(x.Name, y.Name) },
			"scope":   func(x, y *api.TokenRec) int { return listsort.Text(x.Scope, y.Scope) },
			"created": func(x, y *api.TokenRec) int { return x.Created.Compare(y.Created) },
		})
	}
	sortRecs()
	ts_.OnSort = func() {
		sortRecs()
		sel = -1
		table.UnselectAll()
		table.Refresh()
	}
	table.OnSelected = func(id widget.TableCellID) { sel = id.Row }

	reload := func() {
		recs, _ = ts.List()
		sortRecs()
		sel = -1
		table.UnselectAll()
		table.Refresh()
	}
	var m *modal
	name := widget.NewEntry()
	name.SetPlaceHolder("nome del token")
	scope := widget.NewSelect([]string{"ro", "rw"}, nil)
	scope.SetSelected("ro")
	shown := widget.NewEntry()
	shown.Hide()
	hint := widget.NewLabel("")
	hint.Wrapping = fyne.TextWrapWord
	bAdd := widget.NewButton("Crea token", func() {
		tok, err := ts.Add(strings.TrimSpace(name.Text), scope.Selected)
		if err != nil {
			a.showErrorIn(m.W, err)
			return
		}
		shown.SetText(tok)
		shown.Show()
		hint.SetText("Copia il token adesso: non sarà più mostrato (nel file resta solo l'hash).")
		name.SetText("")
		reload()
	})
	bDel := widget.NewButton("Revoca selezionato", func() {
		if sel < 0 || sel >= len(recs) {
			return
		}
		n := recs[sel].Name
		a.confirm("Revoca token", fmt.Sprintf("Revocare il token %q? Le applicazioni che lo usano perderanno l'accesso.", n), "Revoca", func() {
			if err := ts.Remove(n); err != nil && !errors.Is(err, context.Canceled) {
				a.showError(err)
			}
			reload()
		})
	})
	bClose := widget.NewButton("Chiudi", func() { m.Hide() })
	form := container.NewVBox(widget.NewSeparator(), container.NewBorder(nil, nil, nil, container.NewHBox(scope, bAdd), name), shown, hint)
	m = a.newModal(nil, "Token API", container.NewBorder(nil,
		container.NewVBox(form, container.NewHBox(bDel, layout.NewSpacer(), bClose)), nil, nil, ts_.View()), fyne.NewSize(620, 460))
	m.Show()
}
