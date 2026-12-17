package ui

// Finestre modali vere: ogni dialogo è una finestra del sistema, che si
// sposta e si ridimensiona, mentre la finestra da cui è aperto resta nitida
// (niente sfocatura né scurimento) ma non accetta clic finché il dialogo è
// aperto: un clic la riporta al dialogo.
//
// scopuseye - Guido Cauli

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"
)

type modal struct {
	a        *App
	W        fyne.Window
	parent   fyne.Window
	blocker  *modalBlocker
	onClosed []func()
	closed   bool
	// OnEnter è chiamata premendo Invio (non nei campi di testo multilinea).
	OnEnter func()
}

// modalBlocker copre la finestra madre senza disegnare nulla: assorbe clic,
// trascinamenti e rotellina, e un clic riporta in primo piano il dialogo.
type modalBlocker struct {
	widget.BaseWidget
	m *modal
}

func (b *modalBlocker) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(canvas.NewRectangle(color.Transparent))
}
func (b *modalBlocker) Tapped(*fyne.PointEvent)          { b.m.W.RequestFocus() }
func (b *modalBlocker) TappedSecondary(*fyne.PointEvent) { b.m.W.RequestFocus() }
func (b *modalBlocker) DoubleTapped(*fyne.PointEvent)    {}
func (b *modalBlocker) Scrolled(*fyne.ScrollEvent)       {}
func (b *modalBlocker) Dragged(*fyne.DragEvent)          {}
func (b *modalBlocker) DragEnd()                         {}

// newModal prepara un dialogo; parent nil = finestra principale.
func (a *App) newModal(parent fyne.Window, title string, content fyne.CanvasObject, size fyne.Size) *modal {
	if parent == nil {
		parent = a.W
	}
	m := &modal{a: a, parent: parent}
	m.W = a.FA.NewWindow(title)
	m.W.SetContent(container.NewPadded(content))
	m.W.Resize(size)
	m.W.SetOnClosed(m.cleanup)
	m.W.Canvas().SetOnTypedKey(func(k *fyne.KeyEvent) {
		switch k.Name {
		case fyne.KeyEscape:
			m.Hide()
		case fyne.KeyReturn, fyne.KeyEnter:
			if m.OnEnter != nil {
				m.OnEnter()
			}
		}
	})
	return m
}

// Show apre il dialogo al centro dello schermo e blocca la finestra madre.
func (m *modal) Show() {
	if m.closed {
		return
	}
	m.blocker = &modalBlocker{m: m}
	m.blocker.ExtendBaseWidget(m.blocker)
	m.parent.Canvas().Overlays().Add(m.blocker)
	m.W.CenterOnScreen()
	m.W.Show()
	m.a.modals = append(m.a.modals, m)
}

// Hide chiude il dialogo.
func (m *modal) Hide() {
	if m.closed {
		return
	}
	m.W.Close()
	m.cleanup() // in alcuni driver Close non chiama SetOnClosed
}

func (m *modal) cleanup() {
	if m.closed {
		return
	}
	m.closed = true
	if m.blocker != nil {
		m.parent.Canvas().Overlays().Remove(m.blocker)
	}
	for i, o := range m.a.modals {
		if o == m {
			m.a.modals = append(m.a.modals[:i], m.a.modals[i+1:]...)
			break
		}
	}
	for _, f := range m.onClosed {
		f()
	}
	m.parent.RequestFocus()
}

// showError: finestra d'errore; Invio la chiude.
func (a *App) showError(err error) { a.showErrorIn(nil, err) }

func (a *App) showErrorIn(parent fyne.Window, err error) {
	if err == nil {
		return
	}
	msg := widget.NewLabel(err.Error())
	msg.Wrapping = fyne.TextWrapWord
	msg.Selectable = true
	var m *modal
	ok := widget.NewButton("Chiudi", func() { m.Hide() })
	ok.Importance = widget.HighImportance
	m = a.newModal(parent, "Errore", container.NewBorder(nil,
		container.NewHBox(layout.NewSpacer(), ok), nil, nil, container.NewVScroll(msg)), fyne.NewSize(460, 180))
	m.OnEnter = m.Hide
	m.Show()
}

// showInfo: finestra informativa con un solo pulsante; Invio la chiude.
func (a *App) showInfo(title, text string) {
	msg := widget.NewLabel(text)
	msg.Wrapping = fyne.TextWrapWord
	var m *modal
	ok := widget.NewButton("Chiudi", func() { m.Hide() })
	ok.Importance = widget.HighImportance
	m = a.newModal(nil, title, container.NewBorder(nil,
		container.NewHBox(layout.NewSpacer(), ok), nil, nil, container.NewVScroll(msg)), fyne.NewSize(460, 200))
	m.OnEnter = m.Hide
	m.Show()
}

// confirm: richiesta di conferma. Invio NON conferma: le azioni distruttive
// richiedono un clic esplicito.
func (a *App) confirm(title, text, yes string, action func()) {
	msg := widget.NewLabel(text)
	msg.Wrapping = fyne.TextWrapWord
	var m *modal
	cancel := widget.NewButton("Annulla", func() { m.Hide() })
	do := widget.NewButton(yes, func() { m.Hide(); action() })
	do.Importance = widget.DangerImportance
	m = a.newModal(nil, title, container.NewBorder(nil,
		container.NewHBox(layout.NewSpacer(), cancel, do), nil, nil, container.NewVScroll(msg)), fyne.NewSize(460, 180))
	m.Show()
}

// askPath: come askText per un percorso, con il pulsante «Sfoglia…».
// backend: cartelle del backend (server remoto) invece di questo computer;
// file, se non nil, fa del campo un file nella cartella scelta.
func (a *App) askPath(title, label, def, ok string, backend bool, file func() string, action func(string)) {
	e := widget.NewEntry()
	e.SetText(def)
	var m *modal
	submit := func() {
		v := e.Text
		m.Hide()
		action(v)
	}
	e.OnSubmitted = func(string) { submit() }
	cancel := widget.NewButton("Annulla", func() { m.Hide() })
	go_ := widget.NewButton(ok, submit)
	go_.Importance = widget.HighImportance
	lbl := widget.NewLabel(label)
	lbl.Wrapping = fyne.TextWrapWord
	m = a.newModal(nil, title, container.NewBorder(nil,
		container.NewHBox(layout.NewSpacer(), cancel, go_), nil, nil,
		container.NewVBox(lbl, a.dirEntry(func() fyne.Window { return m.W }, backend, e, file))), fyne.NewSize(600, 190))
	m.Show()
	m.W.Canvas().Focus(e)
}
