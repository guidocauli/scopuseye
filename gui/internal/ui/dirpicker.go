package ui

// Selettore di cartella: una finestra vera che sfoglia le cartelle del
// backend (con un server remoto: quelle del server, relative alla sua radice
// dei dati) o di questo computer.
//
// scopuseye - Guido Cauli

import (
	"context"
	"errors"
	"path"
	"path/filepath"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/guidocauli/scopuseye/internal/service"
)

// remoteDirs: i percorsi del backend sono relativi alla radice del server.
func (a *App) remoteDirs(backend bool) bool { return backend && a.Op.Remote != "" }

func validDirName(n string) error {
	if n == "" || n == "." || n == ".." || strings.ContainsAny(n, `/\`) || strings.ContainsRune(n, 0) {
		return errors.New("nome di cartella non valido")
	}
	return nil
}

// chooseDir apre il selettore partendo da start; done riceve la cartella scelta.
func (a *App) chooseDir(parent fyne.Window, backend bool, start string, done func(string)) {
	remote := a.remoteDirs(backend)
	var cur *service.DirList
	gen := 0
	where := widget.NewEntry()
	if remote {
		where.SetPlaceHolder("(radice dei dati del server)")
	}
	info := widget.NewLabel("")
	info.Wrapping = fyne.TextWrapWord
	list := widget.NewList(
		func() int {
			if cur == nil {
				return 0
			}
			return len(cur.Dirs)
		},
		func() fyne.CanvasObject {
			return container.NewHBox(widget.NewIcon(theme.FolderIcon()), widget.NewLabel(""))
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			if cur != nil && i < len(cur.Dirs) {
				o.(*fyne.Container).Objects[1].(*widget.Label).SetText(cur.Dirs[i])
			}
		})
	var m *modal
	var bUp *widget.Button
	join := func(dir, name string) string {
		if remote {
			return path.Join(dir, name)
		}
		return filepath.Join(dir, name)
	}
	var load func(p string, fallback bool)
	load = func(p string, fallback bool) {
		gen++
		g := gen
		info.SetText("caricamento…")
		a.bg(func() func() {
			var l *service.DirList
			var err error
			if backend {
				l, err = a.B.ListDirs(context.Background(), p)
			} else {
				l, err = service.ListLocalDirs(p)
			}
			return func() {
				if g != gen {
					return
				}
				if err != nil {
					if fallback && p != "" { // la cartella non esiste ancora: si parte dalla radice
						load("", false)
						return
					}
					info.SetText(err.Error())
					return
				}
				cur = l
				where.SetText(l.Path)
				if l.Top {
					bUp.Disable()
				} else {
					bUp.Enable()
				}
				if len(l.Dirs) == 0 {
					info.SetText("Nessuna sottocartella.")
				} else {
					info.SetText("Un clic su una cartella per aprirla.")
				}
				list.UnselectAll()
				list.Refresh()
				list.ScrollToTop()
			}
		})
	}
	list.OnSelected = func(i widget.ListItemID) {
		if cur != nil && i < len(cur.Dirs) {
			load(join(cur.Path, cur.Dirs[i]), false)
		}
	}
	where.OnSubmitted = func(s string) {
		s = strings.TrimSpace(s)
		if !remote {
			s = expandHome(s)
		}
		load(s, false)
	}
	bUp = widget.NewButtonWithIcon("Su", theme.MoveUpIcon(), func() {
		if cur != nil && !cur.Top {
			load(cur.Parent, false)
		}
	})
	homeLabel := "Home"
	if remote {
		homeLabel = "Radice"
	}
	bHome := widget.NewButtonWithIcon(homeLabel, theme.HomeIcon(), func() { load("", false) })
	pick := func(p string) {
		m.Hide()
		done(p)
	}
	bNew := widget.NewButtonWithIcon("Nuova cartella…", theme.FolderNewIcon(), func() {
		if cur == nil {
			return
		}
		base := cur.Path
		name := widget.NewEntry()
		var nm *modal
		ok := func() {
			n := strings.TrimSpace(name.Text)
			if err := validDirName(n); err != nil {
				a.showErrorIn(nm.W, err)
				return
			}
			nm.Hide()
			pick(join(base, n))
		}
		name.OnSubmitted = func(string) { ok() }
		bOK := widget.NewButton("Usa la nuova cartella", ok)
		bOK.Importance = widget.HighImportance
		nm = a.newModal(m.W, "Nuova cartella", container.NewBorder(nil,
			container.NewHBox(layout.NewSpacer(), widget.NewButton("Annulla", func() { nm.Hide() }), bOK), nil, nil,
			container.NewVBox(widget.NewLabel("Nome della sottocartella (viene creata quando la si usa):"), name)), fyne.NewSize(460, 150))
		nm.Show()
		nm.W.Canvas().Focus(name)
	})
	bCancel := widget.NewButton("Annulla", func() { m.Hide() })
	bUse := widget.NewButtonWithIcon("Usa questa cartella", theme.ConfirmIcon(), func() {
		if cur != nil {
			pick(cur.Path)
		}
	})
	bUse.Importance = widget.HighImportance
	title := "Scegli la cartella"
	if remote {
		title += " (server)"
	}
	top := container.NewVBox(
		container.NewBorder(nil, nil, widget.NewLabel("Cartella"), container.NewHBox(bUp, bHome), where),
		info,
	)
	bottom := container.NewHBox(bNew, layout.NewSpacer(), bCancel, bUse)
	m = a.newModal(parent, title, container.NewBorder(top, bottom, nil, nil, list), fyne.NewSize(560, 460))
	m.Show()
	start = strings.TrimSpace(start)
	if !remote {
		start = expandHome(start)
	}
	load(start, true)
}

// dirEntry: campo di testo per una cartella con il pulsante «Sfoglia…».
// file, se non nil, rende il campo un file: alla cartella scelta si aggiunge il nome.
func (a *App) dirEntry(parent func() fyne.Window, backend bool, e *widget.Entry, file func() string) fyne.CanvasObject {
	b := widget.NewButtonWithIcon("Sfoglia…", theme.FolderOpenIcon(), func() {
		start := strings.TrimSpace(e.Text)
		if file != nil && start != "" {
			if a.remoteDirs(backend) {
				start = path.Dir(start)
			} else {
				start = filepath.Dir(start)
			}
		}
		a.chooseDir(parent(), backend, start, func(p string) {
			if file != nil {
				if a.remoteDirs(backend) {
					p = path.Join(p, file())
				} else {
					p = filepath.Join(p, file())
				}
			}
			e.SetText(p)
		})
	})
	return container.NewBorder(nil, nil, nil, b, e)
}
