// Package selftest verifica con poche chiamate che le API Elsevier reali
// rispondano come il programma si aspetta (autenticazione, quote, parser,
// diritti sul full text, Unpaywall). Serve a provare un'installazione e a
// diagnosticare differenze tra le risposte reali e quelle attese.
package selftest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/guidocauli/scopuseye/internal/model"
	"github.com/guidocauli/scopuseye/internal/oa"
	"github.com/guidocauli/scopuseye/internal/scopus"
)

// Esiti di un passo.
const (
	OK   = "ok"
	Warn = "attenzione"
	Fail = "errore"
	Skip = "saltato"
)

type Step struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

type Opts struct {
	Query   string // query di prova (default: una query generica con molti risultati)
	DOI     string // DOI Elsevier per la prova del full text (default: dal campione)
	SaveDir string // se impostata, vi salva le risposte grezze
}

// DefaultQuery restituisce molti risultati in qualunque abbonamento.
const DefaultQuery = "TITLE-ABS-KEY(genome) AND PUBYEAR IS 2020"

type runner struct {
	ctx    context.Context
	c      *scopus.Client
	o      *oa.Client
	opts   Opts
	steps  []Step
	report func(Step)
}

func (r *runner) add(name, status, format string, a ...any) {
	s := Step{Name: name, Status: status, Detail: fmt.Sprintf(format, a...)}
	r.steps = append(r.steps, s)
	if r.report != nil {
		r.report(s)
	}
}

func (r *runner) save(name string, body []byte) {
	if r.opts.SaveDir == "" || body == nil {
		return
	}
	if err := os.MkdirAll(r.opts.SaveDir, 0o750); err == nil {
		_ = os.WriteFile(filepath.Join(r.opts.SaveDir, name), body, 0o640)
	}
}

func explain(err error) string {
	var he *scopus.HTTPError
	var qe *scopus.QuotaError
	switch {
	case errors.As(err, &qe):
		return qe.Error()
	case errors.As(err, &he) && (he.Status == 401 || he.Status == 403):
		return fmt.Sprintf("HTTP %d: API key non valida, API non inclusa nella chiave, oppure fuori dalla rete istituzionale senza insttoken", he.Status)
	}
	return err.Error()
}

// Run esegue i passi e li restituisce; report (se non nil) riceve ogni passo appena concluso.
func Run(ctx context.Context, c *scopus.Client, o *oa.Client, opts Opts, report func(Step)) []Step {
	if opts.Query == "" {
		opts.Query = DefaultQuery
	}
	r := &runner{ctx: ctx, c: c, o: o, opts: opts, report: report}
	if c == nil {
		r.add("Configurazione", Fail, "API key non configurata")
		return r.steps
	}

	// 1. conteggio
	page, raw, err := c.Search(ctx, scopus.SearchParams{Query: opts.Query, View: "STANDARD", Count: 1})
	r.save("search-count.json", raw)
	if err != nil {
		r.add("Scopus Search", Fail, "%s", explain(err))
		return r.steps
	}
	if page.Total == 0 {
		r.add("Scopus Search", Warn, "la query di prova non ha risultati: provane un'altra con --query")
		return r.steps
	}
	if q, ok := c.QuotaState(scopus.APISearch); ok {
		r.add("Scopus Search", OK, "%d risultati; quota %d/%d residue", page.Total, q.Remaining, q.Limit)
	} else {
		r.add("Scopus Search", Warn, "%d risultati, ma la risposta non contiene gli header X-RateLimit: le quote non saranno note", page.Total)
	}

	// 2. lettura dei record
	page, raw, err = c.Search(ctx, scopus.SearchParams{Query: opts.Query, View: "STANDARD", Count: 25, Cursor: "*"})
	r.save("search-page.json", raw)
	var docs []model.Document
	if err != nil {
		r.add("Lettura dei record", Fail, "%s", explain(err))
	} else {
		docs = page.Docs
		checkRecords(r, page)
	}

	// 3. Abstract Retrieval
	if len(docs) > 0 {
		d, raw, err := c.Abstract(ctx, docs[0].EID, false)
		r.save("abstract.json", raw)
		switch {
		case errors.Is(err, scopus.ErrNotFound):
			r.add("Abstract Retrieval", Warn, "%s non trovato (raro: ripeti con un'altra query)", docs[0].EID)
		case err != nil:
			r.add("Abstract Retrieval", Fail, "%s", explain(err))
		default:
			checkAbstract(r, d)
		}
	} else {
		r.add("Abstract Retrieval", Skip, "nessun documento da provare")
	}

	// 4. full text Elsevier
	doi := opts.DOI
	if doi == "" {
		for _, d := range docs {
			if strings.HasPrefix(strings.ToLower(d.DOI), "10.1016/") {
				doi = d.DOI
				break
			}
		}
	}
	if doi == "" {
		r.add("Full text Elsevier", Skip, "nessun DOI Elsevier (10.1016) nel campione: usa --doi")
	} else {
		checkArticle(r, doi)
	}

	// 5. Unpaywall
	switch {
	case o == nil || o.Email == "":
		r.add("Unpaywall (open access)", Skip, "unpaywall_email non impostata: il ripiego open access non è attivo")
	default:
		target := ""
		for _, d := range docs {
			if d.DOI != "" {
				target = d.DOI
				break
			}
		}
		if target == "" {
			r.add("Unpaywall (open access)", Skip, "nessun DOI nel campione")
			break
		}
		isOA, locs, err := o.Lookup(ctx, target)
		switch {
		case errors.Is(err, oa.ErrNotFound):
			r.add("Unpaywall (open access)", OK, "raggiungibile (%s non censito)", target)
		case err != nil:
			r.add("Unpaywall (open access)", Fail, "%v", err)
		default:
			r.add("Unpaywall (open access)", OK, "raggiungibile: %s open access=%v, %d posizioni con PDF", target, isOA, len(locs))
		}
	}
	return r.steps
}

