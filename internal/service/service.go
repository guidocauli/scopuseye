package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/guidocauli/scopuseye/internal/engine"
	"github.com/guidocauli/scopuseye/internal/export"
	"github.com/guidocauli/scopuseye/internal/model"
	"github.com/guidocauli/scopuseye/internal/oa"
	"github.com/guidocauli/scopuseye/internal/scopus"
	"github.com/guidocauli/scopuseye/internal/store"
	"github.com/guidocauli/scopuseye/internal/version"
)

// ErrNoClient: operazione che richiede la API key, non configurata.
var ErrNoClient = errors.New("API key non configurata: operazione non disponibile")

// Service è l'implementazione locale di Backend.
type Service struct {
	Store    *store.Store
	Client   *scopus.Client // nil = sola consultazione dei dati locali
	OA       *oa.Client
	FilesDir string
	// OutputRoot, se impostata (modalità server), è l'unica radice ammessa per
	// le cartelle di output dei job: i percorsi relativi vi vengono risolti e
	// quelli fuori sono rifiutati, perché un client remoto non deve poter far
	// scrivere il server in posizioni arbitrarie.
	OutputRoot string

	tasks *taskMgr
	cmu   sync.RWMutex // protegge Client e OA quando vengono sostituiti a caldo
}

// clients restituisce i client correnti (sostituibili con SetClients).
func (s *Service) clients() (*scopus.Client, *oa.Client) {
	s.cmu.RLock()
	defer s.cmu.RUnlock()
	return s.Client, s.OA
}

// Clients restituisce i client correnti (es. per la verifica delle API).
func (s *Service) Clients() (*scopus.Client, *oa.Client) { return s.clients() }

// SetClients sostituisce i client (es. dopo aver cambiato API key o profilo
// dalla GUI) senza riavviare: i task già in corso finiscono con i vecchi.
func (s *Service) SetClients(c *scopus.Client, o *oa.Client) {
	s.cmu.Lock()
	s.Client, s.OA = c, o
	s.cmu.Unlock()
}

func New(st *store.Store, c *scopus.Client, o *oa.Client, filesDir string) *Service {
	return &Service{Store: st, Client: c, OA: o, FilesDir: filesDir, tasks: newTaskMgr()}
}

var _ Backend = (*Service)(nil)

func (s *Service) Version(context.Context) (VersionInfo, error) {
	return VersionInfo{Name: version.Name, Version: version.Version, Credits: version.Credits}, nil
}

var quotaAPIs = []string{scopus.APISearch, scopus.APIAbstract, scopus.APIArticle}

func (s *Service) Quota(context.Context) ([]QuotaInfo, error) {
	out := []QuotaInfo{}
	for _, api := range quotaAPIs {
		if q, ok := s.Store.LoadQuota(api); ok {
			out = append(out, QuotaInfo{API: api, Limit: q.Limit, Remaining: q.Remaining, Reset: q.Reset, Updated: q.Updated})
		}
	}
	return out, nil
}

func (s *Service) ForgetQuota(context.Context) error {
	if c, _ := s.clients(); c != nil {
		c.ForgetQuota()
	}
	return s.Store.ForgetQuota()
}

const (
	maxSearchLimit  = 2000
	defaultSearchLn = 25
)

func normView(v string) (string, error) {
	v = strings.ToUpper(strings.TrimSpace(v))
	switch v {
	case "":
		return "STANDARD", nil
	case "STANDARD", "COMPLETE":
		return v, nil
	}
	return "", invalid("vista %q non valida (STANDARD|COMPLETE)", v)
}

func (s *Service) Search(ctx context.Context, r SearchReq) (*SearchResult, error) {
	cl, _ := s.clients()
	if cl == nil {
		return nil, ErrNoClient
	}
	if strings.TrimSpace(r.Query) == "" {
		return nil, invalid("query vuota")
	}
	view, err := normView(r.View)
	if err != nil {
		return nil, err
	}
	if r.Limit < 0 || r.Limit > maxSearchLimit {
		return nil, invalid("limit deve essere tra 0 e %d", maxSearchLimit)
	}
	if r.CountOnly {
		p, _, err := cl.Search(ctx, scopus.SearchParams{Query: r.Query, View: "STANDARD", Count: 1})
		if err != nil {
			return nil, err
		}
		return &SearchResult{Total: p.Total}, nil
	}
	limit := r.Limit
	if limit == 0 {
		limit = defaultSearchLn
	}
	res := &SearchResult{}
	cursor := "*"
	for len(res.Docs) < limit {
		want := min(scopus.PageSize(view, 0), limit-len(res.Docs))
		p, _, err := cl.Search(ctx, scopus.SearchParams{Query: r.Query, View: view, Count: want, Cursor: cursor, Sort: r.Sort})
		if err != nil {
			return nil, err
		}
		res.Total = p.Total
		res.Docs = append(res.Docs, p.Docs...)
		if len(p.Docs) == 0 || p.NextCursor == "" || p.NextCursor == cursor || len(res.Docs) >= p.Total {
			break
		}
		cursor = p.NextCursor
	}
	if len(res.Docs) > limit {
		res.Docs = res.Docs[:limit]
	}
	return res, nil
}

