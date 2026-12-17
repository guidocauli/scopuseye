// Package mockscopus simula Scopus Search/Abstract Retrieval per test e demo locali.
package mockscopus

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Mock simula Scopus Search (cursore, limiti pagina, quota) e Abstract Retrieval.
type Mock struct {
	Errorf func(format string, args ...any)
	srv    *httptest.Server
	URL    string
	Mu     sync.Mutex

	N            int // documenti totali (anni 2020..2023 a rotazione)
	SearchCalls  int
	AbsCalls     int
	SearchLimit  int // 0 = illimitata; oltre questo valore: 429 QUOTA
	AbsLimit     int
	ResetIn      time.Duration
	Transient    int // quante prime richieste search rispondono 429 "throttling"
	OnSearch     func(n int)
	LastHeaders  http.Header
	Forbidden    bool
	ArticleLimit int // quota Article Retrieval (0 = illimitata)
	ArticleCalls int
	UnpayCalls   int
	HTMLAsPDF    bool // l'Article API risponde HTML invece del PDF (solo abstract)
	// AbsFail: EID per cui Abstract Retrieval risponde sempre 500;
	// AbsBroken: EID per cui risponde 200 con JSON non valido.
	AbsFail   map[string]bool
	AbsBroken map[string]bool
}

// New avvia un server finto con n documenti (anni 2020..2023 a rotazione).
func New(n int) *Mock {
	m := &Mock{N: n, ResetIn: time.Hour, Errorf: func(string, ...any) {}}
	m.srv = httptest.NewServer(http.HandlerFunc(m.handle))
	m.URL = m.srv.URL
	return m
}

func (m *Mock) Close() { m.srv.Close() }

// DOI del documento i: gli indici pari sono Elsevier (10.1016), i dispari no.
func DOI(i int) string {
	if i%2 == 0 {
		return fmt.Sprintf("10.1016/t%d", i)
	}
	return fmt.Sprintf("10.1000/t%d", i)
}

func (m *Mock) year(i int) int { return 2020 + i%4 }

func (m *Mock) quotaHeaders(w http.ResponseWriter, lim, used int) bool {
	if lim == 0 {
		return false
	}
	rem := lim - used
	if rem < 0 {
		rem = 0
	}
	w.Header().Set("X-RateLimit-Limit", strconv.Itoa(lim))
	w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(rem))
	w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(m.ResetIn).Unix(), 10))
	return used > lim
}

var yearRe = regexp.MustCompile(`PUBYEAR IS (\d{4})`)

// ServeHTTP permette di usare il mock come http.Handler standalone.
func (m *Mock) ServeHTTP(w http.ResponseWriter, r *http.Request) { m.handle(w, r) }

