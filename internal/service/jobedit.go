package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/guidocauli/scopuseye/internal/engine"
	"github.com/guidocauli/scopuseye/internal/store"
)

// EditJobReq modifica un job: i campi assenti (nil) restano invariati.
// Cambiare query, vista, divisione o anni ricomincia l'estrazione da zero.
type EditJobReq struct {
	Name          *string   `json:"name,omitempty"`
	Query         *string   `json:"query,omitempty"`
	View          *string   `json:"view,omitempty"`
	Split         *string   `json:"split,omitempty"`
	YearFrom      *int      `json:"year_from,omitempty"`
	YearTo        *int      `json:"year_to,omitempty"`
	OutputDir     *string   `json:"output_dir,omitempty"`
	ExportFormats *[]string `json:"export_formats,omitempty"`
}

// EditJobResult: il job aggiornato; Restarted indica che la definizione è
// cambiata e l'estrazione ricomincia (i documenti restano nell'archivio).
type EditJobResult struct {
	Job       store.Job `json:"job"`
	Restarted bool      `json:"restarted"`
}

// DuplicateJobReq: nome della copia (vuoto = "<nome> (copia)").
type DuplicateJobReq struct {
	Name string `json:"name,omitempty"`
}

// DirList: sottocartelle di una cartella, per scegliere la cartella di output.
// In modalità server i percorsi sono relativi alla radice dei dati (Path
// vuoto = radice); in locale sono assoluti.
type DirList struct {
	Path   string   `json:"path"`
	Parent string   `json:"parent,omitempty"`
	Top    bool     `json:"top"` // non si può salire oltre
	Dirs   []string `json:"dirs"`
	// Relative: i percorsi sono relativi alla radice dei dati del server.
	Relative bool `json:"relative"`
}

const maxDirEntries = 5000

// jobTaskRunning: c'è un task di esecuzione del job in questo processo.
func (s *Service) jobTaskRunning(id int64) bool {
	s.tasks.mu.Lock()
	defer s.tasks.mu.Unlock()
	for _, t := range s.tasks.tasks {
		t.mu.Lock()
		busy := t.info.Status == TaskRunning && t.info.Kind == TaskJobRun && t.info.JobID == id
		t.mu.Unlock()
		if busy {
			return true
		}
	}
	return false
}

func (s *Service) getJob(id int64) (*store.Job, error) {
	j, err := s.Store.GetJob(id)
	if err != nil {
		return nil, err
	}
	if j == nil {
		return nil, fmt.Errorf("%w: job %d", ErrNotFound, id)
	}
	return j, nil
}

func jobBusy(id int64) error {
	return fmt.Errorf("%w: il job %d è in esecuzione: fermalo prima di cambiarne la definizione", ErrConflict, id)
}

func (s *Service) EditJob(_ context.Context, id int64, r EditJobReq) (*EditJobResult, error) {
	j, err := s.getJob(id)
	if err != nil {
		return nil, err
	}
	var u store.JobUpdate
	if r.Name != nil {
		n := strings.TrimSpace(*r.Name)
		u.Name = &n
	}
	if r.Query != nil || r.View != nil || r.Split != nil || r.YearFrom != nil || r.YearTo != nil {
		q, v, sp, yf, yt := j.Query, j.View, j.Split, j.YearFrom, j.YearTo
		if r.Query != nil {
			q = *r.Query
		}
		if r.View != nil {
			v = *r.View
		}
		if r.Split != nil {
			sp = *r.Split
		}
		if r.YearFrom != nil {
			yf = *r.YearFrom
		}
		if r.YearTo != nil {
			yt = *r.YearTo
		}
		def, err := engine.PlanJob(q, v, sp, yf, yt)
		var bad *engine.InvalidJobError
		if errors.As(err, &bad) {
			return nil, &InvalidError{Msg: bad.Msg}
		}
		if err != nil {
			return nil, err
		}
		same := def.Query == j.Query && def.View == j.View && def.Split == j.Split &&
			(def.Split != "year" || (yf == j.YearFrom && yt == j.YearTo))
		if !same {
			if s.jobTaskRunning(id) {
				return nil, jobBusy(id)
			}
			u.Def = def
		}
	}
	if r.ExportFormats != nil {
		f, err := NormFormats(*r.ExportFormats)
		if err != nil {
			return nil, err
		}
		if f == nil {
			f = []string{}
		}
		u.Formats = &f
	}
	if r.OutputDir != nil {
		d, err := s.outputDir(*r.OutputDir)
		if err != nil {
			return nil, err
		}
		u.OutputDir = &d
	}
	switch err := s.Store.UpdateJob(id, u); {
	case errors.Is(err, store.ErrJobBusy):
		return nil, jobBusy(id)
	case errors.Is(err, sql.ErrNoRows):
		return nil, fmt.Errorf("%w: job %d", ErrNotFound, id)
	case err != nil:
		return nil, err
	}
	j, err = s.getJob(id)
	if err != nil {
		return nil, err
	}
	return &EditJobResult{Job: *j, Restarted: u.Def != nil}, nil
}

