// Package remote implementa service.Backend sopra l'API HTTP di scopuseye:
// TUI e GUI possono così lavorare su un server remoto come in locale.
package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/guidocauli/scopuseye/internal/engine"
	"github.com/guidocauli/scopuseye/internal/scopus"
	"github.com/guidocauli/scopuseye/internal/service"
	"github.com/guidocauli/scopuseye/internal/store"
	"github.com/guidocauli/scopuseye/internal/version"
)

// APIError è un errore restituito dal server.
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("server: %s (HTTP %d, %s)", e.Message, e.Status, e.Code)
}

func (e *APIError) Is(target error) bool {
	return (target == service.ErrNotFound && e.Status == 404) || (target == service.ErrConflict && e.Status == 409) ||
		(target == service.ErrNoClient && e.Status == 503 && e.Code == "no_api_key")
}

type Client struct {
	Base  string // es. http://127.0.0.1:8480
	Token string
	HTTP  *http.Client
}

var _ service.Backend = (*Client)(nil)

// New crea il client. Nessun timeout complessivo: esportazioni e file grandi
// possono richiedere molto; si limitano invece la connessione e l'attesa
// delle intestazioni di risposta.
func New(base, token string) *Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = 5 * time.Minute // ricerche lunghe lato server
	return &Client{Base: strings.TrimRight(base, "/"), Token: token, HTTP: &http.Client{Transport: tr}}
}

func (c *Client) req(ctx context.Context, method, path string, q url.Values, body any) (*http.Response, error) {
	u := c.Base + "/api/v1" + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	r, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return nil, err
	}
	r.Header.Set("Authorization", "Bearer "+c.Token)
	r.Header.Set("User-Agent", version.UserAgent())
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(r)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		return nil, decodeErr(resp)
	}
	return resp, nil
}

func decodeErr(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var eb struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	if json.Unmarshal(b, &eb) != nil || eb.Error.Message == "" {
		return &APIError{Status: resp.StatusCode, Code: "http", Message: strings.TrimSpace(string(b))}
	}
	ae := &APIError{Status: resp.StatusCode, Code: eb.Error.Code, Message: eb.Error.Message}
	if resp.StatusCode == 400 {
		return &service.InvalidError{Msg: ae.Message}
	}
	if resp.StatusCode == 503 && eb.Error.Code == "no_api_key" {
		return fmt.Errorf("%w (sul server)", service.ErrNoClient)
	}
	if resp.StatusCode == 429 && eb.Error.Code == "quota_exhausted" {
		reset := time.Now().Add(time.Hour)
		if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil {
			reset = time.Now().Add(time.Duration(s) * time.Second)
		}
		return &scopus.QuotaError{API: "elsevier", Reset: reset}
	}
	return ae
}