func (m *Mock) handle(w http.ResponseWriter, r *http.Request) {
	m.Mu.Lock()
	m.LastHeaders = r.Header.Clone()
	if m.Forbidden {
		m.Mu.Unlock()
		http.Error(w, `{"error":"Forbidden"}`, http.StatusForbidden)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/content/search/scopus") {
		m.SearchCalls++
		n := m.SearchCalls
		over := m.quotaHeaders(w, m.SearchLimit, n)
		if m.Transient > 0 && n <= m.Transient {
			m.Mu.Unlock()
			w.WriteHeader(429)
			return
		}
		cb := m.OnSearch
		m.Mu.Unlock()
		if over {
			w.Header().Set("X-ELS-Status", "QUOTA_EXCEEDED - Quota Exceeded")
			w.WriteHeader(429)
			return
		}
		if cb != nil {
			cb(n)
		}
		m.search(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/content/article/doi/") {
		m.ArticleCalls++
		over := m.quotaHeaders(w, m.ArticleLimit, m.ArticleCalls)
		m.Mu.Unlock()
		if over {
			w.Header().Set("X-ELS-Status", "QUOTA_EXCEEDED - Quota Exceeded")
			w.WriteHeader(429)
			return
		}
		m.article(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/unpaywall/v2/") {
		m.UnpayCalls++
		m.Mu.Unlock()
		m.unpaywall(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/oa/") {
		m.Mu.Unlock()
		m.oaFile(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/content/abstract/") {
		m.AbsCalls++
		over := m.quotaHeaders(w, m.AbsLimit, m.AbsCalls)
		m.Mu.Unlock()
		if over {
			w.Header().Set("X-ELS-Status", "QUOTA_EXCEEDED - Quota Exceeded")
			w.WriteHeader(429)
			return
		}
		m.abstract(w, r)
		return
	}
	m.Mu.Unlock()
	http.NotFound(w, r)
}

func (m *Mock) matching(q string) []int {
	var idx []int
	yr := yearRe.FindStringSubmatch(q)
	for i := 0; i < m.N; i++ {
		if yr == nil || strconv.Itoa(m.year(i)) == yr[1] {
			idx = append(idx, i)
		}
	}
	return idx
}

func (m *Mock) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	count, _ := strconv.Atoi(q.Get("count"))
	max := 200
	if q.Get("view") == "COMPLETE" {
		max = 25
	}
	if count <= 0 || count > max {
		m.Errorf("count=%d oltre il massimo %d per la vista %s", count, max, q.Get("view"))
		count = max
	}
	if q.Get("cursor") == "" {
		http.Error(w, "cursor mancante", 400)
		return
	}
	if strings.Contains(q.Get("query"), "ERRORE(") { // query non valida, come la segnala Elsevier
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"service-error":{"status":{"statusCode":"INVALID_INPUT","statusText":"Error translating query"}}}`))
		return
	}
	off := 0
	if c := q.Get("cursor"); c != "*" {
		v, err := strconv.Atoi(strings.TrimPrefix(c, "c"))
		if err != nil {
			http.Error(w, "cursor non valido", 400)
			return
		}
		off = v
	}
	all := m.matching(q.Get("query"))
	end := off + count
	if end > len(all) {
		end = len(all)
	}
	var entries []map[string]any
	if off >= len(all) {
		entries = []map[string]any{{"@_fa": "true", "error": "Result set was empty"}}
	}
	for _, i := range all[min(off, len(all)):end] {
		entries = append(entries, map[string]any{
			"dc:identifier": fmt.Sprintf("SCOPUS_ID:%d", 1000+i), "eid": fmt.Sprintf("2-s2.0-%d", 1000+i),
			"dc:title": fmt.Sprintf("Titolo %d", i), "dc:creator": fmt.Sprintf("Rossi M%d.", i%7),
			"prism:publicationName": "Rivista Test", "prism:coverDate": fmt.Sprintf("%d-03-01", m.year(i)),
			"prism:doi": DOI(i), "citedby-count": strconv.Itoa(i),
			"subtype": "ar", "openaccess": "0",
			"affiliation": []map[string]string{{"afid": "1", "affilname": "CNR", "affiliation-city": "Bari", "affiliation-country": "Italy"}},
		})
	}
	resp := map[string]any{"search-results": map[string]any{
		"opensearch:totalResults": strconv.Itoa(len(all)),
		"entry":                   entries,
		"cursor":                  map[string]any{"@current": q.Get("cursor"), "@next": "c" + strconv.Itoa(end)},
	}}
	json.NewEncoder(w).Encode(resp)
}

func (m *Mock) abstract(w http.ResponseWriter, r *http.Request) {
	eid := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	m.Mu.Lock()
	fail, broken := m.AbsFail[eid], m.AbsBroken[eid]
	m.Mu.Unlock()
	if fail {
		http.Error(w, `{"service-error":{"status":{"statusCode":"GENERAL_SYSTEM_ERROR"}}}`, http.StatusInternalServerError)
		return
	}
	if broken {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"abstracts-retrieval-response": [rotto`))
		return
	}
	if strings.HasSuffix(eid, "1003") || strings.HasSuffix(r.URL.Path, "/t3") { // 1003 non esiste, neanche via DOI
		http.NotFound(w, r)
		return
	}
	refs := []any{
		map[string]any{"ref-info": map[string]any{
			"ref-title":           map[string]any{"ref-titletext": "Riferimento uno"},
			"refd-itemidlist":     map[string]any{"itemid": map[string]any{"@idtype": "SGR", "$": "111"}}, // oggetto singolo
			"ref-publicationyear": map[string]any{"@first": "2001"},
			"ref-sourcetitle":     "Nature",
			"ref-authors":         map[string]any{"author": []any{map[string]any{"ce:indexed-name": "Bianchi A."}, map[string]any{"ce:indexed-name": "Verdi B."}}},
		}, "ref-fulltext": "Bianchi A., Verdi B., Nature (2001)"},
		map[string]any{"ref-info": map[string]any{
			"refd-itemidlist": map[string]any{"itemid": []any{map[string]any{"@idtype": "SGR", "$": "222"}}},
		}, "ref-fulltext": "Testo libero senza titolo"},
	}
	resp := map[string]any{"abstracts-retrieval-response": map[string]any{
		"coredata": map[string]any{"eid": eid, "dc:identifier": "SCOPUS_ID:" + strings.TrimPrefix(eid, "2-s2.0-"),
			"dc:title": "Titolo arricchito " + eid, "dc:description": "Abstract di " + eid,
			"prism:doi": "10.1000/e" + eid, "citedby-count": "5", "prism:coverDate": "2021-01-01"},
		"authkeywords": map[string]any{"author-keyword": []any{map[string]any{"$": "genomica"}, map[string]any{"$": "dati"}}},
		"authors":      map[string]any{"author": []any{map[string]any{"ce:indexed-name": "van der Berg J.A.", "@auid": "9", "affiliation": map[string]any{"@id": "1"}}}},
		"affiliation":  map[string]any{"@id": "1", "affilname": "CNR", "affiliation-city": "Bari", "affiliation-country": "Italy"}, // singolo
		"item":         map[string]any{"bibrecord": map[string]any{"tail": map[string]any{"bibliography": map[string]any{"reference": refs}}}},
	}}
	json.NewEncoder(w).Encode(resp)
}

