package tui

import (
	"slices"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/guidocauli/scopuseye/internal/listsort"
)

// col è una colonna di un elenco: titolo, chiave d'ordinamento ("" = non
// ordinabile), larghezza (0 = lo spazio che resta), allineamento.
type col struct {
	title string
	key   string
	w     int
	right bool
	desc0 bool                // al primo clic ordina in modo decrescente (es. citazioni)
	style func(string) string // stile della cella (righe non selezionate)
	minW  int                 // larghezza minima del terminale per mostrarla (0 = sempre)
}

type sortState struct {
	key  string
	desc bool
}

// visibleCols toglie le colonne facoltative che non stanno nel terminale.
func visibleCols(cols []col, w int) []col {
	var out []col
	for _, c := range cols {
		if c.minW == 0 || w >= c.minW {
			out = append(out, c)
		}
	}
	return out
}

// widths calcola le larghezze: le colonne fisse come indicato, quella a 0
// prende lo spazio rimanente (almeno 10). Una colonna vuota separa le celle.
func widths(cols []col, total int) []int {
	ws := make([]int, len(cols))
	fixed, flex := 0, -1
	for i, c := range cols {
		if c.w == 0 {
			flex = i
			continue
		}
		ws[i] = c.w
		fixed += c.w + 1
	}
	if flex >= 0 {
		ws[flex] = max(10, total-fixed-1)
	}
	return ws
}

func cell(s string, w int, right bool) string {
	s = trunc(s, w)
	if right {
		if l := lipgloss.Width(s); l < w {
			return strings.Repeat(" ", w-l) + s
		}
		return s
	}
	return pad(s, w)
}

// hdrZone registra dove sono le intestazioni sullo schermo, per il clic.
type hdrZone struct {
	list string
	y    int
	xs   [][2]int
	keys []string
}

// header disegna l'intestazione con l'indicatore d'ordinamento e ne
// registra le zone cliccabili (y è la riga dello schermo).
func (m *Model) header(list string, cols []col, ws []int, st sortState, y int) string {
	var b strings.Builder
	z := hdrZone{list: list, y: y}
	x := 0
	for i, c := range cols {
		t := c.title
		if c.key != "" && c.key == st.key {
			if st.desc {
				t += "▼"
			} else {
				t += "▲"
			}
		}
		s := cell(t, ws[i], c.right)
		if c.key != "" && c.key == st.key {
			s = stTitle.Render(s)
		} else {
			s = stDim.Render(s)
		}
		b.WriteString(s)
		if i < len(cols)-1 {
			b.WriteString(" ")
		}
		z.xs = append(z.xs, [2]int{x, x + ws[i]})
		z.keys = append(z.keys, c.key)
		x += ws[i] + 1
	}
	m.hdrs = append(m.hdrs, z)
	return b.String()
}

// row disegna una riga; sel la mostra in negativo (senza stili delle celle).
func row(cols []col, ws []int, vals []string, sel bool, w int) string {
	var b strings.Builder
	for i, c := range cols {
		s := cell(vals[i], ws[i], c.right)
		if !sel && c.style != nil {
			s = c.style(s)
		}
		b.WriteString(s)
		if i < len(cols)-1 {
			b.WriteString(" ")
		}
	}
	if sel {
		return stSel.Render(pad(trunc(b.String(), w), w))
	}
	return b.String()
}

// nextSort passa alla colonna ordinabile successiva (tasto s).
func nextSort(cols []col, st sortState) sortState {
	var keys []col
	for _, c := range cols {
		if c.key != "" {
			keys = append(keys, c)
		}
	}
	if len(keys) == 0 {
		return st
	}
	i := slices.IndexFunc(keys, func(c col) bool { return c.key == st.key })
	c := keys[(i+1)%len(keys)]
	return sortState{key: c.key, desc: c.desc0}
}

// clickSort: clic su un'intestazione (stessa colonna = verso opposto).
func clickSort(cols []col, st sortState, key string) sortState {
	if key == st.key {
		return sortState{key: key, desc: !st.desc}
	}
	for _, c := range cols {
		if c.key == key {
			return sortState{key: key, desc: c.desc0}
		}
	}
	return st
}

// sortBy ordina in modo stabile secondo lo stato d'ordinamento.
func sortBy[T any](xs []T, st sortState, cmps listsort.Cmps[T]) {
	listsort.Sort(xs, st.key, st.desc, cmps)
}

// docSort converte tra lo stato d'ordinamento e la chiave dell'archivio.
func docSort(s string) sortState {
	if s == "" {
		return sortState{key: "cited", desc: true}
	}
	if strings.HasPrefix(s, "-") {
		return sortState{key: s[1:], desc: true}
	}
	return sortState{key: s}
}

func (st sortState) docKey() string {
	if st.desc {
		return "-" + st.key
	}
	return st.key
}

// sortLabel: descrizione dell'ordinamento per la riga di stato.
func sortLabel(cols []col, st sortState) string {
	for _, c := range cols {
		if c.key == st.key {
			if st.desc {
				return c.title + " ▼"
			}
			return c.title + " ▲"
		}
	}
	return ""
}