func (c *Client) json(ctx context.Context, method, path string, q url.Values, in, out any) error {
	resp, err := c.req(ctx, method, path, q, in)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil || resp.StatusCode == http.StatusNoContent {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (c *Client) Version(ctx context.Context) (v service.VersionInfo, err error) {
	err = c.json(ctx, "GET", "/version", nil, nil, &v)
	return
}

func (c *Client) Quota(ctx context.Context) (q []service.QuotaInfo, err error) {
	err = c.json(ctx, "GET", "/quota", nil, nil, &q)
	return
}

func (c *Client) ForgetQuota(ctx context.Context) error {
	return c.json(ctx, "POST", "/quota/forget", nil, nil, nil)
}

func (c *Client) Search(ctx context.Context, r service.SearchReq) (*service.SearchResult, error) {
	var out service.SearchResult
	if err := c.json(ctx, "POST", "/search", nil, r, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) Estimate(ctx context.Context, r service.EstimateReq) (*engine.Estimate, error) {
	var out engine.Estimate
	if err := c.json(ctx, "POST", "/estimate", nil, r, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) Jobs(ctx context.Context) (j []store.Job, err error) {
	err = c.json(ctx, "GET", "/jobs", nil, nil, &j)
	return
}

func (c *Client) Job(ctx context.Context, id int64) (*service.JobDetail, error) {
	var out service.JobDetail
	if err := c.json(ctx, "GET", "/jobs/"+strconv.FormatInt(id, 10), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) NewJob(ctx context.Context, r service.NewJobReq) (int64, error) {
	var out struct {
		ID int64 `json:"id"`
	}
	err := c.json(ctx, "POST", "/jobs", nil, r, &out)
	return out.ID, err
}

func (c *Client) EditJob(ctx context.Context, id int64, r service.EditJobReq) (*service.EditJobResult, error) {
	var out service.EditJobResult
	if err := c.json(ctx, "PATCH", "/jobs/"+strconv.FormatInt(id, 10), nil, r, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DuplicateJob(ctx context.Context, id int64, r service.DuplicateJobReq) (int64, error) {
	var out struct {
		ID int64 `json:"id"`
	}
	err := c.json(ctx, "POST", "/jobs/"+strconv.FormatInt(id, 10)+"/duplicate", nil, r, &out)
	return out.ID, err
}

func (c *Client) ResetJob(ctx context.Context, id int64) error {
	return c.json(ctx, "POST", "/jobs/"+strconv.FormatInt(id, 10)+"/reset", nil, nil, nil)
}

func (c *Client) ListDirs(ctx context.Context, path string) (*service.DirList, error) {
	var out service.DirList
	q := url.Values{}
	if path != "" {
		q.Set("path", path)
	}
	if err := c.json(ctx, "GET", "/dirs", q, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DeleteJob(ctx context.Context, id int64) error {
	return c.json(ctx, "DELETE", "/jobs/"+strconv.FormatInt(id, 10), nil, nil, nil)
}

func (c *Client) SetJobOutputDir(ctx context.Context, id int64, dir string) (string, error) {
	var out struct {
		OutputDir string `json:"output_dir"`
	}
	err := c.json(ctx, "PUT", "/jobs/"+strconv.FormatInt(id, 10)+"/output_dir", nil, map[string]string{"output_dir": dir}, &out)
	return out.OutputDir, err
}

func (c *Client) SetJobExportFormats(ctx context.Context, id int64, formats []string) ([]string, error) {
	if formats == nil {
		formats = []string{}
	}
	var out struct {
		Formats []string `json:"export_formats"`
	}
	err := c.json(ctx, "PUT", "/jobs/"+strconv.FormatInt(id, 10)+"/export_formats", nil, map[string][]string{"export_formats": formats}, &out)
	return out.Formats, err
}

func (c *Client) ExportJob(ctx context.Context, id int64, formats []string) ([]string, error) {
	var out struct {
		Files []string `json:"files"`
	}
	err := c.json(ctx, "POST", "/jobs/"+strconv.FormatInt(id, 10)+"/export", nil, map[string][]string{"formats": formats}, &out)
	return out.Files, err
}

func (c *Client) StartTask(ctx context.Context, r service.TaskReq) (*service.TaskInfo, error) {
	var out service.TaskInfo
	if err := c.json(ctx, "POST", "/tasks", nil, r, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) Tasks(ctx context.Context) (t []service.TaskInfo, err error) {
	err = c.json(ctx, "GET", "/tasks", nil, nil, &t)
	return
}

func (c *Client) Task(ctx context.Context, id string) (*service.TaskInfo, error) {
	var out service.TaskInfo
	if err := c.json(ctx, "GET", "/tasks/"+url.PathEscape(id), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) CancelTask(ctx context.Context, id string) error {
	return c.json(ctx, "POST", "/tasks/"+url.PathEscape(id)+"/cancel", nil, nil, nil)
}

func (c *Client) Docs(ctx context.Context, q store.DocQuery) (*service.DocPage, error) {
	v := url.Values{}
	set := func(k string, n int) {
		if n > 0 {
			v.Set(k, strconv.Itoa(n))
		}
	}
	set("job", int(q.JobID))
	set("year_from", q.YearFrom)
	set("year_to", q.YearTo)
	set("min_cited", q.MinCited)
	set("offset", q.Offset)
	set("limit", q.Limit)
	for k, s := range map[string]string{"q": q.Text, "enriched": q.Enriched, "pdf": q.HasPDF, "sort": q.Sort} {
		if s != "" {
			v.Set(k, s)
		}
	}
	var out service.DocPage
	if err := c.json(ctx, "GET", "/documents", v, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) Doc(ctx context.Context, id string) (*service.DocDetail, error) {
	var out service.DocDetail
	if err := c.json(ctx, "GET", "/documents/"+scopus.EscapeDOI(id), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) Stats(ctx context.Context, jobID int64) (*service.StatsInfo, error) {
	v := url.Values{}
	if jobID > 0 {
		v.Set("job", strconv.FormatInt(jobID, 10))
	}
	var out service.StatsInfo
	if err := c.json(ctx, "GET", "/stats", v, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) Export(ctx context.Context, w io.Writer, format string, jobID int64, refs bool) error {
	v := url.Values{"format": {format}}
	if jobID > 0 {
		v.Set("job", strconv.FormatInt(jobID, 10))
	}
	if refs {
		v.Set("refs", "1")
	}
	resp, err := c.req(ctx, "GET", "/export", v, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, err = io.Copy(w, resp.Body)
	return err
}

func (c *Client) File(ctx context.Context, eid, format string) (io.ReadCloser, string, error) {
	resp, err := c.req(ctx, "GET", "/files/"+url.PathEscape(eid)+"/"+url.PathEscape(format), nil, nil)
	if err != nil {
		return nil, "", err
	}
	name := eid + "." + format
	if _, p, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition")); err == nil && p["filename"] != "" {
		name = p["filename"]
	}
	return resp.Body, name, nil
}
