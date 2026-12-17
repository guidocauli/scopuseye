package api_test

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/guidocauli/scopuseye/internal/api"
	"github.com/guidocauli/scopuseye/internal/mockscopus"
	"github.com/guidocauli/scopuseye/internal/oa"
	"github.com/guidocauli/scopuseye/internal/remote"
	"github.com/guidocauli/scopuseye/internal/scopus"
	"github.com/guidocauli/scopuseye/internal/service"
	"github.com/guidocauli/scopuseye/internal/store"
)

type env struct {
	t        *testing.T
	mock     *mockscopus.Mock
	st       *store.Store
	svc      *service.Service
	srv      *httptest.Server
	rw, ro   string
	filesDir string
	tokens   *api.TokenStore
	api      *api.Server
}

func newEnv(t *testing.T, n int, withClient bool, origins ...string) *env {
	t.Helper()
	e := &env{t: t, mock: mockscopus.New(n)}
	e.mock.Errorf = t.Errorf
	t.Cleanup(e.mock.Close)
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	e.st = st
	e.filesDir = filepath.Join(dir, "files")
	var c *scopus.Client
	var o *oa.Client
	if withClient {
		c = scopus.New(e.mock.URL, "KEY", "", 1000)
		c.Quotas = st
		c.BackoffBase = time.Millisecond
		o = oa.New(e.mock.URL+"/unpaywall/v2", "x@example.org")
		o.AllowPrivate = true
		o.HostGap = time.Millisecond
	}
	e.svc = service.New(st, c, o, e.filesDir)
	t.Cleanup(e.svc.Close)
	e.tokens = &api.TokenStore{Path: filepath.Join(dir, "tokens.json")}
	if e.rw, err = e.tokens.Add("rw", api.ScopeRW); err != nil {
		t.Fatal(err)
	}
	if e.ro, err = e.tokens.Add("ro", api.ScopeRO); err != nil {
		t.Fatal(err)
	}
	e.api = api.New(e.svc, api.Options{Tokens: e.tokens, AllowOrigins: origins})
	e.srv = httptest.NewServer(e.api.Handler())
	t.Cleanup(e.srv.Close)
	return e
}

func (e *env) do(method, path, token string, body ...any) (*http.Response, []byte) {
	e.t.Helper()
	var b any
	if len(body) > 0 {
		b = body[0]
	}
	return e.doH(method, path, token, b)
}

func (e *env) doH(method, path, token string, body any, hdr ...string) (*http.Response, []byte) {
	e.t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	case []byte:
		rd = bytes.NewReader(b)
	default:
		j, _ := json.Marshal(b)
		rd = bytes.NewReader(j)
	}
	req, _ := http.NewRequest(method, e.srv.URL+"/api/v1"+path, rd)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if rd != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

func (e *env) remote() *remote.Client { return remote.New(e.srv.URL, e.rw) }

