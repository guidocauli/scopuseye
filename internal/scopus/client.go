// Package scopus è il provider per le API Elsevier (Scopus Search e
// Abstract Retrieval): autenticazione, rate limit, quote, retry.
package scopus

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/guidocauli/scopuseye/internal/version"
)

// Nomi delle API ai fini delle quote (ogni API ha una quota propria).
const (
	APISearch   = "scopus_search"
	APIAbstract = "scopus_abstract"
)

// QuotaState è l'ultimo stato noto di una quota.
type QuotaState struct {
	API       string
	Limit     int
	Remaining int
	Reset     time.Time
	Updated   time.Time
}

// QuotaStore persiste lo stato delle quote tra le esecuzioni.
type QuotaStore interface {
	LoadQuota(api string) (QuotaState, bool)
	SaveQuota(QuotaState)
}

// QuotaError: quota settimanale esaurita; il lavoro va sospeso fino a Reset.
type QuotaError struct {
	API   string
	Reset time.Time
}

func (e *QuotaError) Error() string {
	return fmt.Sprintf("quota esaurita per %s, reset previsto %s", e.API, e.Reset.Local().Format("Mon 02 Jan 15:04"))
}

// HTTPError: risposta non gestita dall'API.
type HTTPError struct {
	Status int
	Body   string
	Hint   string
}

func (e *HTTPError) Error() string {
	b := strings.TrimSpace(e.Body)
	if len(b) > 300 {
		b = b[:300] + "…"
	}
	s := fmt.Sprintf("HTTP %d: %s", e.Status, b)
	if e.Hint != "" {
		s += " (" + e.Hint + ")"
	}
	return s
}

var ErrNotFound = errors.New("risorsa non trovata")

type Client struct {
	BaseURL   string
	APIKey    string
	InstToken string
	HTTP      *http.Client
	Quotas    QuotaStore // opzionale
	// MaxRetries per errori transitori (429 senza quota esaurita, 5xx, rete).
	MaxRetries int
	// BackoffBase è il primo intervallo di backoff (default 1s).
	BackoffBase time.Duration

	mu       sync.Mutex
	interval time.Duration
	next     time.Time
	mem      map[string]QuotaState
}

// New crea un client con limite di rps richieste al secondo.
func New(baseURL, apiKey, instToken string, rps float64) *Client {
	if rps <= 0 {
		rps = 8
	}
	return &Client{
		BaseURL:     strings.TrimRight(baseURL, "/"),
		APIKey:      apiKey,
		InstToken:   instToken,
		HTTP:        &http.Client{Timeout: 60 * time.Second, CheckRedirect: StripCredsOnRedirect},
		MaxRetries:  5,
		BackoffBase: time.Second,
		interval:    time.Duration(float64(time.Second) / rps),
		mem:         map[string]QuotaState{},
	}
}

// StripCredsOnRedirect segue al massimo 10 redirect e toglie API key e
// insttoken quando il redirect cambia host o schema (es. PDF servito da una
// CDN): net/http rimuove da solo Authorization e Cookie, non le intestazioni
// personalizzate come X-ELS-APIKey. Un passaggio da https a http è rifiutato.
func StripCredsOnRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("troppi redirect")
	}
	first := via[0].URL
	if first.Scheme == "https" && req.URL.Scheme != "https" {
		return fmt.Errorf("redirect da https a %s rifiutato", req.URL.Scheme)
	}
	if req.URL.Host != first.Host || req.URL.Scheme != first.Scheme {
		req.Header.Del("X-ELS-APIKey")
		req.Header.Del("X-ELS-Insttoken")
	}
	return nil
}

// wait applica il rate limit (spaziatura minima tra richieste).
func (c *Client) wait(ctx context.Context) error {
	c.mu.Lock()
	now := time.Now()
	at := c.next
	if at.Before(now) {
		at = now
	}
	c.next = at.Add(c.interval)
	c.mu.Unlock()
	if d := time.Until(at); d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
	return ctx.Err()
}

func (c *Client) quota(api string) (QuotaState, bool) {
	c.mu.Lock()
	q, ok := c.mem[api]
	c.mu.Unlock()
	if ok {
		return q, true
	}
	if c.Quotas != nil {
		if q, ok := c.Quotas.LoadQuota(api); ok {
			c.mu.Lock()
			c.mem[api] = q
			c.mu.Unlock()
			return q, true
		}
	}
	return QuotaState{}, false
}

func (c *Client) setQuota(q QuotaState) {
	c.mu.Lock()
	c.mem[q.API] = q
	c.mu.Unlock()
	if c.Quotas != nil {
		c.Quotas.SaveQuota(q)
	}
}

// ForgetQuota dimentica lo stato delle quote in memoria.
func (c *Client) ForgetQuota() {
	c.mu.Lock()
	c.mem = map[string]QuotaState{}
	c.mu.Unlock()
}

// QuotaState espone l'ultimo stato noto della quota di un'API.
func (c *Client) QuotaState(api string) (QuotaState, bool) { return c.quota(api) }

func (c *Client) updateFromHeaders(api string, h http.Header) (QuotaState, bool) {
	lim, e1 := strconv.Atoi(h.Get("X-RateLimit-Limit"))
	rem, e2 := strconv.Atoi(h.Get("X-RateLimit-Remaining"))
	if e1 != nil || e2 != nil {
		return QuotaState{}, false
	}
	q := QuotaState{API: api, Limit: lim, Remaining: rem, Updated: time.Now()}
	if r, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); err == nil && r > 0 {
		q.Reset = time.Unix(r, 0)
	}
	c.setQuota(q)
	return q, true
}

