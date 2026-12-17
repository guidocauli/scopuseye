// Package engine orchestra job di estrazione massiva riprendibili e
// l'arricchimento (abstract + riferimenti) rispettando le quote.
package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/guidocauli/scopuseye/internal/oa"
	"github.com/guidocauli/scopuseye/internal/scopus"
	"github.com/guidocauli/scopuseye/internal/store"
)

type Engine struct {
	Client *scopus.Client
	Store  *store.Store
	// OA e FilesDir servono al download del full text (Fetch).
	OA       *oa.Client
	FilesDir string
	// Log riceve messaggi di avanzamento (può essere nil).
	Log func(format string, args ...any)
	// Wait: a quota esaurita attende il reset invece di sospendere il job.
	Wait bool
	// ResetMargin: attesa aggiuntiva dopo il reset (default 5s).
	ResetMargin time.Duration
}

func (e *Engine) logf(f string, a ...any) {
	if e.Log != nil {
		e.Log(f, a...)
	}
}

// ErrPaused: lavoro sospeso (quota esaurita); il job è riprendibile.
type ErrPaused struct{ QuotaErr *scopus.QuotaError }

func (p *ErrPaused) Error() string {
	return "sospeso: " + p.QuotaErr.Error() + " — lo stato è salvato: rilancia lo stesso comando dopo il reset"
}

// InvalidJobError: parametri del job non validi.
type InvalidJobError struct{ Msg string }

func (e *InvalidJobError) Error() string { return e.Msg }

func badJob(format string, a ...any) error { return &InvalidJobError{Msg: fmt.Sprintf(format, a...)} }

// NewJob crea un job; con split "year" crea una partizione per anno.
func NewJob(st *store.Store, name, query, view, split string, yearFrom, yearTo int) (int64, error) {
	def, err := PlanJob(query, view, split, yearFrom, yearTo)
	if err != nil {
		return 0, err
	}
	return st.CreateJob(name, def.Query, def.View, def.Split, def.Parts)
}

// PlanJob valida e normalizza la definizione di un job e ne calcola le parti.
func PlanJob(query, view, split string, yearFrom, yearTo int) (*store.JobDef, error) {
	view = strings.ToUpper(strings.TrimSpace(view))
	if view == "" {
		view = "STANDARD"
	}
	if view != "STANDARD" && view != "COMPLETE" {
		return nil, badJob("vista non valida %q (STANDARD|COMPLETE)", view)
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, badJob("query vuota")
	}
	var parts []store.PartSpec
	switch split {
	case "", "none":
		split = "none"
		parts = []store.PartSpec{{Label: "tutto", Query: query}}
	case "year":
		if yearFrom <= 0 || yearTo < yearFrom {
			return nil, badJob("la divisione per anno richiede un intervallo di anni valido (DA-A)")
		}
		if yearTo-yearFrom >= 300 {
			return nil, badJob("intervallo di anni troppo ampio (al massimo 300 anni)")
		}
		for y := yearFrom; y <= yearTo; y++ {
			parts = append(parts, store.PartSpec{
				Label: fmt.Sprint(y),
				Query: fmt.Sprintf("(%s) AND PUBYEAR IS %d", query, y),
			})
		}
	default:
		return nil, badJob("divisione non supportata %q (none|year)", split)
	}
	return &store.JobDef{Query: query, View: view, Split: split, Parts: parts}, nil
}

// RunJob esegue (o riprende) un job fino al termine, alla sospensione per
// quota o all'annullamento del contesto.
// errNoClient: operazione Elsevier senza client configurato.
var errNoClient = errors.New("client Elsevier non configurato (API key mancante)")