func waitTask(t *testing.T, be service.Backend, id string) *service.TaskInfo {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		ti, err := be.Task(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if ti.Status != service.TaskRunning {
			return ti
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("task non concluso entro 20s")
	return nil
}

func TestAuthAndScopes(t *testing.T) {
	e := newEnv(t, 5, true)
	for _, p := range []string{"/health", "/openapi.yaml"} {
		if r, _ := e.do("GET", p, ""); r.StatusCode != 200 {
			t.Errorf("%s pubblico: %d", p, r.StatusCode)
		}
	}
	cases := []struct {
		name, method, path, tok string
		body                    any
		want                    int
	}{
		{"senza token", "GET", "/jobs", "", nil, 401},
		{"token errato", "GET", "/jobs", "se_sbagliato", nil, 401},
		{"ro legge", "GET", "/jobs", e.ro, nil, 200},
		{"ro non scrive", "POST", "/jobs", e.ro, map[string]any{"query": "x"}, 403},
		{"ro non cancella", "DELETE", "/jobs/1", e.ro, nil, 403},
		{"ro non usa quota", "POST", "/search", e.ro, map[string]any{"query": "x"}, 403},
		{"rw scrive", "POST", "/jobs", e.rw, map[string]any{"query": "TITLE(x)"}, 201},
	}
	for _, c := range cases {
		if r, b := e.do(c.method, c.path, c.tok, c.body); r.StatusCode != c.want {
			t.Errorf("%s: %d, atteso %d (%s)", c.name, r.StatusCode, c.want, b)
		}
	}
	// intestazione Bearer in minuscolo e schema sbagliato
	if r, _ := e.doH("GET", "/jobs", "", nil, "Authorization", "bearer "+e.ro); r.StatusCode != 200 {
		t.Errorf("schema bearer case-insensitive: %d", r.StatusCode)
	}
	if r, _ := e.doH("GET", "/jobs", "", nil, "Authorization", "Basic "+e.ro); r.StatusCode != 401 {
		t.Errorf("schema Basic accettato: %d", r.StatusCode)
	}
	r, _ := e.do("GET", "/jobs", "")
	if r.Header.Get("WWW-Authenticate") == "" || r.Header.Get("X-Content-Type-Options") != "nosniff" || r.Header.Get("Cache-Control") != "no-store" {
		t.Error("intestazioni di sicurezza mancanti")
	}
	// revoca effettiva senza riavvio
	if err := e.tokens.Remove("ro"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond)
	if r, _ := e.do("GET", "/jobs", e.ro); r.StatusCode != 401 {
		t.Errorf("token revocato ancora valido: %d", r.StatusCode)
	}
}

func TestTokenStoreHashOnly(t *testing.T) {
	ts := &api.TokenStore{Path: filepath.Join(t.TempDir(), "sub", "tokens.json")}
	tok, err := ts.Add("a", api.ScopeRW)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(ts.Path)
	if strings.Contains(string(raw), tok) || strings.Contains(string(raw), tok[3:]) {
		t.Fatal("il token in chiaro è nel file")
	}
	if st, _ := os.Stat(ts.Path); st.Mode().Perm() != 0o600 {
		t.Fatalf("permessi %v", st.Mode().Perm())
	}
	if _, _, ok := ts.Verify(tok); !ok {
		t.Fatal("token valido rifiutato")
	}
	if _, _, ok := ts.Verify(tok + "x"); ok {
		t.Fatal("token alterato accettato")
	}
	if _, err := ts.Add("a", api.ScopeRO); err == nil {
		t.Fatal("nome duplicato accettato")
	}
	if _, err := ts.Add("b", "admin"); err == nil {
		t.Fatal("scope non valido accettato")
	}
	if _, err := ts.Add("", api.ScopeRO); err == nil {
		t.Fatal("nome vuoto accettato")
	}
	if err := ts.Remove("zzz"); err == nil {
		t.Fatal("rimozione di token inesistente senza errore")
	}
}

// Ogni rotta registrata deve essere descritta nella specifica OpenAPI.
func TestRoutesMatchOpenAPI(t *testing.T) {
	e := newEnv(t, 1, false)
	spec := string(api.Spec())
	type block struct{ methods map[string]bool }
	paths := map[string]*block{}
	var cur *block
	for _, ln := range strings.Split(spec[strings.Index(spec, "\npaths:"):], "\n") {
		if strings.HasPrefix(ln, "  /") && strings.HasSuffix(ln, ":") {
			cur = &block{methods: map[string]bool{}}
			paths[strings.TrimSuffix(strings.TrimSpace(ln), ":")] = cur
		} else if cur != nil && strings.HasPrefix(ln, "    ") && !strings.HasPrefix(ln, "     ") && strings.HasSuffix(ln, ":") {
			cur.methods[strings.ToUpper(strings.TrimSuffix(strings.TrimSpace(ln), ":"))] = true
		}
	}
	routes := e.api.Routes()
	if len(routes) < 15 {
		t.Fatalf("poche rotte registrate: %d", len(routes))
	}
	seen := map[string]bool{}
	for _, r := range routes {
		p := strings.ReplaceAll(r.Pattern, "...}", "}")
		b := paths[p]
		if b == nil {
			t.Errorf("rotta %s %s assente da OpenAPI", r.Method, p)
			continue
		}
		if !b.methods[r.Method] {
			t.Errorf("metodo %s mancante per %s in OpenAPI", r.Method, p)
		}
		seen[p+" "+r.Method] = true
	}
	for p, b := range paths {
		for m := range b.methods {
			if m != "PARAMETERS" && !seen[p+" "+m] {
				t.Errorf("OpenAPI descrive %s %s che il server non espone", m, p)
			}
		}
	}
}

func TestEndToEndViaRemoteClient(t *testing.T) {
	e := newEnv(t, 12, true)
	e.mock.SearchLimit = 1000
	be := e.remote()
	ctx := context.Background()

	id, err := be.NewJob(ctx, service.NewJobReq{Name: "e2e", Query: "TITLE(x)", View: "complete", Split: "year", YearFrom: 2020, YearTo: 2023})
	if err != nil {
		t.Fatal(err)
	}
	ti, err := be.StartTask(ctx, service.TaskReq{Kind: service.TaskJobRun, JobID: id})
	if err != nil {
		t.Fatal(err)
	}
	if ti = waitTask(t, be, ti.ID); ti.Status != service.TaskDone || len(ti.Log) == 0 {
		t.Fatalf("task: %+v", ti)
	}
	jd, err := be.Job(ctx, id)
	if err != nil || jd.Job.Status != "done" || jd.Job.Fetched != 12 || len(jd.Parts) != 4 || jd.Stats.Docs != 12 {
		t.Fatalf("job: %+v err=%v", jd, err)
	}
	if ti, err = be.StartTask(ctx, service.TaskReq{Kind: service.TaskEnrich, JobID: id, Limit: 3}); err != nil {
		t.Fatal(err)
	}
	if ti = waitTask(t, be, ti.ID); ti.Status != service.TaskDone {
		t.Fatalf("enrich: %+v", ti)
	}
	if ti, err = be.StartTask(ctx, service.TaskReq{Kind: service.TaskFetch, JobID: id, Formats: []string{"pdf"}}); err != nil {
		t.Fatal(err)
	}
	if ti = waitTask(t, be, ti.ID); ti.Status != service.TaskDone || !strings.Contains(ti.Summary, "ok ") {
		t.Fatalf("fetch: %+v", ti)
	}

	// documenti: filtri, ordinamento, paginazione
	pg, err := be.Docs(ctx, store.DocQuery{JobID: id, Sort: "-cited", Limit: 5})
	if err != nil || pg.Total != 12 || len(pg.Docs) != 5 || pg.Docs[0].CitedBy < pg.Docs[1].CitedBy || pg.Docs[0].Abstract != "" {
		t.Fatalf("docs: %+v err=%v", pg, err)
	}
	pg2, _ := be.Docs(ctx, store.DocQuery{JobID: id, Sort: "-cited", Limit: 5, Offset: 5})
	if len(pg2.Docs) != 5 || pg2.Docs[0].EID == pg.Docs[0].EID {
		t.Fatalf("paginazione: %+v", pg2)
	}
	if p, _ := be.Docs(ctx, store.DocQuery{HasPDF: "yes"}); p.Total == 0 {
		t.Fatal("filtro pdf=yes vuoto")
	}
	if p, _ := be.Docs(ctx, store.DocQuery{Enriched: "yes"}); p.Total != 3 {
		t.Fatalf("enriched=yes: %d, attesi 3", p.Total)
	}
	if p, _ := be.Docs(ctx, store.DocQuery{YearFrom: 2021, YearTo: 2021}); p.Total != 3 {
		t.Fatalf("anno 2021: %d, attesi 3", p.Total)
	}
	if _, err := be.Docs(ctx, store.DocQuery{Sort: "drop table"}); err == nil {
		t.Fatal("ordinamento arbitrario accettato")
	} else {
		var inv *service.InvalidError
		if !errors.As(err, &inv) {
			t.Fatalf("atteso InvalidError, ottenuto %v", err)
		}
	}

	// dettaglio per EID e per DOI (con "/"), senza percorsi del server
	d, err := be.Doc(ctx, "2-s2.0-1011")
	if err != nil || d.Doc.EID != "2-s2.0-1011" {
		t.Fatalf("doc per EID: %+v %v", d, err)
	}
	var withFile *service.DocDetail
	for _, doi := range []string{"10.1016/t0", "10.1016/t4"} {
		dd, err := be.Doc(ctx, doi)
		if err != nil {
			t.Fatalf("doc per DOI %s: %v", doi, err)
		}
		for _, f := range dd.Files {
			if f.Path != "" {
				t.Fatalf("percorso del server esposto: %q", f.Path)
			}
			if f.Status == "ok" {
				withFile = dd
			}
		}
	}
	if withFile == nil {
		t.Fatal("nessun documento con file ok")
	}
	if _, err := be.Doc(ctx, "2-s2.0-9999"); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("atteso ErrNotFound, ottenuto %v", err)
	}

	// file: scaricabile, PDF vero
	rc, name, err := be.File(ctx, withFile.Doc.EID, "pdf")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if !oa.IsPDF(b) || !strings.HasSuffix(name, ".pdf") {
		t.Fatalf("file scaricato non valido: %q %q", name, b[:min(10, len(b))])
	}
	if _, _, err := be.File(ctx, "2-s2.0-1001", "xml"); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("xml inesistente: %v", err)
	}

	// export in tutti i formati, anche via HTTP
	for _, f := range []string{"jsonl", "csv", "bibtex", "ris"} {
		var buf bytes.Buffer
		if err := be.Export(ctx, &buf, f, id, f == "jsonl"); err != nil || buf.Len() == 0 {
			t.Fatalf("export %s: %v (%d byte)", f, err, buf.Len())
		}
	}
	if r, b := e.do("GET", "/export?format=xml", e.ro); r.StatusCode != 400 {
		t.Fatalf("formato export non valido: %d %s", r.StatusCode, b)
	}

	st, err := be.Stats(ctx, id)
	if err != nil || st.Docs.Docs != 12 || st.Docs.Enriched != 3 || st.Files["pdf"]["ok"] == 0 {
		t.Fatalf("stats: %+v %v", st, err)
	}
	if q, err := be.Quota(ctx); err != nil || len(q) == 0 {
		t.Fatalf("quota: %+v %v", q, err)
	}
	if res, err := be.Search(ctx, service.SearchReq{Query: "TITLE(x)", Limit: 3}); err != nil || len(res.Docs) != 3 || res.Total != 12 {
		t.Fatalf("search: %+v %v", res, err)
	}
	if res, err := be.Search(ctx, service.SearchReq{Query: "TITLE(x)", CountOnly: true}); err != nil || res.Total != 12 {
		t.Fatalf("count-only: %+v %v", res, err)
	}
	if est, err := be.Estimate(ctx, service.EstimateReq{Query: "TITLE(x)", View: "complete"}); err != nil || est.Total != 12 {
		t.Fatalf("estimate: %+v %v", est, err)
	}
	if err := be.DeleteJob(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := be.Job(ctx, id); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("job eliminato ancora presente: %v", err)
	}
	if p, _ := be.Docs(ctx, store.DocQuery{}); p.Total != 12 {
		t.Fatal("eliminare un job non deve cancellare i documenti")
	}
}