// get esegue una GET autenticata con rate limit, controllo quota e retry.
func (c *Client) get(ctx context.Context, api, path string, params url.Values) ([]byte, error) {
	return c.do(ctx, api, path, params, "application/json")
}

// MaxBody è la dimensione massima accettata per una risposta (default 256 MiB).
const MaxBody = 256 << 20

// do è get con Accept configurabile: il corpo (fino a MaxBody) in memoria.
func (c *Client) do(ctx context.Context, api, path string, params url.Values, accept string) ([]byte, error) {
	var buf bytes.Buffer
	err := c.doStream(ctx, api, path, params, accept, func(r io.Reader) error {
		buf.Reset() // nuovo tentativo: si riparte da zero
		_, err := buf.ReadFrom(r)
		return err
	})
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// readTracker conta i byte letti e ricorda gli errori di lettura (rete), per
// distinguerli da quelli di chi consuma il flusso (es. disco pieno).
type readTracker struct {
	r   io.Reader
	n   int64
	err error
}

func (t *readTracker) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	t.n += int64(n)
	if err != nil && err != io.EOF {
		t.err = err
	}
	return n, err
}

// ErrTooLarge: risposta oltre MaxBody.
var ErrTooLarge = fmt.Errorf("risposta oltre %d MiB: scartata", MaxBody>>20)

// doStream esegue una GET autenticata (rate limit, quota, retry) e passa il
// corpo di una risposta 200 a sink, senza tenerlo in memoria. sink può essere
// chiamata più volte (un tentativo per volta): deve ripartire da zero. Un
// errore di lettura dalla rete viene ritentato; un errore di sink no.
func (c *Client) doStream(ctx context.Context, api, path string, params url.Values, accept string, sink func(io.Reader) error) error {
	u := c.BaseURL + path
	if len(params) > 0 {
		u += "?" + params.Encode()
	}
	var lastErr error
	for attempt := 0; attempt <= c.MaxRetries; attempt++ {
		if q, ok := c.quota(api); ok && q.Remaining <= 0 && q.Reset.After(time.Now()) {
			return &QuotaError{API: api, Reset: q.Reset}
		}
		if err := c.wait(ctx); err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return err
		}
		req.Header.Set("X-ELS-APIKey", c.APIKey)
		if c.InstToken != "" {
			req.Header.Set("X-ELS-Insttoken", c.InstToken)
		}
		req.Header.Set("Accept", accept)
		req.Header.Set("User-Agent", version.UserAgent())

		resp, err := c.HTTP.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			lastErr = err
			if err := c.sleep(ctx, c.backoff(attempt, "")); err != nil {
				return err
			}
			continue
		}
		q, haveQ := c.updateFromHeaders(api, resp.Header)
		if resp.StatusCode == http.StatusOK {
			if resp.ContentLength > MaxBody {
				resp.Body.Close()
				return ErrTooLarge
			}
			tr := &readTracker{r: io.LimitReader(resp.Body, MaxBody+1)}
			serr := sink(tr)
			resp.Body.Close()
			switch {
			case tr.n > MaxBody:
				return ErrTooLarge
			case serr == nil:
				return nil
			case tr.err != nil: // interruzione di rete a metà: nuovo tentativo
				if ctx.Err() != nil {
					return ctx.Err()
				}
				lastErr = tr.err
				if err := c.sleep(ctx, c.backoff(attempt, "")); err != nil {
					return err
				}
				continue
			default:
				return serr
			}
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		switch {
		case resp.StatusCode == http.StatusTooManyRequests:
			status := resp.Header.Get("X-ELS-Status")
			exhausted := strings.Contains(strings.ToUpper(status), "QUOTA") || (haveQ && q.Remaining <= 0)
			if exhausted {
				reset := q.Reset
				if !haveQ || reset.IsZero() {
					if r, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil && r > 0 {
						reset = time.Unix(r, 0)
					} else {
						reset = time.Now().Add(time.Hour)
					}
				}
				c.setQuota(QuotaState{API: api, Limit: q.Limit, Remaining: 0, Reset: reset, Updated: time.Now()})
				return &QuotaError{API: api, Reset: reset}
			}
			lastErr = &HTTPError{Status: 429, Body: string(body), Hint: "throttling"}
			if err := c.sleep(ctx, c.backoff(attempt, resp.Header.Get("Retry-After"))); err != nil {
				return err
			}
		case resp.StatusCode >= 500:
			lastErr = &HTTPError{Status: resp.StatusCode, Body: string(body)}
			if err := c.sleep(ctx, c.backoff(attempt, resp.Header.Get("Retry-After"))); err != nil {
				return err
			}
		case resp.StatusCode == http.StatusNotFound:
			return ErrNotFound
		case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
			return &HTTPError{Status: resp.StatusCode, Body: string(body),
				Hint: "verifica API key; fuori dalla rete istituzionale serve l'insttoken o la VPN; l'API potrebbe non essere inclusa nell'abbonamento"}
		default:
			return &HTTPError{Status: resp.StatusCode, Body: string(body)}
		}
	}
	if lastErr == nil {
		lastErr = errors.New("troppi tentativi")
	}
	return fmt.Errorf("dopo %d tentativi: %w", c.MaxRetries+1, lastErr)
}

func (c *Client) backoff(attempt int, retryAfter string) time.Duration {
	if s, err := strconv.Atoi(strings.TrimSpace(retryAfter)); err == nil && s > 0 && s < 300 {
		return time.Duration(s) * time.Second
	}
	base := c.BackoffBase
	if base <= 0 {
		base = time.Second
	}
	d := base << uint(attempt)
	if d > 60*time.Second {
		d = 60 * time.Second
	}
	return d
}

func (c *Client) sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