func (e *Engine) RunJob(ctx context.Context, jobID int64) error {
	if e.Client == nil {
		return errNoClient
	}
	job, err := e.Store.GetJob(jobID)
	if err != nil {
		return err
	}
	if job == nil {
		return fmt.Errorf("job %d inesistente", jobID)
	}
	// lease: un solo esecutore per job, anche tra processi diversi
	owner := newOwner()
	ttl := leaseTTL
	if err := e.Store.AcquireJob(jobID, owner, ttl); err != nil {
		if errors.Is(err, store.ErrJobBusy) {
			return fmt.Errorf("job %d: %w (in questo o in un altro processo)", jobID, err)
		}
		return err
	}
	defer e.Store.ReleaseJob(jobID, owner)
	ctx, cancel := context.WithCancelCause(ctx)
	renewed := make(chan struct{})
	defer func() { cancel(nil); <-renewed }() // il rinnovo termina prima del rilascio
	go func() {
		defer close(renewed)
		t := time.NewTicker(ttl / 4)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if err := e.Store.RenewJob(jobID, owner, ttl); errors.Is(err, store.ErrJobBusy) {
					cancel(errLeaseLost)
					return
				}
			}
		}
	}()
	if err := e.Store.SetJobStatus(jobID, "running", "", time.Time{}); err != nil {
		return err
	}
	runErr := e.runParts(ctx, job)
	if errors.Is(context.Cause(ctx), errLeaseLost) {
		runErr = errLeaseLost
	}
	switch {
	case runErr == nil:
		_ = e.Store.SetJobStatus(jobID, "done", "", time.Time{})
	case errors.Is(runErr, context.Canceled) || errors.Is(runErr, context.DeadlineExceeded):
		_ = e.Store.SetJobStatus(jobID, "paused", "interrotto", time.Time{})
	default:
		var qe *scopus.QuotaError
		if errors.As(runErr, &qe) {
			_ = e.Store.SetJobStatus(jobID, "paused_quota", qe.Error(), qe.Reset)
			return &ErrPaused{QuotaErr: qe}
		}
		_ = e.Store.SetJobStatus(jobID, "error", runErr.Error(), time.Time{})
	}
	return runErr
}

// leaseTTL: durata del lease di un job; viene rinnovato ogni leaseTTL/4.
var leaseTTL = 2 * time.Minute

var errLeaseLost = errors.New("esecuzione del job presa da un altro processo: interrotta")

func newOwner() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (e *Engine) runParts(ctx context.Context, job *store.Job) error {
	parts, err := e.Store.Parts(job.ID)
	if err != nil {
		return err
	}
	for _, p := range parts {
		if p.Done {
			continue
		}
		if err := e.runPart(ctx, job, p); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) runPart(ctx context.Context, job *store.Job, p store.Part) error {
	staleRetried := false
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		cursor := p.Cursor
		if cursor == "" {
			cursor = "*"
		}
		page, raw, err := e.Client.Search(ctx, scopus.SearchParams{Query: p.Query, View: job.View, Cursor: cursor})
		if err != nil {
			var qe *scopus.QuotaError
			if errors.As(err, &qe) && e.Wait {
				if werr := e.waitUntil(ctx, qe); werr != nil {
					return werr
				}
				continue
			}
			// cursore scaduto/non valido: si riparte dall'inizio della partizione
			var he *scopus.HTTPError
			if errors.As(err, &he) && he.Status == 400 && cursor != "*" && !staleRetried {
				e.logf("[%s] cursore non più valido, riparto dalla prima pagina", p.Label)
				staleRetried = true
				if rerr := e.Store.ResetPartCursor(p.ID); rerr != nil {
					return rerr
				}
				p.Cursor, p.Fetched = "", 0
				continue
			}
			return err
		}
		_ = raw // il corpo grezzo delle ricerche non viene conservato: occuperebbe molto spazio
		done := len(page.Docs) == 0 || page.NextCursor == "" || page.NextCursor == cursor ||
			(page.Total > 0 && p.Fetched+len(page.Docs) >= page.Total)
		np, err := e.Store.SavePage(p, page.Docs, page.NextCursor, page.Total, done)
		if err != nil {
			return err
		}
		p = np
		e.logf("[%s] %d/%d", p.Label, p.Fetched, max(p.Total, p.Fetched))
		if done {
			return nil
		}
	}
}