// gate blocca le ricerche del mock finché non viene aperto.
type gate struct {
	once sync.Once
	ch   chan struct{}
}

func newGate() *gate  { return &gate{ch: make(chan struct{})} }
func (g *gate) open() { g.once.Do(func() { close(g.ch) }) }

func TestConflictCancelAndSSE(t *testing.T) {
	e := newEnv(t, 60, true)
	g := newGate()
	t.Cleanup(g.open)
	e.mock.OnSearch = func(n int) {
		if n >= 2 {
			<-g.ch
		}
	}
	be := e.remote()
	ctx := context.Background()
	id, _ := be.NewJob(ctx, service.NewJobReq{Query: "TITLE(x)", View: "complete"})
	ti, err := be.StartTask(ctx, service.TaskReq{Kind: service.TaskJobRun, JobID: id})
	if err != nil {
		t.Fatal(err)
	}
	// SSE: snapshot subito, poi log e stato finale
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/v1/tasks/"+ti.ID+"/events", nil)
	req.Header.Set("Authorization", "Bearer "+e.ro)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("content-type SSE: %q", ct)
	}
	events := make(chan string, 100)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			if strings.HasPrefix(sc.Text(), "event: ") {
				events <- strings.TrimPrefix(sc.Text(), "event: ")
			}
		}
		close(events)
	}()
	if ev := <-events; ev != "snapshot" {
		t.Fatalf("primo evento %q", ev)
	}

	// conflitti: stesso job, eliminazione mentre gira
	if _, err := be.StartTask(ctx, service.TaskReq{Kind: service.TaskJobRun, JobID: id}); !errors.Is(err, service.ErrConflict) {
		t.Fatalf("secondo job_run sullo stesso job: %v", err)
	}
	if err := be.DeleteJob(ctx, id); !errors.Is(err, service.ErrConflict) {
		t.Fatalf("eliminazione di un job in esecuzione: %v", err)
	}
	// annullamento: il task si chiude e il job resta riprendibile
	if err := be.CancelTask(ctx, ti.ID); err != nil {
		t.Fatal(err)
	}
	g.open()
	if fin := waitTask(t, be, ti.ID); fin.Status != service.TaskCanceled {
		t.Fatalf("stato dopo annullamento: %+v", fin)
	}
	gotStatus := false
	for ev := range events { // il flusso termina da solo dopo l'evento finale
		if ev == "status" {
			gotStatus = true
		}
	}
	if !gotStatus {
		t.Fatal("evento di stato finale non ricevuto via SSE")
	}
	jd, _ := be.Job(ctx, id)
	if jd.Job.Status != "paused" {
		t.Fatalf("job dopo annullamento: %q", jd.Job.Status)
	}
	// ripresa
	e.mock.OnSearch = nil
	ti2, err := be.StartTask(ctx, service.TaskReq{Kind: service.TaskJobRun, JobID: id})
	if err != nil {
		t.Fatal(err)
	}
	if fin := waitTask(t, be, ti2.ID); fin.Status != service.TaskDone {
		t.Fatalf("ripresa: %+v", fin)
	}
	if jd, _ = be.Job(ctx, id); jd.Stats.Docs != 60 {
		t.Fatalf("documenti dopo ripresa: %d", jd.Stats.Docs)
	}
	// SSE su task già concluso: snapshot e chiusura
	r2, _ := http.NewRequest("GET", e.srv.URL+"/api/v1/tasks/"+ti2.ID+"/events", nil)
	r2.Header.Set("Authorization", "Bearer "+e.ro)
	resp2, err := http.DefaultClient.Do(r2)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp2.Body)
	resp2.Body.Close()
	if !strings.Contains(string(b), "event: snapshot") {
		t.Fatalf("snapshot su task concluso: %q", b)
	}
	if r, _ := e.do("GET", "/tasks/t999/events", e.ro); r.StatusCode != 404 {
		t.Fatalf("task inesistente: %d", r.StatusCode)
	}
}

