package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// Campi dei moduli: testo, scelta tra opzioni, casella sì/no.
type fieldKind int

const (
	fText fieldKind = iota
	fChoice
	fBool
	fDir   // percorso con selettore di cartella (Ctrl+O)
	fMulti // più scelte attivabili
)

type field struct {
	label string
	kind  fieldKind
	in    input
	opts  []string
	sel   int
	on    bool
	ons   []bool   // fMulti
	dir   *dirSpec // fDir
}

// dirSpec: come si sceglie il percorso di un campo fDir.
type dirSpec struct {
	backend bool          // cartelle del backend (server remoto o locale), altrimenti di questo computer
	file    func() string // se non nil il campo è un file: la cartella scelta + questo nome
}

func textField(label, v string) *field {
	return &field{label: label, kind: fText, in: newInput(label, v)}
}
func choiceField(label string, sel int, opts ...string) *field {
	return &field{label: label, kind: fChoice, opts: opts, sel: sel}
}
func boolField(label string, on bool) *field { return &field{label: label, kind: fBool, on: on} }
func dirField(label, v string, d *dirSpec) *field {
	return &field{label: label, kind: fDir, in: newInput(label, v), dir: d}
}
func multiField(label string, opts []string, on []string) *field {
	f := &field{label: label, kind: fMulti, opts: opts, ons: make([]bool, len(opts))}
	for i, o := range opts {
		for _, x := range on {
			if x == o {
				f.ons[i] = true
			}
		}
	}
	return f
}

// selected: le opzioni attive di un campo fMulti.
func (f *field) selected() []string {
	var out []string
	for i, o := range f.opts {
		if f.ons[i] {
			out = append(out, o)
		}
	}
	return out
}

func (f *field) text() string   { return strings.TrimSpace(f.in.String()) }
func (f *field) choice() string { return f.opts[f.sel] }

// form è un modulo: Tab/frecce tra i campi, Invio avanti (sull'ultimo campo
// conferma), Ctrl+S conferma da qualunque campo, Esc annulla.
type form struct {
	title  string
	note   string
	fields []*field
	idx    int
	// submit valida e restituisce il comando da eseguire; un errore resta
	// nel modulo (che non si chiude) e viene mostrato.
	submit func() (tea.Cmd, error)
	err    string

	// procedura guidata: passi in sequenza (fields è quello del passo corrente)
	steps []*wstep
	step  int
	info  string // esito di operazioni del passo (conteggio, stima)
}

// wstep è un passo di una procedura guidata.
type wstep struct {
	title  string
	fields []*field
	note   func() string
	enter  func() tea.Cmd // all'ingresso nel passo (es. stima)
	check  func() error   // prima di passare al successivo
	action func() tea.Cmd // tasto Ctrl+T
	aHelp  string
}

// wizInfoMsg porta l'esito di un'operazione di un passo al modulo che l'ha chiesta.
type wizInfoMsg struct {
	f    *form
	step int
	text string
}

func (f *form) wizard() bool { return len(f.steps) > 0 }

func (f *form) goStep(i int) tea.Cmd {
	f.step, f.idx, f.err, f.info = i, 0, "", ""
	st := f.steps[i]
	f.fields = st.fields
	if st.enter != nil {
		return st.enter()
	}
	return nil
}

func (m *Model) openFormSpec(f *form) { m.fm = f }

func (m *Model) formKeySpec(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	f := m.fm
	var cur *field
	if f.idx < len(f.fields) {
		cur = f.fields[f.idx]
	}
	n := len(f.fields)
	key := k.String()
	if f.wizard() {
		st := f.steps[f.step]
		last := f.step == len(f.steps)-1
		switch key {
		case "esc", "pgup", "ctrl+p":
			if f.step == 0 {
				if key == "esc" {
					m.fm = nil
				}
				return m, nil
			}
			return m, f.goStep(f.step - 1)
		case "pgdown", "ctrl+n":
			return m.wizNext()
		case "ctrl+s":
			if last {
				return m.submitSpec()
			}
			return m.wizNext()
		case "ctrl+t":
			if st.action != nil {
				return m, st.action()
			}
		case "enter":
			if n == 0 || f.idx >= n-1 {
				if last {
					return m.submitSpec()
				}
				return m.wizNext()
			}
		}
	} else {
		switch key {
		case "esc":
			m.fm = nil
			return m, nil
		case "ctrl+s":
			return m.submitSpec()
		case "enter":
			if f.idx >= n-1 {
				return m.submitSpec()
			}
		}
	}
	if n == 0 {
		return m, nil
	}
	switch key {
	case "tab", "down", "enter":
		f.idx = (f.idx + 1) % n
		return m, nil
	case "shift+tab", "up":
		f.idx = (f.idx + n - 1) % n
		return m, nil
	case "ctrl+o":
		if cur.kind == fDir {
			return m, m.openDirPicker(cur)
		}
	}
	switch cur.kind {
	case fText, fDir:
		cur.in.handle(k)
	case fChoice:
		switch key {
		case "right", " ", "l":
			cur.sel = (cur.sel + 1) % len(cur.opts)
		case "left", "h":
			cur.sel = (cur.sel + len(cur.opts) - 1) % len(cur.opts)
		}
	case fBool:
		if key == " " || key == "x" {
			cur.on = !cur.on
		}
	case fMulti:
		switch key {
		case "right", "l":
			cur.sel = (cur.sel + 1) % len(cur.opts)
		case "left", "h":
			cur.sel = (cur.sel + len(cur.opts) - 1) % len(cur.opts)
		case " ", "x":
			cur.ons[cur.sel] = !cur.ons[cur.sel]
		}
	}
	return m, nil
}

