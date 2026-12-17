// Package service è il livello applicativo condiviso da CLI, server API,
// TUI e GUI: la stessa interfaccia Backend è implementata in locale
// (Service) e da remoto (internal/remote).
package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/guidocauli/scopuseye/internal/engine"
	"github.com/guidocauli/scopuseye/internal/model"
	"github.com/guidocauli/scopuseye/internal/store"
)

// Errori applicativi, mappati su codici HTTP dal server.
var (
	ErrNotFound = errors.New("non trovato")
	ErrConflict = errors.New("conflitto")
)

// InvalidError: richiesta non valida (400).
type InvalidError struct{ Msg string }

func (e *InvalidError) Error() string { return e.Msg }

func invalid(format string, a ...any) error { return &InvalidError{Msg: fmt.Sprintf(format, a...)} }

type VersionInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Credits string `json:"credits"`
}

type QuotaInfo struct {
	API       string    `json:"api"`
	Limit     int       `json:"limit"`
	Remaining int       `json:"remaining"`
	Reset     time.Time `json:"reset,omitempty"`
	Updated   time.Time `json:"updated"`
}

type SearchReq struct {
	Query     string `json:"query"`
	View      string `json:"view,omitempty"`  // STANDARD (default) | COMPLETE
	Limit     int    `json:"limit,omitempty"` // default 25, massimo 2000
	Sort      string `json:"sort,omitempty"`
	CountOnly bool   `json:"count_only,omitempty"`
}

type SearchResult struct {
	Total int              `json:"total"`
	Docs  []model.Document `json:"docs"`
}

type EstimateReq struct {
	Query string `json:"query"`
	View  string `json:"view,omitempty"`
}

type NewJobReq struct {
	Name     string `json:"name,omitempty"`
	Query    string `json:"query"`
	View     string `json:"view,omitempty"`
	Split    string `json:"split,omitempty"` // none | year
	YearFrom int    `json:"year_from,omitempty"`
	YearTo   int    `json:"year_to,omitempty"`
	// OutputDir: cartella di output del job (full text ed export); vuota = predefinita.
	OutputDir string `json:"output_dir,omitempty"`
	// ExportFormats: formati scritti nella cartella del job a ogni aggiornamento.
	ExportFormats []string `json:"export_formats,omitempty"`
}

type JobDetail struct {
	Job   store.Job    `json:"job"`
	Parts []store.Part `json:"parts"`
	Stats store.Stats  `json:"stats"`
}

// Task kinds.
const (
	TaskJobRun = "job_run"
	TaskEnrich = "enrich"
	TaskFetch  = "fetch"
)

type TaskReq struct {
	Kind     string   `json:"kind"`
	JobID    int64    `json:"job_id,omitempty"`
	Wait     bool     `json:"wait,omitempty"`
	MinCited int      `json:"min_cited,omitempty"`
	YearFrom int      `json:"year_from,omitempty"`
	YearTo   int      `json:"year_to,omitempty"`
	Limit    int      `json:"limit,omitempty"`
	Workers  int      `json:"workers,omitempty"`
	Formats  []string `json:"formats,omitempty"` // fetch: pdf, xml
	Sources  []string `json:"sources,omitempty"` // fetch: elsevier, oa
	Retry    []string `json:"retry,omitempty"`   // fetch
}

// Stati di un task.
const (
	TaskRunning     = "running"
	TaskDone        = "done"
	TaskPausedQuota = "paused_quota"
	TaskCanceled    = "canceled"
	TaskError       = "error"
)

type TaskInfo struct {
	ID      string    `json:"id"`
	Kind    string    `json:"kind"`
	JobID   int64     `json:"job_id,omitempty"`
	Status  string    `json:"status"`
	Started time.Time `json:"started"`
	Ended   time.Time `json:"ended,omitempty"`
	Error   string    `json:"error,omitempty"`
	Summary string    `json:"summary,omitempty"`
	Log     []string  `json:"log,omitempty"`
}

// DocDetail: documento con riferimenti e file full text.
type DocDetail struct {
	Doc   model.Document  `json:"doc"`
	Files []store.FileRec `json:"files,omitempty"`
}

type DocPage struct {
	Total int              `json:"total"`
	Docs  []model.Document `json:"docs"`
}

type StatsInfo struct {
	Docs  store.Stats               `json:"docs"`
	Files map[string]map[string]int `json:"files"`
}

// Backend è l'insieme di operazioni usato da tutte le interfacce.
type Backend interface {
	Version(ctx context.Context) (VersionInfo, error)
	Quota(ctx context.Context) ([]QuotaInfo, error)
	ForgetQuota(ctx context.Context) error

	Search(ctx context.Context, r SearchReq) (*SearchResult, error)
	Estimate(ctx context.Context, r EstimateReq) (*engine.Estimate, error)

	Jobs(ctx context.Context) ([]store.Job, error)
	Job(ctx context.Context, id int64) (*JobDetail, error)
	NewJob(ctx context.Context, r NewJobReq) (int64, error)
	DeleteJob(ctx context.Context, id int64) error
	// SetJobOutputDir cambia la cartella di output ("" = predefinita); i file
	// già scaricati restano dove sono.
	SetJobOutputDir(ctx context.Context, id int64, dir string) (string, error)
	// SetJobExportFormats imposta i formati di esportazione automatica (vuoto = nessuna).
	SetJobExportFormats(ctx context.Context, id int64, formats []string) ([]string, error)
	// ExportJob scrive i risultati del job nella sua cartella, nei formati
	// indicati (nil = quelli del job); restituisce i file scritti.
	ExportJob(ctx context.Context, id int64, formats []string) ([]string, error)
	// EditJob modifica nome, definizione, cartella o formati di un job.
	EditJob(ctx context.Context, id int64, r EditJobReq) (*EditJobResult, error)
	// DuplicateJob copia un job (definizione, cartella, formati) in uno nuovo.
	DuplicateJob(ctx context.Context, id int64, r DuplicateJobReq) (int64, error)
	// ResetJob riporta un job all'inizio per eseguirlo di nuovo.
	ResetJob(ctx context.Context, id int64) error
	// ListDirs elenca le sottocartelle per scegliere una cartella di output.
	ListDirs(ctx context.Context, path string) (*DirList, error)

	StartTask(ctx context.Context, r TaskReq) (*TaskInfo, error)
	Tasks(ctx context.Context) ([]TaskInfo, error)
	Task(ctx context.Context, id string) (*TaskInfo, error)
	CancelTask(ctx context.Context, id string) error

	Docs(ctx context.Context, q store.DocQuery) (*DocPage, error)
	Doc(ctx context.Context, id string) (*DocDetail, error)
	Stats(ctx context.Context, jobID int64) (*StatsInfo, error)

	// Export scrive i documenti nel formato scelto (jsonl|csv|bibtex|ris).
	Export(ctx context.Context, w io.Writer, format string, jobID int64, refs bool) error
	// File apre un full text salvato; il chiamante chiude il reader.
	File(ctx context.Context, eid, format string) (io.ReadCloser, string, error)
}