func TestQuotaAndNoClientMapping(t *testing.T) {
	e := newEnv(t, 5, true)
	e.mock.SearchLimit = 1
	e.mock.ResetIn = 600 * time.Second
	if r, _ := e.do("POST", "/search", e.rw, map[string]any{"query": "TITLE(x)"}); r.StatusCode != 200 {
		t.Fatalf("prima ricerca: %d", r.StatusCode)
	}
	r, b := e.do("POST", "/search", e.rw, map[string]any{"query": "TITLE(x)"})
	if r.StatusCode != 429 || r.Header.Get("Retry-After") == "" || !strings.Contains(string(b), "quota_exhausted") {
		t.Fatalf("quota esaurita: %d %v %s", r.StatusCode, r.Header, b)
	}
	// il client remoto la rende come QuotaError
	var qe *scopus.QuotaError
	if _, err := e.remote().Search(context.Background(), service.SearchReq{Query: "TITLE(x)"}); !errors.As(err, &qe) {
		t.Fatalf("atteso QuotaError, ottenuto %v", err)
	}
	// senza API key: dati locali ok, operazioni Elsevier 503
	e2 := newEnv(t, 5, false)
	if r, b := e2.do("POST", "/search", e2.rw, map[string]any{"query": "x"}); r.StatusCode != 503 || !strings.Contains(string(b), "no_api_key") {
		t.Fatalf("senza client: %d %s", r.StatusCode, b)
	}
	if r, _ := e2.do("GET", "/documents", e2.ro); r.StatusCode != 200 {
		t.Fatalf("documenti in sola consultazione: %d", r.StatusCode)
	}
	// l'API key non compare mai nelle risposte di errore
	if strings.Contains(string(b), "KEY") {
		t.Fatal("segreto nella risposta")
	}
}

