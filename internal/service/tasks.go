package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/guidocauli/scopuseye/internal/engine"
	"github.com/guidocauli/scopuseye/internal/scopus"
)

const (
	maxLogLines  = 200
	maxKeptTasks = 50
)

// Event è un aggiornamento di un task (log o cambio di stato).
type Event struct {
	Type string   `json:"type"` // log | status
	Line string   `json:"line,omitempty"`
	Task TaskInfo `json:"task"`
}

type task struct {
	mu     sync.Mutex
	info   TaskInfo
	cancel context.CancelFunc
	subs   map[chan Event]struct{}
}

func (t *task) snapshot() TaskInfo {
	t.mu.Lock()
	defer t.mu.Unlock()
	c := t.info
	c.Log = append([]string(nil), t.info.Log...)
	return c
}

func (t *task) emit(typ, line string) {
	t.mu.Lock()
	ev := Event{Type: typ, Line: line, Task: t.info}
	ev.Task.Log = nil // il log completo si ottiene con lo snapshot
	for ch := range t.subs {
		select {
		case ch <- ev:
		default: // iscritto lento: perde l'evento, riallinea con lo snapshot
		}
	}
	t.mu.Unlock()
}

func (t *task) logf(format string, a ...any) {
	line := fmt.Sprintf(format, a...)
	t.mu.Lock()
	t.info.Log = append(t.info.Log, line)
	if len(t.info.Log) > maxLogLines {
		t.info.Log = t.info.Log[len(t.info.Log)-maxLogLines:]
	}
	t.mu.Unlock()
	t.emit("log", line)
}

type taskMgr struct {
	mu    sync.Mutex
	seq   int
	tasks map[string]*task
	wg    sync.WaitGroup
	ctx   context.Context
	stop  context.CancelFunc
}

func newTaskMgr() *taskMgr {
	ctx, stop := context.WithCancel(context.Background())
	return &taskMgr{tasks: map[string]*task{}, ctx: ctx, stop: stop}
}

func (m *taskMgr) conflicting(r TaskReq) *task {
	for _, t := range m.tasks {
		t.mu.Lock()
		running := t.info.Status == TaskRunning
		kind, job := t.info.Kind, t.info.JobID
		t.mu.Unlock()
		if !running || kind != r.Kind {
			continue
		}
		// un solo job_run per job; un solo enrich e un solo fetch alla volta
		if r.Kind == TaskJobRun && job != r.JobID {
			continue
		}
		return t
	}
	return nil
}

// runningJob restituisce il task job_run in corso per jobID, se c'è.
func (m *taskMgr) runningJob(jobID int64) *task {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.conflicting(TaskReq{Kind: TaskJobRun, JobID: jobID})
}

// StartTask avvia in background un'operazione lunga.
func (s *Service) StartTask(_ context.Context, r TaskReq) (*TaskInfo, error) {
	if err := s.validateTask(&r); err != nil {
		return nil, err
	}
	m := s.tasks
	m.mu.Lock()
	if c := m.conflicting(r); c != nil {
		m.mu.Unlock()
		return nil, fmt.Errorf("%w: task %s (%s) già in esecuzione", ErrConflict, c.info.ID, c.info.Kind)
	}
	m.seq++
	id := fmt.Sprintf("t%d", m.seq)
	ctx, cancel := context.WithCancel(m.ctx)
	t := &task{cancel: cancel, subs: map[chan Event]struct{}{},
		info: TaskInfo{ID: id, Kind: r.Kind, JobID: r.JobID, Status: TaskRunning, Started: time.Now()}}
	m.tasks[id] = t
	m.prune()
	m.wg.Add(1)
	m.mu.Unlock()

	go func() {
		defer m.wg.Done()
		defer cancel()
		summary, err := s.safeRun(ctx, t, r)
		// esportazioni automatiche: a lavoro concluso o sospeso per quota
		var pausedQ *engine.ErrPaused
		if err == nil || errors.As(err, &pausedQ) {
			s.AutoExport(context.WithoutCancel(ctx), r.JobID, t.logf)
		}
		t.mu.Lock()
		t.info.Ended = time.Now()
		t.info.Summary = summary
		var qe *scopus.QuotaError
		var paused *engine.ErrPaused
		switch {
		case err == nil:
			t.info.Status = TaskDone
		case errors.As(err, &paused) || errors.As(err, &qe):
			t.info.Status = TaskPausedQuota
			t.info.Error = err.Error()
		case errors.Is(err, context.Canceled):
			t.info.Status = TaskCanceled
		default:
			t.info.Status = TaskError
			t.info.Error = err.Error()
		}
		t.mu.Unlock()
		t.emit("status", "")
	}()
	snap := t.snapshot()
	return &snap, nil
}

