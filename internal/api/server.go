// Package api espone il service come API REST/JSON (con SSE per i task),
// pensata per frontend web e altre applicazioni.
package api

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/guidocauli/scopuseye/internal/export"
	"github.com/guidocauli/scopuseye/internal/scopus"
	"github.com/guidocauli/scopuseye/internal/service"
	"github.com/guidocauli/scopuseye/internal/store"
)

//go:embed openapi.yaml
var openapiSpec []byte

// Spec restituisce la specifica OpenAPI incorporata.
func Spec() []byte { return openapiSpec }

const (
	maxJSONBody = 1 << 20
	apiPrefix   = "/api/v1"
)

type Options struct {
	Tokens       *TokenStore
	NoAuth       bool     // solo per sviluppo locale: il chiamante lo limita a loopback
	AllowOrigins []string // origini CORS ammesse (confronto esatto); vuoto = nessun CORS
	Logger       *slog.Logger
}

type Server struct {
	svc *service.Service
	opt Options
	log *slog.Logger
	mux *http.ServeMux
	rts []Route
}

// Route descrive una rotta pubblicata (usata anche dai test di coerenza con OpenAPI).
type Route struct {
	Method, Pattern string
	Public          bool // senza autenticazione
}

func New(svc *service.Service, o Options) *Server {
	s := &Server{svc: svc, opt: o, log: o.Logger, mux: http.NewServeMux()}
	if s.log == nil {
		s.log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	s.routes()
	return s
}

// Routes elenca le rotte registrate.
func (s *Server) Routes() []Route { return s.rts }

func (s *Server) handle(method, pattern string, public bool, h http.HandlerFunc) {
	s.rts = append(s.rts, Route{Method: method, Pattern: pattern, Public: public})
	s.mux.HandleFunc(method+" "+apiPrefix+pattern, s.wrap(method, public, h))
}

func (s *Server) routes() {
	s.handle("GET", "/health", true, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]string{"status": "ok"})
	})
	s.handle("GET", "/openapi.yaml", true, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
		w.Write(openapiSpec)
	})
	s.handle("GET", "/version", false, func(w http.ResponseWriter, r *http.Request) {
		v, _ := s.svc.Version(r.Context())
		writeJSON(w, 200, v)
	})
	s.handle("GET", "/quota", false, func(w http.ResponseWriter, r *http.Request) {
		q, err := s.svc.Quota(r.Context())
		s.reply(w, r, 200, q, err)
	})
	s.handle("POST", "/quota/forget", false, func(w http.ResponseWriter, r *http.Request) {
		s.reply204(w, r, s.svc.ForgetQuota(r.Context()))
	})
	s.handle("POST", "/search", false, func(w http.ResponseWriter, r *http.Request) {
		var req service.SearchReq
		if !s.decode(w, r, &req) {
			return
		}
		res, err := s.svc.Search(r.Context(), req)
		s.reply(w, r, 200, res, err)
	})
	s.handle("POST", "/estimate", false, func(w http.ResponseWriter, r *http.Request) {
		var req service.EstimateReq
		if !s.decode(w, r, &req) {
			return
		}
		res, err := s.svc.Estimate(r.Context(), req)
		s.reply(w, r, 200, res, err)
	})

	s.handle("GET", "/jobs", false, func(w http.ResponseWriter, r *http.Request) {
		j, err := s.svc.Jobs(r.Context())
		for i := range j {
			j[i].OutputDir = s.relOut(j[i].OutputDir)
		}
		s.reply(w, r, 200, j, err)
	})
	s.handle("POST", "/jobs", false, func(w http.ResponseWriter, r *http.Request) {
		var req service.NewJobReq
		if !s.decode(w, r, &req) {
			return
		}
		id, err := s.svc.NewJob(r.Context(), req)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		w.Header().Set("Location", fmt.Sprintf("%s/jobs/%d", apiPrefix, id))
		writeJSON(w, 201, map[string]int64{"id": id})
	})
	s.handle("GET", "/jobs/{id}", false, func(w http.ResponseWriter, r *http.Request) {
		id, ok := s.pathID(w, r)
		if !ok {
			return
		}
		d, err := s.svc.Job(r.Context(), id)
		if err == nil {
			d.Job.OutputDir = s.relOut(d.Job.OutputDir)
		}
		s.reply(w, r, 200, d, err)
	})
	s.handle("PUT", "/jobs/{id}/export_formats", false, func(w http.ResponseWriter, r *http.Request) {
		id, ok := s.pathID(w, r)
		if !ok {
			return
		}
		var req struct {
			Formats *[]string `json:"export_formats"`
		}
		if !s.decode(w, r, &req) {
			return
		}
		if req.Formats == nil {
			writeErr(w, 400, "invalid_request", "export_formats richiesto (lista vuota = nessuna esportazione automatica)")
			return
		}
		f, err := s.svc.SetJobExportFormats(r.Context(), id, *req.Formats)
		s.reply(w, r, 200, map[string][]string{"export_formats": f}, err)
	})
	s.handle("POST", "/jobs/{id}/export", false, func(w http.ResponseWriter, r *http.Request) {
		id, ok := s.pathID(w, r)
		if !ok {
			return
		}
		var req struct {
			Formats []string `json:"formats"`
		}
		if r.ContentLength != 0 && !s.decode(w, r, &req) {
			return
		}
		files, err := s.svc.ExportJob(r.Context(), id, req.Formats)
		for i := range files {
			files[i] = s.relOut(files[i])
		}
		s.reply(w, r, 200, map[string][]string{"files": files}, err)
	})
	s.handle("PUT", "/jobs/{id}/output_dir", false, func(w http.ResponseWriter, r *http.Request) {
		id, ok := s.pathID(w, r)
		if !ok {
			return
		}
		var req struct {
			OutputDir *string `json:"output_dir"`
		}
		if !s.decode(w, r, &req) {
			return
		}
		if req.OutputDir == nil {
			writeErr(w, 400, "invalid_request", "output_dir richiesto (stringa vuota = predefinita)")
			return
		}
		d, err := s.svc.SetJobOutputDir(r.Context(), id, *req.OutputDir)
		s.reply(w, r, 200, map[string]string{"output_dir": s.relOut(d)}, err)
	})
	s.handle("PATCH", "/jobs/{id}", false, func(w http.ResponseWriter, r *http.Request) {
		id, ok := s.pathID(w, r)
		if !ok {
			return
		}
		var req service.EditJobReq
		if !s.decode(w, r, &req) {
			return
		}
		res, err := s.svc.EditJob(r.Context(), id, req)
		if err == nil {
			res.Job.OutputDir = s.relOut(res.Job.OutputDir)
		}
		s.reply(w, r, 200, res, err)
	})
	s.handle("POST", "/jobs/{id}/duplicate", false, func(w http.ResponseWriter, r *http.Request) {
		id, ok := s.pathID(w, r)
		if !ok {
			return
		}
		var req service.DuplicateJobReq
		if r.ContentLength != 0 && !s.decode(w, r, &req) {
			return
		}
		nid, err := s.svc.DuplicateJob(r.Context(), id, req)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		w.Header().Set("Location", fmt.Sprintf("%s/jobs/%d", apiPrefix, nid))
		writeJSON(w, 201, map[string]int64{"id": nid})
	})
	s.handle("POST", "/jobs/{id}/reset", false, func(w http.ResponseWriter, r *http.Request) {
		id, ok := s.pathID(w, r)
		if !ok {
			return
		}
		s.reply204(w, r, s.svc.ResetJob(r.Context(), id))
	})
	s.handle("GET", "/dirs", false, func(w http.ResponseWriter, r *http.Request) {
		l, err := s.svc.ListDirs(r.Context(), r.URL.Query().Get("path"))
		s.reply(w, r, 200, l, err)
	})
	s.handle("DELETE", "/jobs/{id}", false, func(w http.ResponseWriter, r *http.Request) {
		id, ok := s.pathID(w, r)
		if !ok {
			return
		}
		s.reply204(w, r, s.svc.DeleteJob(r.Context(), id))
	})

	s.handle("GET", "/tasks", false, func(w http.ResponseWriter, r *http.Request) {
		t, err := s.svc.Tasks(r.Context())
		s.reply(w, r, 200, t, err)
	})
	s.handle("POST", "/tasks", false, func(w http.ResponseWriter, r *http.Request) {
		var req service.TaskReq
		if !s.decode(w, r, &req) {
			return
		}
		t, err := s.svc.StartTask(r.Context(), req)
		if err == nil {
			w.Header().Set("Location", apiPrefix+"/tasks/"+t.ID)
		}
		s.reply(w, r, 202, t, err)
	})
	s.handle("GET", "/tasks/{id}", false, func(w http.ResponseWriter, r *http.Request) {
		t, err := s.svc.Task(r.Context(), r.PathValue("id"))
		s.reply(w, r, 200, t, err)
	})
	s.handle("POST", "/tasks/{id}/cancel", false, func(w http.ResponseWriter, r *http.Request) {
		err := s.svc.CancelTask(r.Context(), r.PathValue("id"))
		if err != nil {
			s.fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
	s.handle("GET", "/tasks/{id}/events", false, s.sse)

	s.handle("GET", "/documents", false, func(w http.ResponseWriter, r *http.Request) {
		q, err := parseDocQuery(r)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		p, err := s.svc.Docs(r.Context(), q)
		s.reply(w, r, 200, p, err)
	})
	// il DOI contiene "/": il resto del percorso è l'identificativo
	s.handle("GET", "/documents/{id...}", false, func(w http.ResponseWriter, r *http.Request) {
		d, err := s.svc.Doc(r.Context(), r.PathValue("id"))
		if err == nil {
			for i := range d.Files {
				d.Files[i].Path = "" // i percorsi del server non escono dall'API
			}
		}
		s.reply(w, r, 200, d, err)
	})
	s.handle("GET", "/stats", false, func(w http.ResponseWriter, r *http.Request) {
		job, err := optInt(r, "job")
		if err != nil {
			s.fail(w, r, err)
			return
		}
		st, err := s.svc.Stats(r.Context(), int64(job))
		s.reply(w, r, 200, st, err)
	})
	s.handle("GET", "/export", false, s.export)
	s.handle("GET", "/files/{eid}/{fmt}", false, s.file)
}

// relOut mostra una cartella di output relativa alla radice del server: i
// percorsi assoluti del server non escono dall'API.
func (s *Server) relOut(d string) string {
	if d == "" || s.svc.OutputRoot == "" {
		if d != "" {
			return filepath.Base(d)
		}
		return ""
	}
	root, _ := filepath.Abs(s.svc.OutputRoot)
	if rel, err := filepath.Rel(root, d); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.ToSlash(rel) // "." = la radice stessa (vuoto vorrebbe dire "predefinita")
	}
	return filepath.Base(d)
}

// ---- middleware ----

type ctxKey int

const keyPrincipal ctxKey = 1

type principal struct{ Name, Scope string }

func (s *Server) wrap(method string, public bool, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				if rec == http.ErrAbortHandler {
					panic(rec)
				}
				s.log.Error("panic nel gestore", "path", r.URL.Path, "panic", fmt.Sprint(rec))
				writeErr(w, 500, "internal", "errore interno")
			}
		}()
		hd := w.Header()
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("Cache-Control", "no-store")
		hd.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		hd.Set("Referrer-Policy", "no-referrer")

		if !public {
			p, ok := s.authenticate(r)
			if !ok {
				hd.Set("WWW-Authenticate", `Bearer realm="scopuseye"`)
				writeErr(w, 401, "unauthorized", "token mancante o non valido")
				return
			}
			if method != "GET" && method != "HEAD" && p.Scope != ScopeRW {
				writeErr(w, 403, "forbidden", "il token ha scope di sola lettura")
				return
			}
			r = r.WithContext(context.WithValue(r.Context(), keyPrincipal, p))
		}
		if method != "GET" && method != "HEAD" {
			r.Body = http.MaxBytesReader(w, r.Body, maxJSONBody)
		}
		h(w, r)
	}
}