func (s *Service) Estimate(ctx context.Context, r EstimateReq) (*engine.Estimate, error) {
	cl, _ := s.clients()
	if cl == nil {
		return nil, ErrNoClient
	}
	if strings.TrimSpace(r.Query) == "" {
		return nil, invalid("query vuota")
	}
	view, err := normView(r.View)
	if err != nil {
		return nil, err
	}
	p, _, err := cl.Search(ctx, scopus.SearchParams{Query: r.Query, View: "STANDARD", Count: 1})
	if err != nil {
		return nil, err
	}
	lim := func(api string) int {
		if q, ok := cl.QuotaState(api); ok {
			return q.Limit
		}
		return 0
	}
	e := engine.MakeEstimate(p.Total, view, lim(scopus.APISearch), lim(scopus.APIAbstract))
	return &e, nil
}

func (s *Service) Jobs(context.Context) ([]store.Job, error) {
	j, err := s.Store.ListJobs()
	if j == nil {
		j = []store.Job{}
	}
	return j, err
}

func (s *Service) Job(_ context.Context, id int64) (*JobDetail, error) {
	j, err := s.Store.GetJob(id)
	if err != nil {
		return nil, err
	}
	if j == nil {
		return nil, fmt.Errorf("%w: job %d", ErrNotFound, id)
	}
	parts, err := s.Store.Parts(id)
	if err != nil {
		return nil, err
	}
	if parts == nil {
		parts = []store.Part{}
	}
	st, err := s.Store.Stats(id)
	if err != nil {
		return nil, err
	}
	return &JobDetail{Job: *j, Parts: parts, Stats: st}, nil
}

func (s *Service) NewJob(_ context.Context, r NewJobReq) (int64, error) {
	dir, err := s.outputDir(r.OutputDir)
	if err != nil {
		return 0, err
	}
	formats, err := NormFormats(r.ExportFormats)
	if err != nil {
		return 0, err
	}
	id, err := engine.NewJob(s.Store, r.Name, r.Query, r.View, r.Split, r.YearFrom, r.YearTo)
	var bad *engine.InvalidJobError
	if errors.As(err, &bad) {
		return 0, &InvalidError{Msg: bad.Msg}
	}
	if err != nil {
		return 0, err
	}
	if dir != "" {
		if err := s.Store.SetJobOutputDir(id, dir); err != nil {
			return 0, err
		}
	}
	if len(formats) > 0 {
		if err := s.Store.SetJobExportFormats(id, formats); err != nil {
			return 0, err
		}
	}
	return id, nil
}

// NormFormats valida e normalizza una lista di formati (senza ripetizioni).
func NormFormats(in []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, f := range in {
		for _, p := range strings.Split(f, ",") {
			if strings.TrimSpace(p) == "" {
				continue
			}
			c := export.Canonical(p)
			if c == "" {
				return nil, invalid("formato %q non valido (%s)", strings.TrimSpace(p), strings.Join(export.Formats, "|"))
			}
			if !seen[c] {
				seen[c] = true
				out = append(out, c)
			}
		}
	}
	return out, nil
}

func (s *Service) SetJobExportFormats(_ context.Context, id int64, formats []string) ([]string, error) {
	f, err := NormFormats(formats)
	if err != nil {
		return nil, err
	}
	if err := s.Store.SetJobExportFormats(id, f); errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: job %d", ErrNotFound, id)
	} else if err != nil {
		return nil, err
	}
	if f == nil {
		f = []string{}
	}
	return f, nil
}

// JobExportDir è la cartella in cui finiscono le esportazioni del job: la sua
// cartella di output, altrimenti <data_dir>/exports/job-N.
func (s *Service) JobExportDir(j *store.Job) string {
	if j.OutputDir != "" {
		return j.OutputDir
	}
	return filepath.Join(filepath.Dir(s.FilesDir), "exports", fmt.Sprintf("job-%d", j.ID))
}

