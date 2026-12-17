// Package oa: ricerca di versioni open access via Unpaywall e download
// sicuro di PDF (verifica del formato, limite di dimensione, cortesia per host).
package oa

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/guidocauli/scopuseye/internal/version"
)

const DefaultBaseURL = "https://api.unpaywall.org/v2"

// MaxPDF è la dimensione massima di un PDF scaricato.
const MaxPDF = 200 << 20

var (
	ErrNotFound = errors.New("DOI sconosciuto a Unpaywall")
	ErrNotPDF   = errors.New("il contenuto non è un PDF")
)

type Location struct {
	PDFURL   string
	URL      string
	License  string
	HostType string
	Version  string
}

type Client struct {
	BaseURL string
	Email   string // richiesta da Unpaywall: identifica chi interroga
	HTTP    *http.Client
	// HostGap: intervallo minimo tra due richieste allo stesso host (cortesia).
	HostGap time.Duration
	// BackoffBase per i retry su 429/5xx.
	BackoffBase time.Duration
	// AllowPrivate consente di scaricare PDF da indirizzi privati, loopback o
	// link-local. Di norma è falso: gli URL dei PDF vengono da Unpaywall (dati
	// di terzi) e un server scopuseye non deve diventare un tramite verso la
	// rete interna. Serve solo con il simulatore locale.
	AllowPrivate bool

	mu      sync.Mutex
	next    map[string]time.Time
	pdfOnce sync.Once
	pdfHTTP *http.Client
}

// ErrPrivateHost: URL di un PDF che punta a un indirizzo non pubblico.
var ErrPrivateHost = errors.New("indirizzo non pubblico: download rifiutato")

var cgnat = &net.IPNet{IP: net.IP{100, 64, 0, 0}, Mask: net.CIDRMask(10, 32)}

func publicIP(ip net.IP) bool {
	return ip != nil && !ip.IsLoopback() && !ip.IsPrivate() && !ip.IsLinkLocalUnicast() &&
		!ip.IsLinkLocalMulticast() && !ip.IsInterfaceLocalMulticast() && !ip.IsMulticast() &&
		!ip.IsUnspecified() && !cgnat.Contains(ip)
}

// checkHost risolve host e rifiuta indirizzi non pubblici.
func (c *Client) checkHost(ctx context.Context, host string) error {
	if c.AllowPrivate {
		return nil
	}
	h := host
	if hh, _, err := net.SplitHostPort(host); err == nil {
		h = hh
	}
	if ip := net.ParseIP(strings.Trim(h, "[]")); ip != nil {
		if !publicIP(ip) {
			return fmt.Errorf("%w (%s)", ErrPrivateHost, h)
		}
		return nil
	}
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, h)
	if err != nil {
		return err
	}
	for _, a := range addrs {
		if !publicIP(a.IP) {
			return fmt.Errorf("%w (%s -> %s)", ErrPrivateHost, h, a.IP)
		}
	}
	return nil
}

// pdfClient è il client dei download: controlla ogni redirect e, quando la
// connessione è diretta, anche l'indirizzo effettivamente contattato.
func (c *Client) pdfClient() *http.Client {
	c.pdfOnce.Do(func() {
		if c.AllowPrivate {
			c.pdfHTTP = c.HTTP
			return
		}
		d := &net.Dialer{Timeout: 30 * time.Second, Control: func(network, address string, _ syscall.RawConn) error {
			h, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if ip := net.ParseIP(h); ip != nil && !publicIP(ip) {
				return fmt.Errorf("%w (%s)", ErrPrivateHost, h)
			}
			return nil
		}}
		tr := http.DefaultTransport.(*http.Transport).Clone()
		// Con un proxy (HTTPS_PROXY/HTTP_PROXY) la connessione va al proxy, che
		// può stare in rete interna: per quell'indirizzo il controllo all'atto
		// della connessione non si applica (resta quello sul nome, prima).
		proxies := map[string]bool{}
		for _, probe := range []string{"https://example.org/", "http://example.org/"} {
			r, _ := http.NewRequest(http.MethodGet, probe, nil)
			if u, err := http.ProxyFromEnvironment(r); err == nil && u != nil {
				port := u.Port()
				if port == "" {
					port = map[string]string{"https": "443", "socks5": "1080"}[u.Scheme]
					if port == "" {
						port = "80"
					}
				}
				proxies[net.JoinHostPort(u.Hostname(), port)] = true
			}
		}
		plain := &net.Dialer{Timeout: 30 * time.Second}
		tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			if proxies[addr] {
				return plain.DialContext(ctx, network, addr)
			}
			return d.DialContext(ctx, network, addr)
		}
		timeout := 120 * time.Second
		if c.HTTP != nil && c.HTTP.Timeout > 0 {
			timeout = c.HTTP.Timeout
		}
		c.pdfHTTP = &http.Client{Timeout: timeout, Transport: tr,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 10 {
					return errors.New("troppi redirect")
				}
				if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
					return fmt.Errorf("redirect verso schema %q rifiutato", req.URL.Scheme)
				}
				return c.checkHost(req.Context(), req.URL.Host)
			}}
	})
	return c.pdfHTTP
}

func New(baseURL, email string) *Client {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"), Email: email,
		HTTP:    &http.Client{Timeout: 120 * time.Second},
		HostGap: 300 * time.Millisecond, BackoffBase: 2 * time.Second,
		next: map[string]time.Time{},
	}
}