func (s *Server) authenticate(r *http.Request) (principal, bool) {
	if s.opt.NoAuth {
		return principal{Name: "noauth", Scope: ScopeRW}, true
	}
	a := r.Header.Get("Authorization")
	const pre = "Bearer "
	if len(a) <= len(pre) || !strings.EqualFold(a[:len(pre)], pre) || s.opt.Tokens == nil {
		return principal{}, false
	}
	name, scope, ok := s.opt.Tokens.Verify(strings.TrimSpace(a[len(pre):]))
	return principal{Name: name, Scope: scope}, ok
}

// Handler restituisce l'http.Handler completo (CORS + rotte).
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o := r.Header.Get("Origin"); o != "" && s.originAllowed(o) {
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", o)
			h.Add("Vary", "Origin")
			if r.Method == http.MethodOptions {
				h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
				h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
				h.Set("Access-Control-Max-Age", "600")
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		if r.Method == http.MethodOptions {
			writeErr(w, 405, "method_not_allowed", "metodo non consentito")
			return
		}
		s.mux.ServeHTTP(w, r)
	})
}

func (s *Server) originAllowed(o string) bool {
	for _, a := range s.opt.AllowOrigins {
		if a == o {
			return true
		}
	}
	return false
}

// ---- risposte ----

type errBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	var b errBody
	b.Error.Code, b.Error.Message = code, msg
	writeJSON(w, status, b)
}