func (s *Service) ExportJob(ctx context.Context, id int64, formats []string) ([]string, error) {
	j, err := s.Store.GetJob(id)
	if err != nil {
		return nil, err
	}
	if j == nil {
		return nil, fmt.Errorf("%w: job %d", ErrNotFound, id)
	}
	fs := j.ExportFormats
	if formats != nil {
		if fs, err = NormFormats(formats); err != nil {
			return nil, err
		}
	}
	if len(fs) == 0 {
		return nil, invalid("nessun formato: indicane almeno uno o impostali nel job")
	}
	dir := s.JobExportDir(j)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	var out []string
	for _, f := range fs {
		p := filepath.Join(dir, fmt.Sprintf("job-%d.%s", id, export.Ext(f)))
		if err := writeAtomic(p, func(w io.Writer) error { return s.Export(ctx, w, f, id, true) }); err != nil {
			return out, fmt.Errorf("%s: %w", f, err)
		}
		out = append(out, p)
	}
	return out, nil
}

// writeAtomic scrive in un file temporaneo e lo rinomina solo a successo.
func writeAtomic(path string, write func(io.Writer) error) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".export-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := write(tmp); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o640); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// AutoExport aggiorna le esportazioni automatiche dei job: jobID>0 un solo
// job, 0 tutti quelli con formati impostati. Gli esiti vanno a logf.
func (s *Service) AutoExport(ctx context.Context, jobID int64, logf func(string, ...any)) {
	var jobs []store.Job
	if jobID > 0 {
		if j, err := s.Store.GetJob(jobID); err == nil && j != nil {
			jobs = []store.Job{*j}
		}
	} else {
		jobs, _ = s.Store.ListJobs()
	}
	for _, j := range jobs {
		if len(j.ExportFormats) == 0 {
			continue
		}
		files, err := s.ExportJob(ctx, j.ID, nil)
		if err != nil {
			logf("esportazione del job %d: %v", j.ID, err)
			continue
		}
		logf("job %d esportato in %s: %s", j.ID, filepath.Dir(files[0]), strings.Join(baseNames(files), ", "))
	}
}

func baseNames(ps []string) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = filepath.Base(p)
	}
	return out
}

func (s *Service) SetJobOutputDir(_ context.Context, id int64, dir string) (string, error) {
	d, err := s.outputDir(dir)
	if err != nil {
		return "", err
	}
	if err := s.Store.SetJobOutputDir(id, d); errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("%w: job %d", ErrNotFound, id)
	} else if err != nil {
		return "", err
	}
	return d, nil
}

// outputDir normalizza e verifica una cartella di output e la crea. Senza
// OutputRoot (uso locale) serve un percorso assoluto (~ ammesso); con
// OutputRoot i percorsi relativi vi vengono risolti e quelli fuori rifiutati.
func (s *Service) outputDir(dir string) (string, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return "", nil
	}
	if strings.ContainsRune(dir, 0) {
		return "", invalid("cartella di output non valida")
	}
	if strings.HasPrefix(dir, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			dir = filepath.Join(h, dir[2:])
		}
	}
	if s.OutputRoot != "" {
		root, err := filepath.Abs(s.OutputRoot)
		if err != nil {
			return "", err
		}
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(root, dir)
		}
		dir = filepath.Clean(dir)
		// prima il controllo sul percorso, poi la creazione, poi i link simbolici
		if rel, err := filepath.Rel(root, dir); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return "", invalid("la cartella di output deve stare sotto la radice dei dati del server")
		}
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return "", invalid("cartella di output: %v", err)
		}
		if _, err := safeUnder(root, dir); err != nil {
			return "", invalid("la cartella di output deve stare sotto la radice dei dati del server")
		}
		return dir, nil
	}
	if !filepath.IsAbs(dir) {
		return "", invalid("la cartella di output deve essere un percorso assoluto")
	}
	dir = filepath.Clean(dir)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", invalid("cartella di output: %v", err)
	}
	return dir, nil
}

func (s *Service) DeleteJob(_ context.Context, id int64) error {
	j, err := s.Store.GetJob(id)
	if err != nil {
		return err
	}
	if j == nil {
		return fmt.Errorf("%w: job %d", ErrNotFound, id)
	}
	s.tasks.mu.Lock()
	for _, t := range s.tasks.tasks {
		t.mu.Lock()
		busy := t.info.Status == TaskRunning && t.info.Kind == TaskJobRun && t.info.JobID == id
		t.mu.Unlock()
		if busy {
			s.tasks.mu.Unlock()
			return fmt.Errorf("%w: il job %d è in esecuzione", ErrConflict, id)
		}
	}
	s.tasks.mu.Unlock()
	if err := s.Store.DeleteJob(id); errors.Is(err, store.ErrJobBusy) {
		return fmt.Errorf("%w: il job %d è in esecuzione in un altro processo", ErrConflict, id)
	} else if err != nil {
		return err
	}
	return nil
}

