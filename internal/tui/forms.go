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
)

type field struct {
	label string
	kind  fieldKind
	in    input
	opts  []string
	sel   int
	on    bool
}

func textField(label, v string) *field {
	return &field{label: label, kind: fText, in: newInput(label, v)}
}
func choiceField(label string, sel int, opts ...string) *field {
	return &field{label: label, kind: fChoice, opts: opts, sel: sel}
}
func boolField(label string, on bool) *field { return &field{label: label, kind: fBool, on: on} }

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
}

func (m *Model) openFormSpec(f *form) { m.fm = f }

func (m *Model) formKeySpec(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	f := m.fm
	cur := f.fields[f.idx]
	switch k.String() {
	case "esc":
		m.fm = nil
		return m, nil
	case "tab", "down":
		f.idx = (f.idx + 1) % len(f.fields)
		return m, nil
	case "shift+tab", "up":
		f.idx = (f.idx + len(f.fields) - 1) % len(f.fields)
		return m, nil
	case "ctrl+s":
		return m.submitSpec()
	case "enter":
		if f.idx < len(f.fields)-1 {
			f.idx++
			return m, nil
		}
		return m.submitSpec()
	}
	switch cur.kind {
	case fText:
		cur.in.handle(k)
	case fChoice:
		switch k.String() {
		case "right", " ", "l":
			cur.sel = (cur.sel + 1) % len(cur.opts)
		case "left", "h":
			cur.sel = (cur.sel + len(cur.opts) - 1) % len(cur.opts)
		}
	case fBool:
		if k.String() == " " || k.String() == "x" {
			cur.on = !cur.on
		}
	}
	return m, nil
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
	b.WriteString(stTitle.Render(f.title) + "\n\n")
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
		}
		b.WriteString(mark + pad(trunc(fl.label+":", lw-1), lw) + v + "\n")
	}
	if f.note != "" {
		b.WriteString("\n" + stDim.Render(f.note) + "\n")
	}
	if f.err != "" {
		b.WriteString("\n" + stErr.Render(f.err) + "\n")
	}
	return b.String()
}

func formHelp() string {
	return "Tab/↑↓ campo · ←→/spazio scelta · Invio avanti/conferma · Ctrl+S conferma · Esc annulla"
}

func intField(f *field, name string) (int, error) {
	v, err := atoiOr0(f.text())
	if err != nil || v < 0 {
		return 0, fmt.Errorf("%s: %q non è un numero valido", name, f.text())
	}
	return v, nil
}