// pace serializza le richieste allo stesso host con HostGap di distanza.
func (c *Client) pace(ctx context.Context, host string) error {
	c.mu.Lock()
	at := c.next[host]
	if now := time.Now(); at.Before(now) {
		at = now
	}
	c.next[host] = at.Add(c.HostGap)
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

func (c *Client) get(ctx context.Context, hc *http.Client, u string, accept string, limit int64) ([]byte, http.Header, error) {
	var buf bytes.Buffer
	h, err := c.getStream(ctx, hc, u, accept, limit, func(r io.Reader) error {
		buf.Reset()
		_, err := buf.ReadFrom(r)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return buf.Bytes(), h, nil
}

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

// getStream scarica u passando il corpo di una risposta 200 a sink (che può
// essere chiamata più volte, una per tentativo, e deve ripartire da zero).
func (c *Client) getStream(ctx context.Context, hc *http.Client, u string, accept string, limit int64, sink func(io.Reader) error) (http.Header, error) {
	pu, err := url.Parse(u)
	if err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Host == "" {
		return nil, fmt.Errorf("URL non valido: %q", u)
	}
	if hc != c.HTTP {
		if err := c.checkHost(ctx, pu.Host); err != nil {
			return nil, err
		}
	}
	tooBig := fmt.Errorf("risposta oltre %d MiB", limit>>20)
	var last error
	for attempt := 0; attempt < 4; attempt++ {
		if err := c.pace(ctx, pu.Host); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", version.UserAgent())
		req.Header.Set("Accept", accept)
		resp, err := hc.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if errors.Is(err, ErrPrivateHost) {
				return nil, err
			}
			last = err
			if err := sleep(ctx, c.backoff(attempt, "")); err != nil {
				return nil, err
			}
			continue
		}
		if resp.StatusCode == http.StatusOK {
			if resp.ContentLength > limit {
				resp.Body.Close()
				return nil, tooBig
			}
			tr := &readTracker{r: io.LimitReader(resp.Body, limit+1)}
			serr := sink(tr)
			resp.Body.Close()
			switch {
			case tr.n > limit:
				return nil, tooBig
			case serr == nil:
				return resp.Header, nil
			case tr.err != nil:
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				last = tr.err
				if err := sleep(ctx, c.backoff(attempt, "")); err != nil {
					return nil, err
				}
				continue
			default:
				return nil, serr
			}
		}
		io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		switch {
		case resp.StatusCode == http.StatusNotFound:
			return nil, ErrNotFound
		case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
			last = fmt.Errorf("HTTP %d da %s", resp.StatusCode, pu.Host)
			if err := sleep(ctx, c.backoff(attempt, resp.Header.Get("Retry-After"))); err != nil {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("HTTP %d da %s", resp.StatusCode, pu.Host)
		}
	}
	return nil, fmt.Errorf("dopo 4 tentativi: %w", last)
}

func (c *Client) backoff(attempt int, retryAfter string) time.Duration {
	if s, err := strconv.Atoi(strings.TrimSpace(retryAfter)); err == nil && s > 0 && s < 120 {
		return time.Duration(s) * time.Second
	}
	b := c.BackoffBase
	if b <= 0 {
		b = time.Second
	}
	return b << uint(attempt)
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

type uwLoc struct {
	URLForPDF string `json:"url_for_pdf"`
	URL       string `json:"url"`
	License   string `json:"license"`
	HostType  string `json:"host_type"`
	Version   string `json:"version"`
}

// Lookup interroga Unpaywall e restituisce le posizioni con un PDF diretto
// (la migliore per prima).
func (c *Client) Lookup(ctx context.Context, doi string) (bool, []Location, error) {
	if c.Email == "" {
		return false, nil, errors.New("unpaywall richiede un'email di contatto (unpaywall_email nel profilo)")
	}
	u := c.BaseURL + "/" + escapeDOI(doi) + "?email=" + url.QueryEscape(c.Email)
	body, _, err := c.get(ctx, c.HTTP, u, "application/json", 4<<20)
	if err != nil {
		return false, nil, err
	}
	var r struct {
		IsOA      bool    `json:"is_oa"`
		Best      *uwLoc  `json:"best_oa_location"`
		Locations []uwLoc `json:"oa_locations"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return false, nil, fmt.Errorf("risposta Unpaywall non valida: %w", err)
	}
	var out []Location
	seen := map[string]bool{}
	add := func(l *uwLoc) {
		if l == nil || l.URLForPDF == "" || seen[l.URLForPDF] {
			return
		}
		seen[l.URLForPDF] = true
		out = append(out, Location{PDFURL: l.URLForPDF, URL: l.URL, License: l.License, HostType: l.HostType, Version: l.Version})
	}
	add(r.Best)
	for i := range r.Locations {
		add(&r.Locations[i])
	}
	return r.IsOA, out, nil
}

func escapeDOI(doi string) string {
	parts := strings.Split(doi, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}

// IsPDF verifica la firma %PDF- nei primi 1024 byte.
func IsPDF(b []byte) bool {
	n := len(b)
	if n > 1024 {
		n = 1024
	}
	return bytes.Contains(b[:n], []byte("%PDF-"))
}

// DownloadPDFTo scarica un PDF in streaming verso sink (vedi getStream); la
// verifica del formato spetta a chi scrive.
func (c *Client) DownloadPDFTo(ctx context.Context, u string, sink func(io.Reader) error) error {
	_, err := c.getStream(ctx, c.pdfClient(), u, "application/pdf,*/*;q=0.5", MaxPDF, sink)
	return err
}

// DownloadPDF scarica un PDF verificandone la firma.
func (c *Client) DownloadPDF(ctx context.Context, u string) ([]byte, error) {
	b, _, err := c.get(ctx, c.pdfClient(), u, "application/pdf,*/*;q=0.5", MaxPDF)
	if err != nil {
		return nil, err
	}
	if !IsPDF(b) {
		return nil, ErrNotPDF
	}
	return b, nil
}