// DuplicateJob crea un nuovo job con la stessa definizione, cartella e
// formati; parte da zero (in attesa).
func (s *Service) DuplicateJob(_ context.Context, id int64, r DuplicateJobReq) (int64, error) {
	j, err := s.getJob(id)
	if err != nil {
		return 0, err
	}
	name := strings.TrimSpace(r.Name)
	if name == "" {
		if j.Name != "" {
			name = j.Name + " (copia)"
		} else {
			name = fmt.Sprintf("copia del job %d", j.ID)
		}
	}
	nid, err := engine.NewJob(s.Store, name, j.Query, j.View, j.Split, j.YearFrom, j.YearTo)
	if err != nil {
		return 0, err
	}
	f := j.ExportFormats
	if f == nil {
		f = []string{}
	}
	if err := s.Store.UpdateJob(nid, store.JobUpdate{OutputDir: &j.OutputDir, Formats: &f}); err != nil {
		return 0, err
	}
	return nid, nil
}

// ResetJob riporta il job all'inizio per eseguirlo di nuovo (i documenti già
// trovati restano nel job e non si duplicano).
func (s *Service) ResetJob(_ context.Context, id int64) error {
	if _, err := s.getJob(id); err != nil {
		return err
	}
	if s.jobTaskRunning(id) {
		return jobBusy(id)
	}
	switch err := s.Store.ResetJob(id); {
	case errors.Is(err, store.ErrJobBusy):
		return jobBusy(id)
	case errors.Is(err, sql.ErrNoRows):
		return fmt.Errorf("%w: job %d", ErrNotFound, id)
	default:
		return err
	}
}

// ListDirs elenca le sottocartelle (non nascoste) di path, per i selettori
// di cartella. Con OutputRoot (server) resta confinata sotto la radice.
func (s *Service) ListDirs(_ context.Context, path string) (*DirList, error) {
	path = strings.TrimSpace(path)
	if strings.ContainsRune(path, 0) {
		return nil, invalid("percorso non valido")
	}
	if s.OutputRoot != "" {
		return s.listServerDirs(path)
	}
	return ListLocalDirs(path)
}

// ListLocalDirs elenca le sottocartelle di una cartella di questo computer
// (vuoto o ~ = cartella home).
func ListLocalDirs(path string) (*DirList, error) {
	path = strings.TrimSpace(path)
	if strings.ContainsRune(path, 0) {
		return nil, invalid("percorso non valido")
	}
	if path == "" || path == "~" {
		h, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		path = h
	} else if strings.HasPrefix(path, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(h, path[2:])
		}
	}
	if !filepath.IsAbs(path) {
		return nil, invalid("serve un percorso assoluto")
	}
	path = filepath.Clean(path)
	dirs, err := readDirs(path, nil)
	if err != nil {
		return nil, err
	}
	l := &DirList{Path: path, Dirs: dirs}
	if p := filepath.Dir(path); p != path {
		l.Parent = p
	} else {
		l.Top = true
	}
	return l, nil
}

func (s *Service) listServerDirs(rel string) (*DirList, error) {
	root, err := filepath.Abs(s.OutputRoot)
	if err != nil {
		return nil, err
	}
	rel = filepath.Clean("/" + filepath.FromSlash(rel)) // niente risalite oltre la radice
	p := filepath.Join(root, rel)
	if _, err := safeUnder(root, p); err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: cartella %q", ErrNotFound, filepath.ToSlash(strings.TrimPrefix(rel, string(filepath.Separator))))
		}
		return nil, invalid("la cartella deve stare sotto la radice dei dati del server")
	}
	dirs, err := readDirs(p, func(full string) bool { _, err := safeUnder(root, full); return err == nil })
	if err != nil {
		return nil, err
	}
	r := filepath.ToSlash(strings.TrimPrefix(rel, string(filepath.Separator)))
	l := &DirList{Path: r, Dirs: dirs, Relative: true}
	if r == "" {
		l.Top = true
	} else if i := strings.LastIndex(r, "/"); i >= 0 {
		l.Parent = r[:i]
	}
	return l, nil
}

// readDirs: nomi delle sottocartelle visibili, ordinati senza distinguere
// maiuscole e minuscole; ok (se non nil) filtra i percorsi ammessi.
func readDirs(p string, ok func(string) bool) ([]string, error) {
	st, err := os.Stat(p)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: cartella %s", ErrNotFound, p)
		}
		return nil, err
	}
	if !st.IsDir() {
		return nil, invalid("%s non è una cartella", p)
	}
	ents, err := os.ReadDir(p)
	if err != nil {
		return nil, invalid("cartella non leggibile: %v", err)
	}
	dirs := []string{}
	for _, e := range ents {
		n := e.Name()
		if strings.HasPrefix(n, ".") {
			continue
		}
		full := filepath.Join(p, n)
		isDir := e.IsDir()
		if e.Type()&os.ModeSymlink != 0 {
			if fi, err := os.Stat(full); err == nil && fi.IsDir() {
				isDir = true
			}
		}
		if !isDir || (ok != nil && !ok(full)) {
			continue
		}
		dirs = append(dirs, n)
		if len(dirs) >= maxDirEntries {
			break
		}
	}
	sort.Slice(dirs, func(i, k int) bool { return strings.ToLower(dirs[i]) < strings.ToLower(dirs[k]) })
	return dirs, nil
}