func (m *taskMgr) prune() { // chiamato con m.mu preso
	if len(m.tasks) <= maxKeptTasks {
		return
	}
	var done []*task
	for _, t := range m.tasks {
		t.mu.Lock()
		if t.info.Status != TaskRunning {
			done = append(done, t)
		}
		t.mu.Unlock()
	}
	sort.Slice(done, func(i, j int) bool { return done[i].info.Started.Before(done[j].info.Started) })
	for len(m.tasks) > maxKeptTasks && len(done) > 0 {
		delete(m.tasks, done[0].info.ID)
		done = done[1:]
	}
}

func (s *Service) validateTask(r *TaskReq) error {
	switch r.Kind {
	case TaskJobRun:
		if r.JobID <= 0 {
			return invalid("job_id richiesto per %s", TaskJobRun)
		}
		j, err := s.Store.GetJob(r.JobID)
		if err != nil {
			return err
		}
		if j == nil {
			return fmt.Errorf("%w: job %d", ErrNotFound, r.JobID)
		}
		if j.Status == "running" && s.tasks.runningJob(r.JobID) == nil {
			return fmt.Errorf("%w: il job %d è in esecuzione in un altro processo", ErrConflict, r.JobID)
		}
	case TaskEnrich, TaskFetch:
		if r.JobID < 0 {
			return invalid("job_id non valido")
		}
		if r.JobID > 0 {
			if j, err := s.Store.GetJob(r.JobID); err != nil {
				return err
			} else if j == nil {
				return fmt.Errorf("%w: job %d", ErrNotFound, r.JobID)
			}
		}
	default:
		return invalid("kind %q non valido (%s|%s|%s)", r.Kind, TaskJobRun, TaskEnrich, TaskFetch)
	}
	// senza API key si possono solo consultare i dati locali; il download
	// del solo open access non usa le API Elsevier.
	cl, oac := s.clients()
	if cl == nil {
		oaOnly := r.Kind == TaskFetch && len(r.Sources) > 0
		for _, x := range r.Sources {
			oaOnly = oaOnly && x == "oa"
		}
		if !oaOnly {
			return ErrNoClient
		}
		if oac == nil {
			return invalid("la fonte open access richiede unpaywall_email nel profilo")
		}
	}
	if r.Limit < 0 || r.MinCited < 0 || r.YearFrom < 0 || r.YearTo < 0 || (r.YearTo > 0 && r.YearTo < r.YearFrom) {
		return invalid("parametri numerici non validi")
	}
	if r.Workers < 0 || r.Workers > 16 {
		return invalid("workers deve essere tra 0 e 16")
	}
	if r.Kind == TaskFetch {
		for _, f := range r.Formats {
			if f != "pdf" && f != "xml" {
				return invalid("formato %q non valido (pdf|xml)", f)
			}
		}
		for _, f := range r.Sources {
			if f != "elsevier" && f != "oa" {
				return invalid("fonte %q non valida (elsevier|oa)", f)
			}
		}
		for _, f := range r.Retry {
			switch f {
			case "error", "no_entitlement", "not_oa", "not_available", "all":
			default:
				return invalid("stato retry %q non valido", f)
			}
		}
	}
	return nil
}

// safeRun esegue il task trasformando un eventuale panic in errore: un
// difetto in un task non deve far cadere server, GUI o TUI.
func (s *Service) safeRun(ctx context.Context, t *task, r TaskReq) (summary string, err error) {
	defer func() {
		if rec := recover(); rec != nil {
			err = fmt.Errorf("errore interno nel task: %v", rec)
		}
	}()
	return s.runTask(ctx, t, r)
}