// wizNext verifica il passo corrente e passa al successivo.
func (m *Model) wizNext() (tea.Model, tea.Cmd) {
	f := m.fm
	if f.step >= len(f.steps)-1 {
		return m, nil
	}
	if c := f.steps[f.step].check; c != nil {
		if err := c(); err != nil {
			f.err = err.Error()
			return m, nil
		}
	}
	return m, f.goStep(f.step + 1)
}

func (m *Model) submitSpec() (tea.Model, tea.Cmd) {
	cmd, err := m.fm.submit()
	if err != nil {
		m.fm.err = err.Error()
		return m, nil
	}
	m.fm = nil
	return m, cmd
}

func (m *Model) formSpecView() string {
	f := m.fm
	var b strings.Builder
	b.WriteString(stTitle.Render(f.title) + "\n")
	if f.wizard() {
		var chips []string
		for i, st := range f.steps {
			c := fmt.Sprintf(" %d %s ", i+1, st.title)
			switch {
			case i == f.step:
				chips = append(chips, stTabOn.Render(c))
			case i < f.step:
				chips = append(chips, stOK.Render(c))
			default:
				chips = append(chips, stDim.Render(c))
			}
		}
		b.WriteString(strings.Join(chips, stDim.Render("›")) + "\n")
		b.WriteString(stDim.Render(fmt.Sprintf("Passo %d di %d", f.step+1, len(f.steps))) + "\n")
	}
	b.WriteString("\n")
	lw := 8
	for _, fl := range f.fields {
		lw = max(lw, len([]rune(fl.label))+2)
	}
	lw = min(lw, max(12, m.w/2))
	for i, fl := range f.fields {
		mark := "  "
		if i == f.idx {
			mark = "▸ "
		}
		var v string
		switch fl.kind {
		case fText:
			v = fl.in.view(m.w-lw-4, i == f.idx)
		case fDir:
			v = fl.in.view(m.w-lw-18, i == f.idx) + stDim.Render("  [Ctrl+O sfoglia]")
		case fChoice:
			var parts []string
			for j, o := range fl.opts {
				if j == fl.sel {
					parts = append(parts, stSel.Render(" "+o+" "))
				} else {
					parts = append(parts, stDim.Render(" "+o+" "))
				}
			}
			v = strings.Join(parts, "")
		case fBool:
			if fl.on {
				v = "[x]"
			} else {
				v = "[ ]"
			}
		case fMulti:
			var parts []string
			for j, o := range fl.opts {
				box := "[ ]"
				if fl.ons[j] {
					box = "[x]"
				}
				c := box + o
				if j == fl.sel && i == f.idx {
					c = stSel.Render(c)
				} else if !fl.ons[j] {
					c = stDim.Render(c)
				}
				parts = append(parts, c)
			}
			v = strings.Join(parts, " ")
		}
		b.WriteString(mark + pad(trunc(fl.label+":", lw-1), lw) + v + "\n")
	}
	note := f.note
	if f.wizard() && f.steps[f.step].note != nil {
		note = f.steps[f.step].note()
	}
	if note != "" {
		b.WriteString("\n" + stDim.Render(wrapText(note, m.w)) + "\n")
	}
	if f.info != "" {
		b.WriteString("\n" + wrapText(f.info, m.w) + "\n")
	}
	if f.err != "" {
		b.WriteString("\n" + stErr.Render(wrapText(f.err, m.w)) + "\n")
	}
	return b.String()
}

func (m *Model) formHelp() string {
	f := m.fm
	extra := ""
	if f.idx < len(f.fields) {
		switch f.fields[f.idx].kind {
		case fDir:
			extra = " · Ctrl+O sfoglia"
		case fMulti:
			extra = " · ←→ opzione · spazio attiva"
		}
	}
	if f.wizard() {
		if a := f.steps[f.step].aHelp; a != "" {
			extra += " · Ctrl+T " + a
		}
		end := "Invio/PgGiù avanti"
		if f.step == len(f.steps)-1 {
			end = "Invio/Ctrl+S conferma"
		}
		back := "Esc/PgSu indietro"
		if f.step == 0 {
			back = "Esc annulla"
		}
		return "Tab/↑↓ campo · " + end + " · " + back + extra
	}
	return "Tab/↑↓ campo · ←→/spazio scelta · Invio avanti/conferma · Ctrl+S conferma · Esc annulla" + extra
}

func intField(f *field, name string) (int, error) {
	v, err := atoiOr0(f.text())
	if err != nil || v < 0 {
		return 0, fmt.Errorf("%s: %q non è un numero valido", name, f.text())
	}
	return v, nil
}