func (s *Server) reply(w http.ResponseWriter, r *http.Request, status int, v any, err error) {
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, status, v)
}

func (s *Server) reply204(w http.ResponseWriter, r *http.Request, err error) {
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// fail traduce gli errori applicativi in codici HTTP. I dettagli interni
// (SQL, percorsi) restano nel log: al client va un messaggio generico.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	var inv *service.InvalidError
	var qe *scopus.QuotaError
	var he *scopus.HTTPError
	switch {
	case errors.As(err, &inv):
		writeErr(w, 400, "invalid_request", inv.Msg)
	case errors.Is(err, service.ErrNotFound):
		writeErr(w, 404, "not_found", err.Error())
	case errors.Is(err, service.ErrConflict):
		writeErr(w, 409, "conflict", err.Error())
	case errors.Is(err, service.ErrNoClient):
		writeErr(w, 503, "no_api_key", err.Error())
	case errors.As(err, &qe):
		if d := time.Until(qe.Reset); d > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(int(d.Seconds())+1))
		}
		writeErr(w, 429, "quota_exhausted", qe.Error())
	case errors.As(err, &he) && he.Status == 400:
		// tipicamente una query Scopus non valida: il messaggio di Elsevier
		// serve all'utente per correggerla (non contiene segreti)
		writeErr(w, 400, "invalid_query", "Elsevier: "+elsevierMessage(he))
	case errors.As(err, &he):
		writeErr(w, 502, "upstream_error", fmt.Sprintf("risposta non valida da Elsevier (HTTP %d)", he.Status))
	case errors.Is(err, context.Canceled):
		writeErr(w, 499, "canceled", "richiesta annullata")
	default:
		s.log.Error("errore interno", "method", r.Method, "path", r.URL.Path, "err", err)
		writeErr(w, 500, "internal", "errore interno")
	}
}