func TestStrictInput(t *testing.T) {
	e := newEnv(t, 3, true)
	cases := []struct {
		name, path string
		body       any
		hdr        []string
		want       int
	}{
		{"campo sconosciuto", "/jobs", `{"query":"x","hack":1}`, nil, 400},
		{"JSON rotto", "/jobs", `{"query":`, nil, 400},
		{"dati extra", "/jobs", `{"query":"x"} {"a":1}`, nil, 400},
		{"query vuota", "/jobs", `{"query":" "}`, nil, 400},
		{"vista non valida", "/jobs", `{"query":"x","view":"boh"}`, nil, 400},
		{"split year senza anni", "/jobs", `{"query":"x","split":"year"}`, nil, 400},
		{"content-type errato", "/jobs", `{"query":"x"}`, []string{"Content-Type", "text/plain"}, 415},
		{"corpo troppo grande", "/jobs", `{"query":"` + strings.Repeat("a", 2<<20) + `"}`, nil, 413},
		{"kind non valido", "/tasks", `{"kind":"format_disk"}`, nil, 400},
		{"job_run senza job", "/tasks", `{"kind":"job_run"}`, nil, 400},
		{"job inesistente", "/tasks", `{"kind":"enrich","job_id":99}`, nil, 404},
		{"workers eccessivi", "/tasks", `{"kind":"enrich","workers":1000}`, nil, 400},
		{"formato fetch non valido", "/tasks", `{"kind":"fetch","formats":["exe"]}`, nil, 400},
		{"limit negativo", "/tasks", `{"kind":"enrich","limit":-1}`, nil, 400},
		{"limit di ricerca eccessivo", "/search", `{"query":"x","limit":99999}`, nil, 400},
		{"vista di ricerca non valida", "/search", `{"query":"x","view":"x"}`, nil, 400},
	}
	for _, c := range cases {
		r, b := e.doH("POST", c.path, e.rw, c.body, c.hdr...)
		if r.StatusCode != c.want {
			t.Errorf("%s: %d, atteso %d (%.100s)", c.name, r.StatusCode, c.want, b)
		}
		if r.StatusCode >= 400 && !strings.Contains(string(b), `"error"`) {
			t.Errorf("%s: corpo di errore non standard: %.100s", c.name, b)
		}
	}
	for _, p := range []string{"/jobs/abc", "/jobs/0", "/jobs/-1", "/documents?min_cited=x", "/documents?limit=-5", "/documents?sort=zz",
		"/documents?enriched=forse", "/documents?pdf=boh", "/stats?job=x"} {
		if r, b := e.do("GET", p, e.ro); r.StatusCode != 400 {
			t.Errorf("GET %s: %d, atteso 400 (%.100s)", p, r.StatusCode, b)
		}
	}
	if r, _ := e.do("GET", "/jobs/12345", e.ro); r.StatusCode != 404 {
		t.Errorf("job inesistente: %d", r.StatusCode)
	}
	if r, _ := e.do("PUT", "/jobs", e.rw); r.StatusCode != 405 && r.StatusCode != 404 {
		t.Errorf("metodo non previsto: %d", r.StatusCode)
	}
}