func (e *Engine) waitUntil(ctx context.Context, qe *scopus.QuotaError) error {
	margin := e.ResetMargin
	if margin <= 0 {
		margin = 5 * time.Second
	}
	d := time.Until(qe.Reset) + margin
	if d < time.Second {
		d = time.Second
	}
	e.logf("quota %s esaurita: attendo fino a %s", qe.API, qe.Reset.Local().Format("Mon 02 Jan 15:04"))
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// EnrichOpts seleziona e limita l'arricchimento.
type EnrichOpts struct {
	JobID    int64 // 0 = tutti i documenti
	MinCited int
	YearFrom int
	YearTo   int
	Limit    int // massimo di chiamate in questa esecuzione (0 = tutte)
	Workers  int
}

type EnrichResult struct{ OK, Unavailable, Failed, Remaining int }

// Enrich recupera abstract e riferimenti, in ordine di priorità (più citati
// per primi). Si ferma, senza errori fatali, a quota esaurita.
func (e *Engine) Enrich(ctx context.Context, o EnrichOpts) (EnrichResult, error) {
	var res EnrichResult
	if e.Client == nil {
		return res, errNoClient
	}
	if o.Workers <= 0 {
		o.Workers = 4
	}
	targets, err := e.Store.PendingEnrich(o.JobID, o.MinCited, o.YearFrom, o.YearTo, o.Limit)
	if err != nil {
		return res, err
	}
	e.logf("da arricchire: %d documenti", len(targets))
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	ch := make(chan store.PendingTarget)
	var mu sync.Mutex
	var firstErr error
	var wg sync.WaitGroup
	consecutive := 0
	fail := func(err error) {
		mu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		mu.Unlock()
		cancel()
	}
	for i := 0; i < o.Workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for t := range ch {
				for ctx.Err() == nil {
					state, err := e.enrichOne(ctx, t)
					if err == nil {
						mu.Lock()
						consecutive = 0
						if state == 1 {
							res.OK++
						} else {
							res.Unavailable++
						}
						n := res.OK + res.Unavailable
						mu.Unlock()
						if n%100 == 0 {
							e.logf("arricchiti %d", n)
						}
						break
					}
					var qe *scopus.QuotaError
					if errors.As(err, &qe) {
						if e.Wait {
							if werr := e.waitUntil(ctx, qe); werr != nil {
								fail(werr)
								break
							}
							continue // stesso documento dopo il reset
						}
						fail(err) // la quota esaurita è una pausa, non un errore
						break
					}
					if ctx.Err() != nil {
						break
					}
					if fatalForRun(err) {
						fail(err)
						break
					}
					// errore di un solo documento: si registra e si prosegue; il
					// documento resta da arricchire e sarà ritentato al prossimo giro
					mu.Lock()
					res.Failed++
					consecutive++
					nfail, ncons := res.Failed, consecutive
					mu.Unlock()
					if nfail <= 20 {
						e.logf("%s: %v", t.EID, err)
					} else if nfail == 21 {
						e.logf("altri errori non mostrati")
					}
					if ncons >= maxConsecutiveFailures {
						fail(fmt.Errorf("%d errori consecutivi, arricchimento interrotto (ultimo: %w)", ncons, err))
					}
					break
				}
			}
		}()
	}
feed:
	for _, t := range targets {
		select {
		case ch <- t:
		case <-ctx.Done():
			break feed
		}
	}
	close(ch)
	wg.Wait()
	res.Remaining = len(targets) - res.OK - res.Unavailable - res.Failed
	if firstErr != nil {
		var qe *scopus.QuotaError
		if errors.As(firstErr, &qe) {
			return res, &ErrPaused{QuotaErr: qe}
		}
		return res, firstErr
	}
	return res, ctx.Err()
}

// storeError: errore del database locale (disco pieno, ecc.): ferma tutto.
type storeError struct{ err error }

func (s *storeError) Error() string { return "database: " + s.err.Error() }
func (s *storeError) Unwrap() error { return s.err }

// maxConsecutiveFailures: oltre questo numero di errori di fila il problema
// non è dei singoli documenti (rete, servizio) e l'arricchimento si ferma.
const maxConsecutiveFailures = 10