func (s *Service) Docs(_ context.Context, q store.DocQuery) (*DocPage, error) {
	docs, total, err := s.Store.QueryDocs(q)
	if err != nil {
		if strings.Contains(err.Error(), "non valido") {
			return nil, &InvalidError{Msg: err.Error()}
		}
		return nil, err
	}
	if docs == nil {
		docs = nil
	}
	return &DocPage{Total: total, Docs: docs}, nil
}

func (s *Service) Doc(_ context.Context, id string) (*DocDetail, error) {
	d, err := s.Store.GetDoc(id, true)
	if err != nil {
		return nil, err
	}
	if d == nil {
		return nil, fmt.Errorf("%w: documento %s", ErrNotFound, id)
	}
	files, err := s.Store.FilesOf(d.EID)
	if err != nil {
		return nil, err
	}
	return &DocDetail{Doc: *d, Files: files}, nil
}

func (s *Service) Stats(_ context.Context, jobID int64) (*StatsInfo, error) {
	st, err := s.Store.Stats(jobID)
	if err != nil {
		return nil, err
	}
	fs, err := s.Store.FileStats(jobID)
	if err != nil {
		return nil, err
	}
	return &StatsInfo{Docs: st, Files: fs}, nil
}

func (s *Service) Export(ctx context.Context, w io.Writer, format string, jobID int64, refs bool) error {
	ew, err := export.New(format, w)
	if err != nil {
		return invalid("%v", err)
	}
	err = s.Store.EachDoc(store.DocFilter{JobID: jobID, WithRefs: refs}, func(d model.Document) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return ew.Add(d)
	})
	if err != nil {
		return err // niente Close: non si scrive (né si svuota il buffer) dopo un errore
	}
	return ew.Close()
}

// File apre un full text salvato. Il percorso viene sempre dal database e
// deve restare dentro FilesDir (difesa contro percorsi manipolati).
func (s *Service) File(_ context.Context, eid, format string) (io.ReadCloser, string, error) {
	if format != "pdf" && format != "xml" {
		return nil, "", invalid("formato %q non valido (pdf|xml)", format)
	}
	recs, err := s.Store.FilesOf(eid)
	if err != nil {
		return nil, "", err
	}
	for _, r := range recs {
		if r.Fmt != format || r.Status != store.FileOK {
			continue
		}
		p, err := s.servable(r.Path)
		if errors.Is(err, os.ErrNotExist) {
			return nil, "", fmt.Errorf("%w: il file non è più su disco", ErrNotFound)
		}
		if err != nil {
			return nil, "", fmt.Errorf("%w: il file di %s è fuori dalla directory dei dati (scaricato con fetch --dir?) e non viene servito", ErrNotFound, eid)
		}
		f, err := os.Open(p)
		if err != nil {
			if os.IsNotExist(err) {
				return nil, "", fmt.Errorf("%w: il file non è più su disco", ErrNotFound)
			}
			return nil, "", err
		}
		return f, filepath.Base(p), nil
	}
	return nil, "", fmt.Errorf("%w: nessun %s per %s", ErrNotFound, format, eid)
}

// servable verifica che p stia nella cartella predefinita dei file o in una
// delle cartelle di output dei job (o sotto OutputRoot).
func (s *Service) servable(p string) (string, error) {
	roots := []string{s.FilesDir}
	if s.OutputRoot != "" {
		roots = append(roots, s.OutputRoot)
	}
	if ds, err := s.Store.OutputDirs(); err == nil {
		roots = append(roots, ds...)
	}
	var last error = errors.New("percorso vuoto")
	for _, r := range roots {
		if r == "" {
			continue
		}
		if _, err := os.Stat(r); err != nil {
			continue
		}
		q, err := safeUnder(r, p)
		if err == nil {
			return q, nil
		}
		last = err
	}
	return "", last
}

// safeUnder verifica che p (dopo la risoluzione dei link) sia dentro base.
func safeUnder(base, p string) (string, error) {
	if base == "" || p == "" {
		return "", errors.New("percorso vuoto")
	}
	b, err := filepath.EvalSymlinks(base)
	if err != nil {
		return "", err
	}
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(b, r)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", errors.New("fuori dalla directory dei file")
	}
	return r, nil
}

var _ = time.Second