func (s *Service) engineFor(t *task, wait bool) *engine.Engine {
	cl, oac := s.clients()
	return &engine.Engine{Client: cl, Store: s.Store, Log: t.logf, Wait: wait, OA: oac, FilesDir: s.FilesDir}
}

func (s *Service) runTask(ctx context.Context, t *task, r TaskReq) (string, error) {
	e := s.engineFor(t, r.Wait)
	switch r.Kind {
	case TaskJobRun:
		err := e.RunJob(ctx, r.JobID)
		if err != nil {
			return "", err
		}
		j, _ := s.Store.GetJob(r.JobID)
		if j != nil {
			return fmt.Sprintf("%d documenti scaricati", j.Fetched), nil
		}
		return "completato", nil
	case TaskEnrich:
		res, err := e.Enrich(ctx, engine.EnrichOpts{JobID: r.JobID, MinCited: r.MinCited, YearFrom: r.YearFrom,
			YearTo: r.YearTo, Limit: r.Limit, Workers: r.Workers})
		return fmt.Sprintf("arricchiti %d, non disponibili %d, errori %d, rimasti %d", res.OK, res.Unavailable, res.Failed, res.Remaining), err
	default:
		o := engine.FetchOpts{JobID: r.JobID, MinCited: r.MinCited, YearFrom: r.YearFrom, YearTo: r.YearTo,
			Limit: r.Limit, Workers: r.Workers, Formats: r.Formats, Retry: r.Retry}
		if len(o.Formats) == 0 {
			o.Formats = []string{"pdf"}
		}
		srcs := r.Sources
		if len(srcs) == 0 {
			srcs = []string{"elsevier", "oa"}
		}
		for _, x := range srcs {
			o.Elsevier = o.Elsevier || x == "elsevier"
			o.OA = o.OA || x == "oa"
		}
		res, err := e.Fetch(ctx, o)
		return fmt.Sprintf("ok %d, non autorizzati %d, non OA %d, non disponibili %d, errori %d, rimasti %d",
			res.OK, res.NoEntitlement, res.NotOA, res.NotAvailable, res.Errors, res.Remaining), err
	}
}

func (s *Service) Tasks(context.Context) ([]TaskInfo, error) {
	s.tasks.mu.Lock()
	ts := make([]*task, 0, len(s.tasks.tasks))
	for _, t := range s.tasks.tasks {
		ts = append(ts, t)
	}
	s.tasks.mu.Unlock()
	out := make([]TaskInfo, 0, len(ts))
	for _, t := range ts {
		si := t.snapshot()
		si.Log = nil // la lista è leggera: il log si legge con Task(id)
		out = append(out, si)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Started.After(out[j].Started) })
	return out, nil
}

func (s *Service) find(id string) *task {
	s.tasks.mu.Lock()
	defer s.tasks.mu.Unlock()
	return s.tasks.tasks[id]
}

func (s *Service) Task(_ context.Context, id string) (*TaskInfo, error) {
	t := s.find(id)
	if t == nil {
		return nil, fmt.Errorf("%w: task %s", ErrNotFound, id)
	}
	si := t.snapshot()
	return &si, nil
}

func (s *Service) CancelTask(_ context.Context, id string) error {
	t := s.find(id)
	if t == nil {
		return fmt.Errorf("%w: task %s", ErrNotFound, id)
	}
	t.cancel()
	return nil
}

// Subscribe restituisce lo snapshot corrente e un canale di eventi; chiamare
// la funzione restituita per disiscriversi. Per un task già concluso il
// canale resta aperto ma non riceve eventi.
func (s *Service) Subscribe(id string) (TaskInfo, <-chan Event, func(), error) {
	t := s.find(id)
	if t == nil {
		return TaskInfo{}, nil, nil, fmt.Errorf("%w: task %s", ErrNotFound, id)
	}
	ch := make(chan Event, 64)
	t.mu.Lock()
	t.subs[ch] = struct{}{}
	t.mu.Unlock()
	snap := t.snapshot()
	return snap, ch, func() {
		t.mu.Lock()
		delete(t.subs, ch)
		t.mu.Unlock()
	}, nil
}

// Close annulla i task in corso e ne attende la chiusura (stato salvato).
func (s *Service) Close() {
	s.tasks.stop()
	s.tasks.wg.Wait()
}

var _ = strings.TrimSpace