// fatalForRun: errori che riguardano tutta l'esecuzione, non un documento.
func fatalForRun(err error) bool {
	var he *scopus.HTTPError
	var se *storeError
	return errors.Is(err, errNoClient) || errors.As(err, &se) || (errors.As(err, &he) && (he.Status == 401 || he.Status == 403))
}

// enrichOne arricchisce un documento. Restituisce lo stato salvato (1 ok,
// 2 non disponibile). Un NotFound non è un errore: si registra e si prosegue.
func (e *Engine) enrichOne(ctx context.Context, t store.PendingTarget) (int, error) {
	d, raw, err := e.Client.Abstract(ctx, t.EID, false)
	if errors.Is(err, scopus.ErrNotFound) && t.DOI != "" {
		d, raw, err = e.Client.Abstract(ctx, t.DOI, true)
	}
	if errors.Is(err, scopus.ErrNotFound) {
		if serr := e.Store.SaveEnrichment(t.EID, nil, 2); serr != nil {
			return 0, &storeError{serr}
		}
		return 2, nil
	}
	if err != nil {
		return 0, err
	}
	if raw != nil {
		if perr := e.Store.PutRaw("abstract:"+t.EID, raw); perr != nil {
			return 0, &storeError{perr}
		}
	}
	if serr := e.Store.SaveEnrichment(t.EID, d, 1); serr != nil {
		return 0, &storeError{serr}
	}
	return 1, nil
}

// Estimate stima le chiamate e le settimane di quota per un'estrazione.
type Estimate struct {
	Total           int     `json:"total"`
	SearchCalls     int     `json:"search_calls"`
	EnrichCalls     int     `json:"enrich_calls"`
	SearchWeeks     float64 `json:"search_weeks"`
	EnrichWeeks     float64 `json:"enrich_weeks"`
	SearchQuotaWeek int     `json:"search_quota_week"`
	EnrichQuotaWeek int     `json:"enrich_quota_week"`
	// ...Known: la quota viene dagli header reali di Elsevier (altrimenti è
	// il valore tipico delle API key di default).
	SearchQuotaKnown bool `json:"search_quota_known"`
	EnrichQuotaKnown bool `json:"enrich_quota_known"`
}

// QuotaNote spiega, se serve, che le quote sono valori tipici.
func (e Estimate) QuotaNote() string {
	switch {
	case e.SearchQuotaKnown && e.EnrichQuotaKnown:
		return ""
	case e.SearchQuotaKnown:
		return "quota Abstract: valore tipico, letto da Elsevier solo dopo il primo arricchimento"
	case e.EnrichQuotaKnown:
		return "quota Search: valore tipico"
	}
	return "quote: valori tipici delle API key di default, non ancora lette da Elsevier"
}

// DefaultSearchQuota e DefaultEnrichQuota sono i valori tipici delle API key
// di default; i valori reali si leggono dagli header X-RateLimit-*.
const (
	DefaultSearchQuota = 20000
	DefaultEnrichQuota = 10000 // Abstract Retrieval: 10.000 richieste a settimana (impostazioni predefinite Elsevier)
)

func MakeEstimate(total int, view string, searchQuota, enrichQuota int) Estimate {
	known := [2]bool{searchQuota > 0, enrichQuota > 0}
	if searchQuota <= 0 {
		searchQuota = DefaultSearchQuota
	}
	if enrichQuota <= 0 {
		enrichQuota = DefaultEnrichQuota
	}
	ps := scopus.PageSize(view, 0)
	e := Estimate{Total: total, SearchQuotaWeek: searchQuota, EnrichQuotaWeek: enrichQuota,
		SearchQuotaKnown: known[0], EnrichQuotaKnown: known[1]}
	e.SearchCalls = (total + ps - 1) / ps
	e.EnrichCalls = total
	e.SearchWeeks = float64(e.SearchCalls) / float64(searchQuota)
	e.EnrichWeeks = float64(e.EnrichCalls) / float64(enrichQuota)
	return e
}
