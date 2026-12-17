package tui

import (
	"errors"
	"path"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/guidocauli/scopuseye/internal/service"
)

// dirPicker è il selettore di cartella: sfoglia le cartelle del backend
// (sul server remoto, relative alla sua radice) o di questo computer.
type dirPicker struct {
	f       *field
	backend bool
	cur     *service.DirList
	idx     int // 0 = usa questa cartella, poi la cartella superiore, poi le sottocartelle
	err     string
	loading bool
	newName *input // nome della nuova sottocartella in digitazione
	gen     int
}

type dirListMsg struct {
	gen      int
	l        *service.DirList
	err      error
	fallback bool // era il percorso iniziale: in caso di errore si riparte dalla radice
}

// openDirPicker apre il selettore partendo dal valore del campo.
func (m *Model) openDirPicker(f *field) tea.Cmd {
	m.dp = &dirPicker{f: f, backend: f.dir.backend}
	start := strings.TrimSpace(f.in.String())
	if f.dir.file != nil && start != "" {
		start = m.dirOf(start, f.dir.backend)
	}
	if !m.remoteDirs(f.dir.backend) {
		start = expandHome(start)
	}
	return m.listDirs(start, true)
}

// remoteDirs: i percorsi sono relativi alla radice del server.
func (m *Model) remoteDirs(backend bool) bool { return backend && m.Remote }

func (m *Model) dirOf(p string, backend bool) string {
	if m.remoteDirs(backend) {
		return path.Dir(p)
	}
	return filepath.Dir(p)
}

func (m *Model) listDirs(p string, fallback bool) tea.Cmd {
	d := m.dp
	d.gen++
	d.loading, d.err = true, ""
	gen, backend := d.gen, d.backend
	return func() tea.Msg {
		var l *service.DirList
		var err error
		if backend {
			l, err = m.be.ListDirs(m.ctx(), p)
		} else {
			l, err = service.ListLocalDirs(p)
		}
		return dirListMsg{gen: gen, l: l, err: err, fallback: fallback && p != ""}
	}
}

func (m *Model) dirLoaded(v dirListMsg) tea.Cmd {
	d := m.dp
	if d == nil || v.gen != d.gen {
		return nil
	}
	d.loading = false
	if v.err != nil {
		if v.fallback { // la cartella del campo non esiste ancora: si parte dalla radice
			return m.listDirs("", false)
		}
		d.err = v.err.Error()
		return nil
	}
	d.cur, d.idx = v.l, 0
	return nil
}

// entries: righe del selettore.
func (d *dirPicker) entries() []string {
	if d.cur == nil {
		return nil
	}
	e := []string{"✓ usa questa cartella"}
	if !d.cur.Top {
		e = append(e, "↑ cartella superiore")
	}
	for _, n := range d.cur.Dirs {
		e = append(e, "▸ "+n)
	}
	return e
}

func (d *dirPicker) join(name string) string {
	if d.cur.Relative {
		return path.Join(d.cur.Path, name)
	}
	return filepath.Join(d.cur.Path, name)
}

// pick imposta il campo con la cartella scelta (o il file nella cartella).
func (m *Model) pick(dir string) {
	f := m.dp.f
	if f.dir.file != nil {
		if m.dp.cur.Relative {
			dir = path.Join(dir, f.dir.file())
		} else {
			dir = filepath.Join(dir, f.dir.file())
		}
	}
	f.in.set(dir)
	m.dp = nil
}

func validDirName(n string) error {
	if n == "" || n == "." || n == ".." || strings.ContainsAny(n, `/\`) || strings.ContainsRune(n, 0) {
		return errors.New("nome di cartella non valido")
	}
	return nil
}

func (m *Model) dirKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	d := m.dp
	if d.newName != nil {
		switch k.Type {
		case tea.KeyEsc:
			d.newName = nil
		case tea.KeyEnter:
			n := strings.TrimSpace(d.newName.String())
			if err := validDirName(n); err != nil {
				d.err = err.Error()
				return m, nil
			}
			if d.cur != nil {
				m.pick(d.join(n)) // la cartella viene creata quando la si usa
			}
		default:
			d.newName.handle(k)
		}
		return m, nil
	}
	ents := d.entries()
	switch k.String() {
	case "esc", "q":
		m.dp = nil
	case "down", "j":
		d.idx = min(d.idx+1, max(0, len(ents)-1))
	case "up", "k":
		d.idx = max(0, d.idx-1)
	case "home", "g":
		d.idx = 0
	case "end", "G":
		d.idx = max(0, len(ents)-1)
	case "left", "backspace", "h":
		if d.cur != nil && !d.cur.Top && !d.loading {
			return m, m.listDirs(d.cur.Parent, false)
		}
	case "n":
		if d.cur != nil {
			in := newInput("Nuova cartella", "")
			d.newName, d.err = &in, ""
		}
	case "enter", "right", "l":
		if d.cur == nil || d.loading || d.idx >= len(ents) {
			return m, nil
		}
		i := d.idx
		if i == 0 {
			if k.String() == "enter" {
				m.pick(d.cur.Path)
			}
			return m, nil
		}
		if !d.cur.Top {
			if i == 1 {
				return m, m.listDirs(d.cur.Parent, false)
			}
			i--
		}
		return m, m.listDirs(d.join(d.cur.Dirs[i-1]), false)
	}
	return m, nil
}

func (m *Model) dirView() string {
	d := m.dp
	var b strings.Builder
	where := "Cartelle di questo computer"
	if m.remoteDirs(d.backend) {
		where = "Cartelle del server (relative alla radice dei dati)"
	}
	b.WriteString(stTitle.Render("Scegli la cartella") + "  " + stDim.Render(where) + "\n")
	cur := "…"
	if d.cur != nil {
		cur = d.cur.Path
		if d.cur.Relative && cur == "" {
			cur = "(radice)"
		}
	}
	b.WriteString(trunc("Cartella: "+cur, m.w) + "\n")
	if d.newName != nil {
		b.WriteString("Nome della nuova sottocartella: " + d.newName.view(m.w-34, true) + "\n")
		b.WriteString(stDim.Render("Invio conferma (verrà creata quando la si usa) · Esc annulla") + "\n")
	}
	if d.err != "" {
		b.WriteString(stErr.Render(trunc(d.err, m.w)) + "\n")
	}
	if d.loading {
		b.WriteString(stDim.Render("caricamento…") + "\n")
	}
	ents := d.entries()
	if d.cur != nil && len(d.cur.Dirs) == 0 {
		ents = append(ents, stDim.Render("  (nessuna sottocartella)"))
	}
	from, to := visible(d.idx, len(ents), m.bodyRoom()-lines(&b))
	for i := from; i < to; i++ {
		line := "  " + ents[i]
		if i == d.idx {
			b.WriteString(stSel.Render(pad(trunc(line, m.w), m.w)) + "\n")
		} else {
			b.WriteString(trunc(line, m.w) + "\n")
		}
	}
	return b.String()
}
