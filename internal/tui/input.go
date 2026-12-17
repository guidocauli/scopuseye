package tui

import (
	tea "github.com/charmbracelet/bubbletea"
)

// input è un campo di testo a riga singola (senza dipendenze extra).
type input struct {
	label string
	val   []rune
	pos   int
}

func newInput(label, v string) input { r := []rune(v); return input{label: label, val: r, pos: len(r)} }

func (in *input) String() string { return string(in.val) }

// set sostituisce il contenuto e porta il cursore in fondo.
func (in *input) set(v string) { in.val = []rune(v); in.pos = len(in.val) }

// handle gestisce un tasto; restituisce true se l'ha consumato.
func (in *input) handle(k tea.KeyMsg) bool {
	switch k.Type {
	case tea.KeyRunes, tea.KeySpace:
		rs := k.Runes
		if k.Type == tea.KeySpace {
			rs = []rune{' '}
		}
		in.val = append(in.val[:in.pos], append(append([]rune{}, rs...), in.val[in.pos:]...)...)
		in.pos += len(rs)
	case tea.KeyBackspace:
		if in.pos > 0 {
			in.val = append(in.val[:in.pos-1], in.val[in.pos:]...)
			in.pos--
		}
	case tea.KeyDelete:
		if in.pos < len(in.val) {
			in.val = append(in.val[:in.pos], in.val[in.pos+1:]...)
		}
	case tea.KeyLeft:
		if in.pos > 0 {
			in.pos--
		}
	case tea.KeyRight:
		if in.pos < len(in.val) {
			in.pos++
		}
	case tea.KeyHome, tea.KeyCtrlA:
		in.pos = 0
	case tea.KeyEnd, tea.KeyCtrlE:
		in.pos = len(in.val)
	case tea.KeyCtrlU:
		in.val, in.pos = nil, 0
	default:
		return false
	}
	return true
}

// view disegna il campo con il cursore, scorrendo se più largo di w.
func (in *input) view(w int, focus bool) string {
	if w < 8 {
		w = 8
	}
	rs := append([]rune{}, in.val...)
	pos := in.pos
	if focus {
		rs = append(rs[:pos], append([]rune{'▏'}, rs[pos:]...)...)
	}
	start := 0
	if len(rs) > w {
		start = pos + 1 - w
		if start < 0 {
			start = 0
		}
		if start+w > len(rs) {
			start = len(rs) - w
		}
		rs = rs[start : start+w]
	}
	return string(rs)
}