// elsevierMessage estrae il testo d'errore dal corpo di Elsevier
// (service-error.status.statusText) o, in mancanza, ne dà un estratto.
func elsevierMessage(he *scopus.HTTPError) string {
	var b struct {
		SE struct {
			Status struct {
				Text string `json:"statusText"`
			} `json:"status"`
		} `json:"service-error"`
	}
	if json.Unmarshal([]byte(he.Body), &b) == nil && b.SE.Status.Text != "" {
		return truncate(b.SE.Status.Text, 300)
	}
	return truncate(strings.TrimSpace(he.Body), 300)
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// decode legge un corpo JSON rigoroso (campi sconosciuti e dati extra rifiutati).
func (s *Server) decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if ct := r.Header.Get("Content-Type"); ct != "" {
		if mt, _, err := mime.ParseMediaType(ct); err != nil || mt != "application/json" {
			writeErr(w, 415, "unsupported_media_type", "Content-Type deve essere application/json")
			return false
		}
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeErr(w, 413, "too_large", "corpo troppo grande")
		} else {
			writeErr(w, 400, "invalid_request", "JSON non valido: "+err.Error())
		}
		return false
	}
	if dec.More() {
		writeErr(w, 400, "invalid_request", "dati dopo il documento JSON")
		return false
	}
	return true
}