func checkRecords(r *runner, p *scopus.SearchPage) {
	if len(p.Docs) == 0 {
		r.add("Lettura dei record", Fail, "il server ha risposto ma nessun record è stato interpretato: formato inatteso (usa --save e invia search-page.json)")
		return
	}
	var noTitle, noDOI, noYear, noCreator int
	for _, d := range p.Docs {
		if d.Title == "" {
			noTitle++
		}
		if d.DOI == "" {
			noDOI++
		}
		if d.Year == 0 {
			noYear++
		}
		if d.Creator == "" {
			noCreator++
		}
	}
	n := len(p.Docs)
	var issues []string
	if noTitle > n/2 {
		issues = append(issues, fmt.Sprintf("%d senza titolo", noTitle))
	}
	if noYear > n/2 {
		issues = append(issues, fmt.Sprintf("%d senza anno", noYear))
	}
	if noDOI == n {
		issues = append(issues, "nessun DOI")
	}
	if p.Total > n && p.NextCursor == "" {
		issues = append(issues, "cursore assente: la paginazione a cursore non funzionerebbe")
	}
	if len(issues) > 0 {
		r.add("Lettura dei record", Warn, "%d record letti, ma: %s (usa --save per le risposte grezze)", n, strings.Join(issues, "; "))
		return
	}
	r.add("Lettura dei record", OK, "%d record con EID, titolo, anno; %d con DOI; autore principale in %d", n, n-noDOI, n-noCreator)
}

func checkAbstract(r *runner, d *model.Document) {
	var issues []string
	if d.Title == "" {
		issues = append(issues, "titolo mancante")
	}
	if d.Abstract == "" {
		issues = append(issues, "abstract mancante (può capitare per alcuni tipi di documento)")
	}
	if len(d.Authors) == 0 {
		issues = append(issues, "nessun autore letto")
	}
	if len(d.Refs) == 0 {
		issues = append(issues, "nessun riferimento (vista FULL non disponibile per la chiave?)")
	}
	if len(issues) > 0 {
		r.add("Abstract Retrieval", Warn, "%s: %s", d.EID, strings.Join(issues, "; "))
		return
	}
	r.add("Abstract Retrieval", OK, "%s: abstract, %d autori, %d riferimenti", d.EID, len(d.Authors), len(d.Refs))
}

// checkArticle prova il PDF senza tenerlo in memoria: conta i byte e
// conserva l'inizio per riconoscere il formato.
func checkArticle(r *runner, doi string) {
	var head []byte
	var n int64
	err := r.c.ArticleTo(r.ctx, doi, "application/pdf", func(rd io.Reader) error {
		head, n = head[:0], 0
		buf := make([]byte, 32<<10)
		for {
			k, err := rd.Read(buf)
			if len(head) < 1024 {
				head = append(head, buf[:min(k, 1024-len(head))]...)
			}
			n += int64(k)
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
		}
	})
	var he *scopus.HTTPError
	switch {
	case errors.As(err, &he) && (he.Status == 401 || he.Status == 403):
		r.add("Full text Elsevier", Warn, "%s: nessun diritto di accesso (normale se la rivista non è in abbonamento; prova --doi con una rivista dell'ente)", doi)
	case errors.Is(err, scopus.ErrNotFound):
		r.add("Full text Elsevier", Warn, "%s non presente su ScienceDirect", doi)
	case err != nil:
		r.add("Full text Elsevier", Fail, "%s: %s", doi, explain(err))
	case !oa.IsPDF(head):
		r.add("Full text Elsevier", Warn, "%s: la risposta non è un PDF (%d byte): probabilmente solo i metadati", doi, n)
	default:
		r.add("Full text Elsevier", OK, "%s: PDF di %s scaricabile", doi, size(n))
	}
}

// Failed dice se almeno un passo è fallito.
func Failed(steps []Step) bool {
	for _, s := range steps {
		if s.Status == Fail {
			return true
		}
	}
	return false
}

func size(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d KiB", n>>10)
	}
	return fmt.Sprintf("%d byte", n)
}
