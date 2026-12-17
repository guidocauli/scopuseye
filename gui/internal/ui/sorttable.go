package ui

// Tabelle ordinabili e ridimensionabili: un clic sull'intestazione ordina per
// quella colonna (un secondo clic inverte il verso); trascinando il bordo
// destro di un'intestazione (la linea sottile) si cambia la larghezza.
// Larghezze e ordinamento restano tra una sessione e l'altra.
//
// Il mouse sulle intestazioni è gestito da uno strato trasparente sopra la
// riga delle intestazioni: dentro widget.Table uno strato trascinabile per le
// linee divisorie copre le celle e riceverebbe ogni trascinamento.
//
// scopuseye - Guido Cauli

import (
	"image/color"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// gcol è una colonna di tabella.
type gcol struct {
	Title string
	Key   string  // "" = non ordinabile
	W     float32 // larghezza predefinita
	Desc0 bool    // al primo clic ordina in modo decrescente
}

const minColW = 40

type tableSorter struct {
	a      *App
	name   string
	t      *widget.Table
	cols   []gcol
	Key    string
	Desc   bool
	widths []float32
	// OnSort è chiamata quando cambia l'ordinamento (riordina i dati e aggiorna).
	OnSort func()
	cells  []*headerCell // intestazioni create dalla tabella (riusate)
	ov     *headerOverlay
}

// newTableSorter collega intestazioni e larghezze a t. name identifica la
// tabella nelle preferenze.
func (a *App) newTableSorter(name string, t *widget.Table, cols []gcol, key string, desc bool) *tableSorter {
	s := &tableSorter{a: a, name: name, t: t, cols: cols, Key: key, Desc: desc}
	p := a.FA.Preferences()
	if v := p.String(s.pref("sort")); v != "" {
		k, d := strings.TrimPrefix(v, "-"), strings.HasPrefix(v, "-")
		if s.col(k) >= 0 {
			s.Key, s.Desc = k, d
		}
	}
	for i, c := range cols {
		w := c.W
		if v := p.Float(s.pref("w" + strconv.Itoa(i))); v >= minColW {
			w = float32(v)
		}
		s.widths = append(s.widths, w)
		t.SetColumnWidth(i, w)
	}
	t.ShowHeaderColumn = false
	t.CreateHeader = func() fyne.CanvasObject {
		h := newHeaderCell(s)
		s.cells = append(s.cells, h)
		return h
	}
	t.UpdateHeader = func(id widget.TableCellID, o fyne.CanvasObject) {
		h := o.(*headerCell)
		if id.Row < 0 && id.Col >= 0 && id.Col < len(cols) {
			h.set(id.Col)
		} else {
			h.set(-1)
		}
	}
	return s
}

func (s *tableSorter) pref(k string) string { return "table." + s.name + "." + k }

func (s *tableSorter) col(key string) int {
	for i, c := range s.cols {
		if c.Key != "" && c.Key == key {
			return i
		}
	}
	return -1
}

// SortKey: la chiave nel formato dell'archivio ("-cited", "title").
func (s *tableSorter) SortKey() string {
	if s.Desc {
		return "-" + s.Key
	}
	return s.Key
}

// clicked: clic sull'intestazione della colonna i.
func (s *tableSorter) clicked(i int) {
	c := s.cols[i]
	if c.Key == "" {
		return
	}
	if c.Key == s.Key {
		s.Desc = !s.Desc
	} else {
		s.Key, s.Desc = c.Key, c.Desc0
	}
	s.a.FA.Preferences().SetString(s.pref("sort"), s.SortKey())
	s.t.Refresh()
	if s.OnSort != nil {
		s.OnSort()
	}
}

func (s *tableSorter) setWidth(i int, w float32) {
	if w < minColW {
		w = minColW
	}
	s.widths[i] = w
	s.t.SetColumnWidth(i, w)
}

func (s *tableSorter) saveWidth(i int) {
	s.a.FA.Preferences().SetFloat(s.pref("w"+strconv.Itoa(i)), float64(s.widths[i]))
}

// title restituisce il titolo con l'indicatore d'ordinamento.
func (s *tableSorter) title(i int) string {
	c := s.cols[i]
	if c.Key != "" && c.Key == s.Key {
		if s.Desc {
			return c.Title + " ▼"
		}
		return c.Title + " ▲"
	}
	return c.Title
}

// ---- intestazione ----

type headerCell struct {
	widget.BaseWidget
	s     *tableSorter
	col   int
	label *widget.Label
	grip  *resizeGrip
}

func newHeaderCell(s *tableSorter) *headerCell {
	h := &headerCell{s: s, col: -1, label: widget.NewLabel("")}
	h.label.TextStyle = fyne.TextStyle{Bold: true}
	h.label.Truncation = fyne.TextTruncateEllipsis
	h.grip = &resizeGrip{h: h}
	h.grip.ExtendBaseWidget(h.grip)
	h.ExtendBaseWidget(h)
	return h
}

func (h *headerCell) set(col int) {
	h.col = col
	if col < 0 {
		h.label.SetText("")
		h.grip.Hide()
		return
	}
	h.label.SetText(h.s.title(col))
	h.grip.Show()
}

func (h *headerCell) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(container.NewBorder(nil, nil, nil, h.grip, h.label))
}

// ---- maniglia (solo grafica: il trascinamento è gestito dallo strato) ----

type resizeGrip struct {
	widget.BaseWidget
	h *headerCell
}

