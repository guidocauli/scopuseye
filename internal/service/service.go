package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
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

	tasks *taskMgr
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
	if s.Client != nil {
		s.Client.ForgetQuota()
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
	if s.Client == nil {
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
		p, _, err := s.Client.Search(ctx, scopus.SearchParams{Query: r.Query, View: "STANDARD", Count: 1})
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
		p, _, err := s.Client.Search(ctx, scopus.SearchParams{Query: r.Query, View: view, Count: want, Cursor: cursor, Sort: r.Sort})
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
	if s.Client == nil {
		return nil, ErrNoClient
	}
	if strings.TrimSpace(r.Query) == "" {
		return nil, invalid("query vuota")
	}
	view, err := normView(r.View)
	if err != nil {
		return nil, err
	}
	p, _, err := s.Client.Search(ctx, scopus.SearchParams{Query: r.Query, View: "STANDARD", Count: 1})
	if err != nil {
		return nil, err
	}
	lim := func(api string) int {
		if q, ok := s.Client.QuotaState(api); ok {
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
	id, err := engine.NewJob(s.Store, r.Name, r.Query, r.View, r.Split, r.YearFrom, r.YearTo)
	var bad *engine.InvalidJobError
	if errors.As(err, &bad) {
		return 0, &InvalidError{Msg: bad.Msg}
	}
	return id, err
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
		p, err := safeUnder(s.FilesDir, r.Path)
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
