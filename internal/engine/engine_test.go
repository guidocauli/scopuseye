package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/guidocauli/scopuseye/internal/mockscopus"
	"github.com/guidocauli/scopuseye/internal/oa"
	"github.com/guidocauli/scopuseye/internal/scopus"
	"github.com/guidocauli/scopuseye/internal/store"
)

func newMock(t *testing.T, n int) *mockscopus.Mock {
	m := mockscopus.New(n)
	m.Errorf = t.Errorf
	t.Cleanup(m.Close)
	return m
}

func setup(t *testing.T, m *mockscopus.Mock) (*Engine, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	c := scopus.New(m.URL, "KEY", "", 1000)
	c.Quotas = st
	c.BackoffBase = time.Millisecond
	return &Engine{Client: c, Store: st, ResetMargin: 50 * time.Millisecond}, st
}

func docCount(t *testing.T, st *store.Store, job int64) int {
	t.Helper()
	s, err := st.Stats(job)
	if err != nil {
		t.Fatal(err)
	}
	return s.Docs
}

func TestJobSplitYearMultiPage(t *testing.T) {
	m := newMock(t, 120) // 30 per anno, vista COMPLETE = 2 pagine per anno
	e, st := setup(t, m)
	id, err := NewJob(st, "t", "TITLE(x)", "complete", "year", 2020, 2023)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.RunJob(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if n := docCount(t, st, id); n != 120 {
		t.Fatalf("documenti = %d, attesi 120", n)
	}
	j, _ := st.GetJob(id)
	if j.Status != "done" || j.PartsDone != 4 || j.Fetched != 120 || j.Total != 120 {
		t.Fatalf("job inatteso: %+v", j)
	}
	// 4 anni x 2 pagine; nessuna pagina "vuota" finale superflua
	if m.SearchCalls != 8 {
		t.Fatalf("chiamate search = %d, attese 8", m.SearchCalls)
	}
}

func TestResumeAfterInterrupt(t *testing.T) {
	m := newMock(t, 120)
	e, st := setup(t, m)
	id, _ := NewJob(st, "t", "TITLE(x)", "complete", "year", 2020, 2023)
	ctx, cancel := context.WithCancel(context.Background())
	m.OnSearch = func(n int) {
		if n == 3 {
			cancel() // interruzione a metà
		}
	}
	err := e.RunJob(ctx, id)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("atteso context.Canceled, ottenuto %v", err)
	}
	j, _ := st.GetJob(id)
	if j.Status != "paused" {
		t.Fatalf("stato %q, atteso paused", j.Status)
	}
	before := m.SearchCalls
	m.OnSearch = nil
	if err := e.RunJob(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if n := docCount(t, st, id); n != 120 {
		t.Fatalf("documenti = %d, attesi 120 (nessun buco, nessun duplicato)", n)
	}
	// il resume non deve rifare le pagine già salvate
	if extra := m.SearchCalls - before; extra > 6 {
		t.Fatalf("resume ha fatto %d chiamate, il cursore non è stato riusato", extra)
	}
}

func TestQuotaPauseAndResume(t *testing.T) {
	m := newMock(t, 120)
	m.SearchLimit = 3
	m.ResetIn = 1 * time.Second
	e, st := setup(t, m)
	id, _ := NewJob(st, "t", "TITLE(x)", "complete", "year", 2020, 2023)
	err := e.RunJob(context.Background(), id)
	var p *ErrPaused
	if !errors.As(err, &p) {
		t.Fatalf("atteso ErrPaused, ottenuto %v", err)
	}
	j, _ := st.GetJob(id)
	if j.Status != "paused_quota" || j.ResumeAt.IsZero() {
		t.Fatalf("stato job: %+v", j)
	}
	if m.SearchCalls > 4 { // 3 buone + al più 1 che scopre il 429
		t.Fatalf("chiamate dopo quota esaurita: %d", m.SearchCalls)
	}
	saved, ok := st.LoadQuota(scopus.APISearch)
	if !ok || saved.Remaining != 0 || saved.Limit != 3 {
		t.Fatalf("quota non persistita: %+v ok=%v", saved, ok)
	}
	// nuova esecuzione, nuova quota e client "freddo": riparte dallo stato salvato
	m.Mu.Lock()
	m.SearchLimit, m.SearchCalls = 0, 0
	m.Mu.Unlock()
	time.Sleep(1100 * time.Millisecond)
	e2, _ := setup(t, m)
	e2.Store.Close()
	e2.Store = st
	e2.Client.Quotas = st
	if err := e2.RunJob(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if n := docCount(t, st, id); n != 120 {
		t.Fatalf("documenti = %d, attesi 120", n)
	}
}

func TestQuotaNoCallsWhileExhausted(t *testing.T) {
	m := newMock(t, 120)
	m.SearchLimit = 1
	e, st := setup(t, m)
	id, _ := NewJob(st, "t", "TITLE(x)", "complete", "none", 0, 0)
	_ = e.RunJob(context.Background(), id)
	calls := m.SearchCalls
	// seconda esecuzione immediata: il reset è tra un'ora, nessuna chiamata inutile
	err := e.RunJob(context.Background(), id)
	var p *ErrPaused
	if !errors.As(err, &p) {
		t.Fatalf("atteso ErrPaused, ottenuto %v", err)
	}
	if m.SearchCalls != calls {
		t.Fatalf("chiamate sprecate a quota esaurita: %d -> %d", calls, m.SearchCalls)
	}
}

func TestWaitModeCompletes(t *testing.T) {
	m := newMock(t, 60)
	m.SearchLimit = 2
	m.ResetIn = 1 * time.Second
	e, st := setup(t, m)
	e.Wait = true
	id, _ := NewJob(st, "t", "TITLE(x)", "complete", "none", 0, 0)
	// dopo il primo 429 il mock "rinnova" la quota
	go func() {
		time.Sleep(300 * time.Millisecond)
		m.Mu.Lock()
		m.SearchLimit = 0
		m.Mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := e.RunJob(ctx, id); err != nil {
		t.Fatal(err)
	}
	if n := docCount(t, st, id); n != 60 {
		t.Fatalf("documenti = %d, attesi 60", n)
	}
}

func TestTransientThrottlingRetried(t *testing.T) {
	m := newMock(t, 10)
	m.Transient = 2
	e, st := setup(t, m)
	id, _ := NewJob(st, "t", "TITLE(x)", "standard", "none", 0, 0)
	if err := e.RunJob(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if n := docCount(t, st, id); n != 10 {
		t.Fatalf("documenti = %d", n)
	}
}

func TestAuthHeadersAndForbidden(t *testing.T) {
	m := newMock(t, 5)
	e, st := setup(t, m)
	e.Client.InstToken = "TOK"
	id, _ := NewJob(st, "t", "TITLE(x)", "standard", "none", 0, 0)
	if err := e.RunJob(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if m.LastHeaders.Get("X-ELS-APIKey") != "KEY" || m.LastHeaders.Get("X-ELS-Insttoken") != "TOK" {
		t.Fatalf("header di autenticazione errati: %v", m.LastHeaders)
	}
	m.Forbidden = true
	id2, _ := NewJob(st, "t2", "TITLE(y)", "standard", "none", 0, 0)
	err := e.RunJob(context.Background(), id2)
	var he *scopus.HTTPError
	if !errors.As(err, &he) || he.Status != 403 || he.Hint == "" {
		t.Fatalf("atteso HTTPError 403 con suggerimento, ottenuto %v", err)
	}
	if j, _ := st.GetJob(id2); j.Status != "error" {
		t.Fatalf("stato %q, atteso error", j.Status)
	}
}

func TestEnrichPriorityRefsAndNotFound(t *testing.T) {
	m := newMock(t, 8)
	e, st := setup(t, m)
	id, _ := NewJob(st, "t", "TITLE(x)", "standard", "none", 0, 0)
	if err := e.RunJob(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	// i più citati per primi: cited_by = indice 0..7, limite 3 -> 7,6,5
	res, err := e.Enrich(context.Background(), EnrichOpts{JobID: id, Limit: 3, Workers: 1})
	if err != nil || res.OK != 3 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	for _, i := range []string{"1007", "1006", "1005"} {
		d, _ := st.GetDoc("2-s2.0-"+i, true)
		if d == nil || d.Enriched != 1 {
			t.Fatalf("doc %s non arricchito", i)
		}
	}
	if d, _ := st.GetDoc("2-s2.0-1004", false); d.Enriched != 0 {
		t.Fatal("priorità non rispettata: 1004 non doveva essere arricchito")
	}
	d, _ := st.GetDoc("2-s2.0-1007", true)
	if len(d.Refs) != 2 || d.Refs[0].SGR != "111" || d.Refs[0].Authors != "Bianchi A.; Verdi B." || d.Refs[1].SGR != "222" {
		t.Fatalf("riferimenti: %+v", d.Refs)
	}
	if d.Abstract != "Abstract di 2-s2.0-1007" || len(d.Keywords) != 2 || len(d.Authors) != 1 || len(d.Affils) != 1 {
		t.Fatalf("arricchimento incompleto: %+v", d)
	}
	if _, ok := st.GetRaw("abstract:2-s2.0-1007"); !ok {
		t.Fatal("risposta grezza non in cache")
	}
	// il resto, incluso l'inesistente (404 -> stato 2, non errore)
	res, err = e.Enrich(context.Background(), EnrichOpts{JobID: id, Workers: 3})
	if err != nil {
		t.Fatal(err)
	}
	if res.OK != 4 || res.Unavailable != 1 {
		t.Fatalf("res=%+v", res)
	}
	if d, _ := st.GetDoc("2-s2.0-1003", false); d.Enriched != 2 {
		t.Fatalf("1003 dovrebbe essere 'non disponibile', è %d", d.Enriched)
	}
	// nessun lavoro residuo: seconda esecuzione a costo zero
	calls := m.AbsCalls
	if res, _ := e.Enrich(context.Background(), EnrichOpts{JobID: id}); res.OK != 0 || m.AbsCalls != calls {
		t.Fatal("la seconda esecuzione ha rifatto chiamate")
	}
}

func TestSearchRerunDoesNotDegradeEnriched(t *testing.T) {
	m := newMock(t, 4)
	e, st := setup(t, m)
	id, _ := NewJob(st, "t", "TITLE(x)", "standard", "none", 0, 0)
	_ = e.RunJob(context.Background(), id)
	_, _ = e.Enrich(context.Background(), EnrichOpts{JobID: id, Workers: 1})
	id2, _ := NewJob(st, "t2", "TITLE(x)", "standard", "none", 0, 0)
	if err := e.RunJob(context.Background(), id2); err != nil {
		t.Fatal(err)
	}
	d, _ := st.GetDoc("2-s2.0-1002", true)
	if d.Enriched != 1 || d.Abstract == "" || len(d.Refs) != 2 || len(d.Authors) != 1 {
		t.Fatalf("un nuovo job ha degradato un documento arricchito: %+v", d)
	}
	if docCount(t, st, 0) != 4 {
		t.Fatal("duplicati tra job diversi")
	}
}

func TestEnrichStopsOnQuota(t *testing.T) {
	m := newMock(t, 20)
	m.AbsLimit = 5
	e, st := setup(t, m)
	id, _ := NewJob(st, "t", "TITLE(x)", "standard", "none", 0, 0)
	_ = e.RunJob(context.Background(), id)
	res, err := e.Enrich(context.Background(), EnrichOpts{JobID: id, Workers: 1})
	var p *ErrPaused
	if !errors.As(err, &p) {
		t.Fatalf("atteso ErrPaused, ottenuto %v", err)
	}
	if res.OK != 5 {
		t.Fatalf("OK=%d, attesi 5", res.OK)
	}
	if m.AbsCalls > 6 {
		t.Fatalf("troppe chiamate dopo l'esaurimento: %d", m.AbsCalls)
	}
}

func TestNewJobValidation(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	defer st.Close()
	cases := []struct {
		q, view, split string
		a, b           int
	}{
		{"", "standard", "none", 0, 0},
		{"x", "boh", "none", 0, 0},
		{"x", "standard", "year", 0, 0},
		{"x", "standard", "year", 2024, 2020},
		{"x", "standard", "month", 0, 0},
	}
	for _, c := range cases {
		if _, err := NewJob(st, "", c.q, c.view, c.split, c.a, c.b); err == nil {
			t.Errorf("accettato input non valido: %+v", c)
		}
	}
}

func TestEstimate(t *testing.T) {
	e := MakeEstimate(1_000_000, "STANDARD", 0, 0)
	if e.SearchCalls != 5000 || e.EnrichCalls != 1_000_000 {
		t.Fatalf("%+v", e)
	}
	c := MakeEstimate(1_000_000, "COMPLETE", 0, 0)
	if c.SearchCalls != 40000 || c.SearchWeeks != 2 {
		t.Fatalf("%+v", c)
	}
}

func TestStaleCursorRestartsPart(t *testing.T) {
	m := newMock(t, 30)
	e, st := setup(t, m)
	id, _ := NewJob(st, "t", "TITLE(x)", "complete", "none", 0, 0)
	parts, _ := st.Parts(id)
	// simula un cursore salvato ma non più valido lato server (il mock risponde 400)
	if _, err := st.SavePage(parts[0], nil, "cSTALE", 30, false); err != nil {
		t.Fatal(err)
	}
	if err := e.RunJob(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if n := docCount(t, st, id); n != 30 {
		t.Fatalf("documenti = %d, attesi 30", n)
	}
	j, _ := st.GetJob(id)
	if j.Status != "done" || j.Fetched != 30 {
		t.Fatalf("job: %+v", j)
	}
}

func TestMultiJobSharedDocsAreNotDuplicated(t *testing.T) {
	m := newMock(t, 40)
	e, st := setup(t, m)
	a, _ := NewJob(st, "a", "TITLE(x)", "complete", "none", 0, 0)
	b, _ := NewJob(st, "b", "TITLE(x)", "complete", "none", 0, 0)
	if err := e.RunJob(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if err := e.RunJob(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	if docCount(t, st, 0) != 40 || docCount(t, st, a) != 40 || docCount(t, st, b) != 40 {
		t.Fatal("conteggi documenti incoerenti tra job")
	}
}

// ---- full text ----

func setupFetch(t *testing.T, m *mockscopus.Mock) (*Engine, *store.Store) {
	t.Helper()
	e, st := setup(t, m)
	e.OA = oa.New(m.URL+"/unpaywall/v2", "ricerca@example.org")
	e.OA.AllowPrivate = true
	e.OA.HostGap, e.OA.BackoffBase = time.Millisecond, time.Millisecond
	e.FilesDir = filepath.Join(t.TempDir(), "files")
	return e, st
}

func loadDocs(t *testing.T, e *Engine, st *store.Store) int64 {
	t.Helper()
	id, _ := NewJob(st, "t", "TITLE(x)", "standard", "none", 0, 0)
	if err := e.RunJob(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	return id
}

func status(t *testing.T, st *store.Store, i int, f string) store.FileRec {
	t.Helper()
	fl, err := st.FilesOf(fmt.Sprintf("2-s2.0-%d", 1000+i))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range fl {
		if r.Fmt == f {
			return r
		}
	}
	return store.FileRec{Status: "(nessuno)"}
}

func TestFetchPDFElsevierWithOAFallback(t *testing.T) {
	m := newMock(t, 12)
	e, st := setupFetch(t, m)
	id := loadDocs(t, e, st)
	res, err := e.Fetch(context.Background(), FetchOpts{JobID: id, Elsevier: true, OA: true, Workers: 3})
	if err != nil {
		t.Fatal(err)
	}
	// attesi (vedi mock): ok = 0,4,8 elsevier; 2,6 e 3,5,9,11 via OA; not_oa = 1,7; no_entitlement = 10
	want := map[int]string{0: "ok", 4: "ok", 8: "ok", 2: "ok", 6: "ok", 3: "ok", 5: "ok", 9: "ok", 11: "ok",
		1: "not_oa", 7: "not_oa", 10: "no_entitlement"}
	for i, w := range want {
		if got := status(t, st, i, "pdf").Status; got != w {
			t.Errorf("doc %d: stato %q, atteso %q", i, got, w)
		}
	}
	if res.OK != 9 || res.NotOA != 2 || res.NoEntitlement != 1 || res.Errors != 0 {
		t.Fatalf("res=%+v", res)
	}
	src := map[int]string{0: "elsevier", 2: "unpaywall", 5: "unpaywall"}
	for i, w := range src {
		if got := status(t, st, i, "pdf").Source; got != w {
			t.Errorf("doc %d: fonte %q, attesa %q", i, got, w)
		}
	}
	// i file ci sono, sono PDF veri e l'hash corrisponde; la pagina HTML non è stata salvata
	for _, i := range []int{0, 2, 5, 11} {
		r := status(t, st, i, "pdf")
		b, err := os.ReadFile(r.Path)
		if err != nil || !oa.IsPDF(b) {
			t.Fatalf("doc %d: file mancante o non PDF (%v)", i, err)
		}
		h := sha256.Sum256(b)
		if hex.EncodeToString(h[:]) != r.SHA256 || r.Size != int64(len(b)) {
			t.Errorf("doc %d: hash/size incoerenti", i)
		}
	}
	if r := status(t, st, 5, "pdf"); !strings.Contains(r.Detail, "cc-by-nc") {
		t.Errorf("doc 5 dovrebbe arrivare dalla seconda posizione (cc-by-nc): %q", r.Detail)
	}
	if !strings.HasSuffix(status(t, st, 4, "pdf").Path, "10.1016_t4.pdf") {
		t.Errorf("nome file: %s", status(t, st, 4, "pdf").Path)
	}
	if fs, _ := st.FileStats(id); fs["pdf"]["ok"] != 9 {
		t.Fatalf("FileStats: %+v", fs)
	}
}

func TestFetchResumeAndRetry(t *testing.T) {
	m := newMock(t, 12)
	e, st := setupFetch(t, m)
	id := loadDocs(t, e, st)
	o := FetchOpts{JobID: id, Elsevier: true, OA: true, Workers: 2}
	if _, err := e.Fetch(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	art, unp := m.ArticleCalls, m.UnpayCalls
	// seconda esecuzione: tutto già provato, nessuna chiamata
	res, err := e.Fetch(context.Background(), o)
	if err != nil || res.Pending != 0 || m.ArticleCalls != art || m.UnpayCalls != unp {
		t.Fatalf("la ripetizione ha rifatto lavoro: %+v err=%v", res, err)
	}
	// ritentare not_oa: solo quei 2 documenti, via Unpaywall (non elsevier: DOI 10.1000)
	o.Retry = []string{"not_oa"}
	res, err = e.Fetch(context.Background(), o)
	if err != nil || res.Pending != 2 || m.UnpayCalls != unp+2 {
		t.Fatalf("retry not_oa: %+v err=%v unpaywall %d->%d", res, err, unp, m.UnpayCalls)
	}
	// "all" ritenta tutto tranne gli ok: 1,7 (not_oa) + 10 (no_entitlement)
	o.Retry = []string{"all"}
	if res, _ = e.Fetch(context.Background(), o); res.Pending != 3 {
		t.Fatalf("retry all: %+v", res)
	}
}

func TestFetchQuotaPause(t *testing.T) {
	m := newMock(t, 12)
	m.ArticleLimit = 2
	e, st := setupFetch(t, m)
	id := loadDocs(t, e, st)
	res, err := e.Fetch(context.Background(), FetchOpts{JobID: id, Elsevier: true, OA: false, Workers: 1})
	var p *ErrPaused
	if !errors.As(err, &p) {
		t.Fatalf("atteso ErrPaused, ottenuto %v (res=%+v)", err, res)
	}
	if m.ArticleCalls > 3 {
		t.Fatalf("troppe chiamate dopo l'esaurimento: %d", m.ArticleCalls)
	}
	if res.Errors != 0 {
		t.Fatalf("la quota non è un errore del documento: %+v", res)
	}
}

func TestFetchHTMLInsteadOfPDFIsNotSaved(t *testing.T) {
	m := newMock(t, 4)
	m.HTMLAsPDF = true
	e, st := setupFetch(t, m)
	id := loadDocs(t, e, st)
	if _, err := e.Fetch(context.Background(), FetchOpts{JobID: id, Elsevier: true, OA: false}); err != nil {
		t.Fatal(err)
	}
	r := status(t, st, 0, "pdf")
	if r.Status != "no_entitlement" || r.Path != "" {
		t.Fatalf("%+v", r)
	}
	if _, err := os.Stat(e.FilesDir); err == nil {
		ents, _ := os.ReadDir(e.FilesDir)
		if len(ents) != 0 {
			t.Fatal("file scritti nonostante risposta non valida")
		}
	}
}

func TestFetchXMLElsevierOnly(t *testing.T) {
	m := newMock(t, 8)
	e, st := setupFetch(t, m)
	id := loadDocs(t, e, st)
	if _, err := e.Fetch(context.Background(), FetchOpts{JobID: id, Elsevier: true, OA: true, Formats: []string{"xml"}}); err != nil {
		t.Fatal(err)
	}
	if s := status(t, st, 0, "xml"); s.Status != "ok" || !strings.HasSuffix(s.Path, ".xml") {
		t.Fatalf("xml elsevier: %+v", s)
	}
	if s := status(t, st, 2, "xml"); s.Status != "no_entitlement" { // 403 e nessun XML da OA
		t.Fatalf("xml non autorizzato: %+v", s)
	}
	if s := status(t, st, 3, "xml"); s.Status != "not_available" { // DOI non Elsevier: nessun XML
		t.Fatalf("xml non Elsevier: %+v", s)
	}
}

func TestFetchValidationAndDryRun(t *testing.T) {
	m := newMock(t, 6)
	e, st := setupFetch(t, m)
	id := loadDocs(t, e, st)
	e.OA.Email = ""
	if _, err := e.Fetch(context.Background(), FetchOpts{JobID: id, OA: true, Elsevier: true}); err == nil {
		t.Fatal("fonte OA senza email accettata")
	}
	if _, err := e.Fetch(context.Background(), FetchOpts{JobID: id}); err == nil {
		t.Fatal("nessuna fonte accettata")
	}
	if _, err := e.Fetch(context.Background(), FetchOpts{JobID: id, Elsevier: true, Formats: []string{"docx"}}); err == nil {
		t.Fatal("formato non valido accettato")
	}
	art := m.ArticleCalls
	res, err := e.Fetch(context.Background(), FetchOpts{JobID: id, Elsevier: true, DryRun: true})
	if err != nil || res.Pending != 6 || m.ArticleCalls != art || res.Prefixes["10.1016"] != 3 || res.Prefixes["10.1000"] != 3 {
		t.Fatalf("dry-run: %+v err=%v", res, err)
	}
}

func TestSafeName(t *testing.T) {
	cases := map[string]string{
		"10.1016/J.Cell.2020.01(5)": "10.1016_j.cell.2020.01_5_",
		"../../etc/passwd":          "_.._etc_passwd",
		"...":                       "doc",
		"10.1/ä b#c?":               "10.1___b_c_",
	}
	for in, want := range cases {
		got := SafeName(in)
		if got != want || strings.Contains(got, "/") || strings.HasPrefix(got, ".") {
			t.Errorf("SafeName(%q) = %q, atteso %q", in, got, want)
		}
	}
}