func (s *Server) pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 400, "invalid_request", "id non valido")
		return 0, false
	}
	return id, true
}

func optInt(r *http.Request, name string) (int, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, &service.InvalidError{Msg: fmt.Sprintf("parametro %q non valido", name)}
	}
	return n, nil
}

func parseDocQuery(r *http.Request) (store.DocQuery, error) {
	q := store.DocQuery{Text: r.URL.Query().Get("q"), Sort: r.URL.Query().Get("sort"),
		Enriched: r.URL.Query().Get("enriched"), HasPDF: r.URL.Query().Get("pdf")}
	var err error
	var job int
	for _, f := range []struct {
		name string
		dst  *int
	}{{"job", &job}, {"year_from", &q.YearFrom}, {"year_to", &q.YearTo}, {"min_cited", &q.MinCited},
		{"offset", &q.Offset}, {"limit", &q.Limit}} {
		if *f.dst, err = optInt(r, f.name); err != nil {
			return q, err
		}
	}
	q.JobID = int64(job)
	return q, nil
}

// ---- SSE ----

func (s *Server) sse(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, 500, "internal", "streaming non supportato")
		return
	}
	snap, ch, unsub, err := s.svc.Subscribe(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer unsub()
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	send := func(event string, v any) {
		b, _ := json.Marshal(v)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
		fl.Flush()
	}
	send("snapshot", snap)
	if snap.Status != service.TaskRunning {
		return
	}
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
			fmt.Fprint(w, ": keepalive\n\n")
			fl.Flush()
		case ev := <-ch:
			send(ev.Type, ev)
			if ev.Type == "status" && ev.Task.Status != service.TaskRunning {
				return
			}
		}
	}
}

// ---- export e file ----

func (s *Server) export(w http.ResponseWriter, r *http.Request) {
	format := r.URL.Query().Get("format")
	if format == "" {
		format = "jsonl"
	}
	canon := export.Canonical(format)
	if canon == "" {
		writeErr(w, 400, "invalid_request", fmt.Sprintf("formato %q non supportato (%s)", format, strings.Join(export.Formats, "|")))
		return
	}
	ct := export.ContentType(canon)
	job, err := optInt(r, "job")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	refs := r.URL.Query().Get("refs") == "1" || r.URL.Query().Get("refs") == "true"
	ext := export.Ext(canon)
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="scopuseye-export.%s"`, ext))
	cw := &countingWriter{w: w}
	if err := s.svc.Export(r.Context(), cw, canon, int64(job), refs); err != nil {
		if cw.n == 0 && !cw.wrote {
			w.Header().Del("Content-Disposition")
			s.fail(w, r, err)
			return
		}
		// risposta già iniziata: si interrompe la connessione invece di
		// chiudere il flusso normalmente, così il client vede un errore e non
		// scambia un file troncato per un'esportazione completa
		s.log.Error("export interrotto", "err", err)
		panic(http.ErrAbortHandler)
	}
}

type countingWriter struct {
	w     http.ResponseWriter
	n     int64
	wrote bool
}

func (c *countingWriter) Write(p []byte) (int, error) {
	c.wrote = true
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

func (s *Server) file(w http.ResponseWriter, r *http.Request) {
	rc, name, err := s.svc.File(r.Context(), r.PathValue("eid"), r.PathValue("fmt"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer rc.Close()
	ct := "application/pdf"
	if r.PathValue("fmt") == "xml" {
		ct = "application/xml"
	}
	name = filepath.Base(name)
	name = strings.Map(func(c rune) rune {
		if c == '"' || c == '\\' || c < 0x20 {
			return '_'
		}
		return c
	}, name)
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, name))
	if f, ok := rc.(interface{ Stat() (os.FileInfo, error) }); ok {
		if st, err := f.Stat(); err == nil {
			w.Header().Set("Content-Length", strconv.FormatInt(st.Size(), 10))
		}
	}
	if _, err := io.Copy(w, rc); err != nil && r.Context().Err() == nil {
		s.log.Error("invio file interrotto", "err", err)
		panic(http.ErrAbortHandler)
	}
}