func (g *resizeGrip) CreateRenderer() fyne.WidgetRenderer {
	return &gripRenderer{line: canvas.NewRectangle(theme.Color(theme.ColorNameDisabled))}
}

// gripRenderer: una linea verticale sottile al centro, alta 60% della cella.
type gripRenderer struct{ line *canvas.Rectangle }

func (r *gripRenderer) Layout(s fyne.Size) {
	r.line.Resize(fyne.NewSize(1, s.Height*0.6))
	r.line.Move(fyne.NewPos(s.Width/2, s.Height*0.2))
}
func (r *gripRenderer) MinSize() fyne.Size { return fyne.NewSize(10, 1) }
func (r *gripRenderer) Refresh() {
	r.line.FillColor = theme.Color(theme.ColorNameDisabled)
	r.line.Refresh()
}
func (r *gripRenderer) Objects() []fyne.CanvasObject { return []fyne.CanvasObject{r.line} }
func (r *gripRenderer) Destroy()                     {}

func (g *resizeGrip) MinSize() fyne.Size { return fyne.NewSize(10, 1) }

// ---- strato del mouse sopra le intestazioni ----

const gripZone = 8 // distanza dal bordo destro entro cui si ridimensiona

// View restituisce la tabella con lo strato che gestisce clic e trascinamenti
// sulle intestazioni: va messa nel layout al posto della tabella.
func (s *tableSorter) View() fyne.CanvasObject {
	s.ov = &headerOverlay{s: s, drag: -1}
	s.ov.ExtendBaseWidget(s.ov)
	return container.New(&overlayLayout{s: s}, s.t, s.ov)
}

type overlayLayout struct{ s *tableSorter }

func (l *overlayLayout) Layout(objs []fyne.CanvasObject, size fyne.Size) {
	objs[0].Move(fyne.NewPos(0, 0))
	objs[0].Resize(size)
	objs[1].Move(fyne.NewPos(0, 0))
	objs[1].Resize(fyne.NewSize(size.Width, l.s.headerHeight()))
}

func (l *overlayLayout) MinSize(objs []fyne.CanvasObject) fyne.Size { return objs[0].MinSize() }

func (s *tableSorter) headerHeight() float32 {
	for _, h := range s.cells {
		if h.Visible() && h.col >= 0 && h.Size().Height > 0 {
			return h.Size().Height
		}
	}
	return newHeaderCell(s).MinSize().Height
}

// hit trova l'intestazione sotto il punto (coordinate assolute) e dice se il
// punto è nella zona di ridimensionamento del suo bordo destro.
func (s *tableSorter) hit(abs fyne.Position) (col int, edge bool) {
	d := fyne.CurrentApp().Driver()
	tp := d.AbsolutePositionForObject(s.t)
	for _, h := range s.cells {
		if h.col < 0 || !h.Visible() {
			continue
		}
		p := d.AbsolutePositionForObject(h)
		w := h.Size().Width
		if p.X+w <= tp.X || p.X >= tp.X+s.t.Size().Width { // fuori dalla parte visibile
			continue
		}
		if p.Y < tp.Y-1 || p.Y > tp.Y+1 { // non è nella riga delle intestazioni di questa tabella
			continue
		}
		if abs.X >= p.X && abs.X < p.X+w+theme.Padding() {
			return h.col, abs.X >= p.X+w-gripZone
		}
	}
	return -1, false
}

type headerOverlay struct {
	widget.BaseWidget
	s       *tableSorter
	hover   fyne.Position
	drag    int // colonna in ridimensionamento (-1 = nessuna)
	startW  float32
	acc     float32
	started bool
}

func (o *headerOverlay) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(canvas.NewRectangle(color.Transparent))
}

func (o *headerOverlay) Tapped(e *fyne.PointEvent) {
	if col, edge := o.s.hit(e.AbsolutePosition); col >= 0 && !edge {
		o.s.clicked(col)
	}
}

func (o *headerOverlay) Dragged(e *fyne.DragEvent) {
	if !o.started {
		o.started = true
		start := e.AbsolutePosition.Subtract(fyne.NewPos(e.Dragged.DX, e.Dragged.DY))
		col, edge := o.s.hit(start)
		if col < 0 || !edge {
			o.drag = -1
			return
		}
		o.drag, o.startW, o.acc = col, o.s.widths[col], 0
	}
	if o.drag < 0 {
		return
	}
	o.acc += e.Dragged.DX
	o.s.setWidth(o.drag, o.startW+o.acc)
}

func (o *headerOverlay) DragEnd() {
	if o.drag >= 0 {
		o.s.saveWidth(o.drag)
	}
	o.drag, o.started = -1, false
}

func (o *headerOverlay) MouseIn(e *desktop.MouseEvent)    { o.hover = e.AbsolutePosition }
func (o *headerOverlay) MouseMoved(e *desktop.MouseEvent) { o.hover = e.AbsolutePosition }
func (o *headerOverlay) MouseOut()                        {}

// Cursor: freccia di ridimensionamento sul bordo, mano sulle colonne ordinabili.
func (o *headerOverlay) Cursor() desktop.Cursor {
	if o.drag >= 0 {
		return desktop.HResizeCursor
	}
	col, edge := o.s.hit(o.hover)
	switch {
	case col < 0:
		return desktop.DefaultCursor
	case edge:
		return desktop.HResizeCursor
	case o.s.cols[col].Key != "":
		return desktop.PointerCursor
	}
	return desktop.DefaultCursor
}