var pdfBody = []byte("%PDF-1.4\n1 0 obj<<>>endobj\ntrailer<<>>\n%%EOF\n")

// indice documento da un DOI "10.xxxx/tN"
func idxOfDOI(doi string) int {
	k := strings.LastIndex(doi, "/t")
	if k < 0 {
		return -1
	}
	n, err := strconv.Atoi(doi[k+2:])
	if err != nil {
		return -1
	}
	return n
}

// article: Elsevier. i%4==0 autorizzato; i%4==2 -> 403.
func (m *Mock) article(w http.ResponseWriter, r *http.Request) {
	doi := strings.TrimPrefix(r.URL.Path, "/content/article/doi/")
	i := idxOfDOI(doi)
	switch {
	case i < 0 || i >= m.N:
		http.NotFound(w, r)
	case i%4 == 2:
		http.Error(w, "forbidden", http.StatusForbidden)
	case m.HTMLAsPDF:
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<html>solo abstract</html>"))
	case strings.Contains(r.Header.Get("Accept"), "xml"):
		w.Header().Set("Content-Type", "text/xml")
		w.Write([]byte("<?xml version=\"1.0\"?><full-text-retrieval-response/>"))
	default:
		w.Header().Set("Content-Type", "application/pdf")
		w.Write(pdfBody)
	}
}

func (m *Mock) base(r *http.Request) string {
	if m.URL != "" {
		return m.URL
	}
	return "http://" + r.Host
}

// unpaywall: i%3==0 OA diretto; i%3==1 non OA; i%3==2 OA con prima posizione HTML e seconda valida.
func (m *Mock) unpaywall(w http.ResponseWriter, r *http.Request) {
	doi := strings.TrimPrefix(r.URL.Path, "/unpaywall/v2/")
	if r.URL.Query().Get("email") == "" {
		http.Error(w, "email mancante", http.StatusUnprocessableEntity)
		return
	}
	i := idxOfDOI(doi)
	if i < 0 || i >= m.N {
		http.NotFound(w, r)
		return
	}
	b := m.base(r)
	loc := func(path, lic string) map[string]any {
		return map[string]any{"url_for_pdf": b + path, "url": b + path, "license": lic, "host_type": "repository", "version": "publishedVersion"}
	}
	var resp map[string]any
	switch i % 3 {
	case 0:
		resp = map[string]any{"is_oa": true, "best_oa_location": loc(fmt.Sprintf("/oa/pdf/%d", i), "cc-by"),
			"oa_locations": []any{loc(fmt.Sprintf("/oa/pdf/%d", i), "cc-by")}}
	case 1:
		resp = map[string]any{"is_oa": false, "best_oa_location": nil, "oa_locations": []any{}}
	default:
		resp = map[string]any{"is_oa": true, "best_oa_location": loc(fmt.Sprintf("/oa/html/%d", i), "cc-by"),
			"oa_locations": []any{loc(fmt.Sprintf("/oa/html/%d", i), "cc-by"), loc(fmt.Sprintf("/oa/pdf/%d", i), "cc-by-nc")}}
	}
	json.NewEncoder(w).Encode(resp)
}

func (m *Mock) oaFile(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasPrefix(r.URL.Path, "/oa/pdf/"):
		w.Header().Set("Content-Type", "application/pdf")
		w.Write(pdfBody)
	default:
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<html><body>landing page</body></html>"))
	}
}
