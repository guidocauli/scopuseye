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
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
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

	mu   sync.Mutex
	next map[string]time.Time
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

func (c *Client) get(ctx context.Context, u string, accept string, limit int64) ([]byte, http.Header, error) {
	pu, err := url.Parse(u)
	if err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Host == "" {
		return nil, nil, fmt.Errorf("URL non valido: %q", u)
	}
	var last error
	for attempt := 0; attempt < 4; attempt++ {
		if err := c.pace(ctx, pu.Host); err != nil {
			return nil, nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, nil, err
		}
		req.Header.Set("User-Agent", version.UserAgent())
		req.Header.Set("Accept", accept)
		resp, err := c.HTTP.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, nil, ctx.Err()
			}
			last = err
			if err := sleep(ctx, c.backoff(attempt, "")); err != nil {
				return nil, nil, err
			}
			continue
		}
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		resp.Body.Close()
		switch {
		case resp.StatusCode == http.StatusOK:
			if rerr != nil {
				last = rerr
				continue
			}
			if int64(len(body)) > limit {
				return nil, nil, fmt.Errorf("risposta oltre %d MiB", limit>>20)
			}
			return body, resp.Header, nil
		case resp.StatusCode == http.StatusNotFound:
			return nil, nil, ErrNotFound
		case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
			last = fmt.Errorf("HTTP %d da %s", resp.StatusCode, pu.Host)
			if err := sleep(ctx, c.backoff(attempt, resp.Header.Get("Retry-After"))); err != nil {
				return nil, nil, err
			}
		default:
			return nil, nil, fmt.Errorf("HTTP %d da %s", resp.StatusCode, pu.Host)
		}
	}
	return nil, nil, fmt.Errorf("dopo 4 tentativi: %w", last)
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
		return false, nil, errors.New("Unpaywall richiede un'email di contatto (unpaywall_email nel profilo)")
	}
	u := c.BaseURL + "/" + escapeDOI(doi) + "?email=" + url.QueryEscape(c.Email)
	body, _, err := c.get(ctx, u, "application/json", 4<<20)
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

// DownloadPDF scarica un PDF verificandone la firma.
func (c *Client) DownloadPDF(ctx context.Context, u string) ([]byte, error) {
	b, _, err := c.get(ctx, u, "application/pdf,*/*;q=0.5", MaxPDF)
	if err != nil {
		return nil, err
	}
	if !IsPDF(b) {
		return nil, ErrNotPDF
	}
	return b, nil
}