// LIKE: i caratteri speciali del testo cercato non devono comportarsi da jolly.
func TestSearchTextEscapesWildcards(t *testing.T) {
	e := newEnv(t, 12, true)
	be := e.svc
	ctx := context.Background()
	id, _ := be.NewJob(ctx, service.NewJobReq{Query: "TITLE(x)"})
	ti, _ := be.StartTask(ctx, service.TaskReq{Kind: service.TaskJobRun, JobID: id})
	waitTask(t, be, ti.ID)
	count := func(q string) int {
		p, err := be.Docs(ctx, store.DocQuery{Text: q})
		if err != nil {
			t.Fatal(err)
		}
		return p.Total
	}
	if count("Titolo 1") != 3 { // Titolo 1, 10, 11
		t.Errorf("ricerca testuale: %d", count("Titolo 1"))
	}
	for _, q := range []string{"%", "_", "Titolo _", `\`, "'; DROP TABLE documents; --"} {
		n := count(q)
		if q == "Titolo _" && n != 0 { // '_' letterale: nessun titolo lo contiene
			t.Errorf("%q è stato trattato come jolly: %d", q, n)
		}
		if q == "%" && n != 0 {
			t.Errorf("%% trattato come jolly: %d", n)
		}
	}
	if p, _ := be.Docs(ctx, store.DocQuery{}); p.Total != 12 {
		t.Fatal("la tabella documenti è stata alterata")
	}
}

func TestFileServingIsConfined(t *testing.T) {
	e := newEnv(t, 4, true)
	ctx := context.Background()
	id, _ := e.svc.NewJob(ctx, service.NewJobReq{Query: "TITLE(x)"})
	ti, _ := e.svc.StartTask(ctx, service.TaskReq{Kind: service.TaskJobRun, JobID: id})
	waitTask(t, e.svc, ti.ID)

	secret := filepath.Join(t.TempDir(), "segreto.txt")
	os.WriteFile(secret, []byte("CONTENUTO-RISERVATO"), 0o600)
	os.MkdirAll(filepath.Join(e.filesDir, "2020"), 0o750)

	// 1) percorso assoluto fuori dalla directory (database manomesso)
	e.st.PutFile(store.FileRec{EID: "2-s2.0-1000", Fmt: "pdf", Status: "ok", Path: secret})
	// 2) link simbolico dentro la directory che punta fuori
	link := filepath.Join(e.filesDir, "2020", "link.pdf")
	if err := os.Symlink(secret, link); err != nil {
		t.Skip("symlink non disponibili:", err)
	}
	e.st.PutFile(store.FileRec{EID: "2-s2.0-1001", Fmt: "pdf", Status: "ok", Path: link})
	// 3) percorso con ".."
	e.st.PutFile(store.FileRec{EID: "2-s2.0-1002", Fmt: "pdf", Status: "ok", Path: filepath.Join(e.filesDir, "2020", "..", "..", "segreto.txt")})
	// 4) file legittimo
	good := filepath.Join(e.filesDir, "2020", "ok.pdf")
	os.WriteFile(good, []byte("%PDF-1.4 ok"), 0o640)
	e.st.PutFile(store.FileRec{EID: "2-s2.0-1003", Fmt: "pdf", Status: "ok", Path: good})

	for _, eid := range []string{"2-s2.0-1000", "2-s2.0-1001", "2-s2.0-1002"} {
		r, b := e.do("GET", "/files/"+eid+"/pdf", e.ro)
		if r.StatusCode == 200 || strings.Contains(string(b), "RISERVATO") {
			t.Errorf("%s: file fuori dalla directory servito (%d)", eid, r.StatusCode)
		}
		if strings.Contains(string(b), secret) || strings.Contains(string(b), e.filesDir) {
			t.Errorf("%s: percorso interno nella risposta: %s", eid, b)
		}
	}
	r, b := e.do("GET", "/files/2-s2.0-1003/pdf", e.ro)
	if r.StatusCode != 200 || !strings.HasPrefix(string(b), "%PDF") ||
		!strings.Contains(r.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("file legittimo: %d %q %v", r.StatusCode, b, r.Header)
	}
	// formato e identificativi anomali
	for _, p := range []string{"/files/2-s2.0-1003/exe", "/files/..%2F..%2Fetc%2Fpasswd/pdf", "/files/nonesiste/pdf"} {
		if r, _ := e.do("GET", p, e.ro); r.StatusCode == 200 {
			t.Errorf("%s servito", p)
		}
	}
}

func TestCORS(t *testing.T) {
	e := newEnv(t, 1, false, "https://app.example.org")
	req, _ := http.NewRequest("OPTIONS", e.srv.URL+"/api/v1/jobs", nil)
	req.Header.Set("Origin", "https://app.example.org")
	req.Header.Set("Access-Control-Request-Method", "GET")
	resp, _ := http.DefaultClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != 204 || resp.Header.Get("Access-Control-Allow-Origin") != "https://app.example.org" {
		t.Fatalf("preflight ammesso: %d %v", resp.StatusCode, resp.Header)
	}
	req2, _ := http.NewRequest("OPTIONS", e.srv.URL+"/api/v1/jobs", nil)
	req2.Header.Set("Origin", "https://evil.example.org")
	resp2, _ := http.DefaultClient.Do(req2)
	resp2.Body.Close()
	if resp2.Header.Get("Access-Control-Allow-Origin") != "" || resp2.StatusCode == 204 {
		t.Fatalf("origine non ammessa: %d %v", resp2.StatusCode, resp2.Header)
	}
	// risposta normale con origine ammessa
	req3, _ := http.NewRequest("GET", e.srv.URL+"/api/v1/health", nil)
	req3.Header.Set("Origin", "https://app.example.org")
	resp3, _ := http.DefaultClient.Do(req3)
	resp3.Body.Close()
	if resp3.Header.Get("Access-Control-Allow-Origin") != "https://app.example.org" || !strings.Contains(resp3.Header.Get("Vary"), "Origin") {
		t.Fatalf("CORS su GET: %v", resp3.Header)
	}
	// nessuna origine configurata = nessun CORS
	e2 := newEnv(t, 1, false)
	req4, _ := http.NewRequest("GET", e2.srv.URL+"/api/v1/health", nil)
	req4.Header.Set("Origin", "https://app.example.org")
	resp4, _ := http.DefaultClient.Do(req4)
	resp4.Body.Close()
	if resp4.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("CORS attivo senza origini configurate")
	}
}

func TestConcurrentReadsWhileRunning(t *testing.T) {
	e := newEnv(t, 200, true)
	be := e.svc
	ctx := context.Background()
	id, _ := be.NewJob(ctx, service.NewJobReq{Query: "TITLE(x)", View: "complete"})
	ti, _ := be.StartTask(ctx, service.TaskReq{Kind: service.TaskJobRun, JobID: id})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 30; j++ {
				be.Jobs(ctx)
				be.Job(ctx, id)
				be.Docs(ctx, store.DocQuery{JobID: id, Limit: 20})
				be.Tasks(ctx)
				be.Stats(ctx, id)
			}
		}()
	}
	wg.Wait()
	if fin := waitTask(t, be, ti.ID); fin.Status != service.TaskDone {
		t.Fatalf("%+v", fin)
	}
	if jd, _ := be.Job(ctx, id); jd.Stats.Docs != 200 {
		t.Fatalf("documenti: %d", jd.Stats.Docs)
	}
}

// I nomi dei campi JSON devono coincidere con la specifica (snake_case).
func TestJSONFieldNames(t *testing.T) {
	e := newEnv(t, 3, true)
	if _, b := e.do("GET", "/quota", e.ro); strings.TrimSpace(string(b)) != "[]" {
		t.Errorf("quota vuota deve essere [], ottenuto %q", b)
	}
	e.mock.SearchLimit = 1000
	ctx := context.Background()
	id, _ := e.svc.NewJob(ctx, service.NewJobReq{Query: "TITLE(x)"})
	ti, _ := e.svc.StartTask(ctx, service.TaskReq{Kind: service.TaskJobRun, JobID: id})
	waitTask(t, e.svc, ti.ID)
	check := func(path string, want ...string) {
		r, b := e.do("GET", path, e.ro)
		if r.StatusCode != 200 {
			t.Fatalf("%s: %d %s", path, r.StatusCode, b)
		}
		var m any
		json.Unmarshal(b, &m)
		var first map[string]any
		switch v := m.(type) {
		case []any:
			first = v[0].(map[string]any)
		case map[string]any:
			first = v
		}
		for _, k := range want {
			if _, ok := first[k]; !ok {
				t.Errorf("%s: campo %q assente (%.200s)", path, k, b)
			}
		}
		for k := range first {
			if k != strings.ToLower(k) {
				t.Errorf("%s: campo %q non è minuscolo", path, k)
			}
		}
	}
	check("/jobs", "id", "name", "query", "status", "parts", "parts_done", "fetched", "total", "created")
	check("/tasks", "id", "kind", "status", "started")
	check("/documents", "total", "docs")
	check("/stats", "docs", "files")
	check("/quota", "api")
	r, b := e.do("POST", "/estimate", e.rw, map[string]any{"query": "TITLE(x)"})
	var est map[string]any
	json.Unmarshal(b, &est)
	for _, k := range []string{"total", "search_calls", "enrich_calls", "search_weeks", "enrich_weeks", "search_quota_week", "enrich_quota_week"} {
		if _, ok := est[k]; !ok || r.StatusCode != 200 {
			t.Errorf("estimate: campo %q assente (%d %s)", k, r.StatusCode, b)
		}
	}
}

// Senza API key i task che usano Elsevier vanno rifiutati (prima: panic che
// faceva cadere l'intero server).
func TestTasksWithoutAPIKey(t *testing.T) {
	e := newEnv(t, 5, true)
	ctx := context.Background()
	id, _ := e.svc.NewJob(ctx, service.NewJobReq{Query: "TITLE(x)"})
	ti, _ := e.svc.StartTask(ctx, service.TaskReq{Kind: service.TaskJobRun, JobID: id})
	waitTask(t, e.svc, ti.ID)
	e.svc.Client = nil
	for _, body := range []map[string]any{{"kind": "enrich"}, {"kind": "job_run", "job_id": id}, {"kind": "fetch"},
		{"kind": "fetch", "sources": []string{"elsevier", "oa"}}} {
		if r, b := e.do("POST", "/tasks", e.rw, body); r.StatusCode != 503 || !strings.Contains(string(b), "no_api_key") {
			t.Errorf("%v: %d %s", body, r.StatusCode, b)
		}
	}
	// solo open access: consentito senza API key
	r, b := e.do("POST", "/tasks", e.rw, map[string]any{"kind": "fetch", "sources": []string{"oa"}})
	if r.StatusCode != 202 {
		t.Fatalf("fetch solo OA: %d %s", r.StatusCode, b)
	}
	var ti2 service.TaskInfo
	json.Unmarshal(b, &ti2)
	if fin := waitTask(t, e.svc, ti2.ID); fin.Status != service.TaskDone {
		t.Fatalf("fetch solo OA: %+v", fin)
	}
	if r, _ := e.do("GET", "/health", ""); r.StatusCode != 200 {
		t.Fatal("server non più raggiungibile")
	}
}

// Una query rifiutata da Elsevier arriva al client come 400 con il motivo.
func TestInvalidQueryMessage(t *testing.T) {
	e := newEnv(t, 3, true)
	r, b := e.do("POST", "/search", e.rw, map[string]any{"query": "ERRORE(x"})
	if r.StatusCode != 400 || !strings.Contains(string(b), "Error translating query") || strings.Contains(string(b), "KEY") {
		t.Fatalf("%d %s", r.StatusCode, b)
	}
	var inv *service.InvalidError
	if _, err := e.remote().Search(context.Background(), service.SearchReq{Query: "ERRORE(x"}); !errors.As(err, &inv) {
		t.Fatalf("client remoto: %v", err)
	}
}

// Un'esportazione che fallisce a metà non deve sembrare completa al client.
func TestExportFailureIsVisible(t *testing.T) {
	e := newEnv(t, 700, true)
	ctx := context.Background()
	id, _ := e.svc.NewJob(ctx, service.NewJobReq{Query: "TITLE(x)"})
	ti, _ := e.svc.StartTask(ctx, service.TaskReq{Kind: service.TaskJobRun, JobID: id})
	waitTask(t, e.svc, ti.ID)
	// riga illeggibile oltre il primo blocco di lettura
	db, err := sql.Open("sqlite", e.st.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE documents SET year='non-numero' WHERE eid='2-s2.0-1650'`); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	err = e.remote().Export(ctx, &buf, "jsonl", 0, false)
	if err == nil {
		t.Fatalf("esportazione troncata (%d byte) senza errore", buf.Len())
	}
	if buf.Len() == 0 {
		t.Fatal("atteso un inizio di risposta prima dell'errore")
	}
	// errore prima di ogni byte: risposta d'errore normale
	db.Exec(`UPDATE documents SET year='non-numero' WHERE eid='2-s2.0-1000'`)
	r, b := e.do("GET", "/export?format=csv", e.ro)
	_ = r
	if r.StatusCode == 200 && !strings.Contains(string(b), "eid,doi") {
		t.Fatalf("risposta: %d %.80s", r.StatusCode, b)
	}
}
