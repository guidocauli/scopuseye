package store

import (
	"fmt"
	"strings"

	"github.com/guidocauli/scopuseye/internal/model"
)

// DocQuery filtra e pagina i documenti (browsing da TUI/GUI/API).
type DocQuery struct {
	JobID    int64
	Text     string // cerca in titolo, autore, fonte, DOI, abstract
	YearFrom int
	YearTo   int
	MinCited int
	Enriched string // "", "yes", "no"
	HasPDF   string // "", "yes", "no"
	Sort     string // una di SortKeys, con "-" per il verso decrescente ("" = -cited)
	Offset   int
	Limit    int // massimo 500
}

const MaxDocPage = 500

// SortKeys: colonne per cui si possono ordinare i documenti; con il
// prefisso "-" l'ordine è decrescente. I valori vuoti (anno 0, autore o
// fonte mancanti) vanno in fondo in entrambi i versi.
var SortKeys = []string{"year", "cited", "creator", "title", "source", "doi", "eid", "enriched", "pdf"}

var sortExpr = map[string]struct{ empty, val string }{
	"year":     {"d.year=0", "d.year"},
	"cited":    {"", "d.cited_by"},
	"creator":  {"d.creator=''", "d.creator COLLATE NOCASE"},
	"title":    {"d.title=''", "d.title COLLATE NOCASE"},
	"source":   {"d.source=''", "d.source COLLATE NOCASE"},
	"doi":      {"d.doi=''", "d.doi COLLATE NOCASE"},
	"eid":      {"", "d.eid"},
	"enriched": {"", "d.enriched"},
	"pdf":      {"", "EXISTS (SELECT 1 FROM files f WHERE f.eid=d.eid AND f.fmt='pdf' AND f.status='ok')"},
}

// sortOrder traduce una chiave ("-cited", "title"…) in ORDER BY.
func sortOrder(key string) (string, bool) {
	if key == "" {
		key = "-cited"
	}
	dir := "ASC"
	k := key
	if strings.HasPrefix(k, "-") {
		dir, k = "DESC", k[1:]
	}
	e, ok := sortExpr[k]
	if !ok {
		return "", false
	}
	o := e.val + " " + dir + ", d.eid"
	if e.empty != "" {
		o = e.empty + ", " + o
	}
	return o, true
}

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// QueryDocs restituisce una pagina di documenti "leggeri" (senza abstract)
// e il totale che soddisfa i filtri.
func (s *Store) QueryDocs(q DocQuery) ([]model.Document, int, error) {
	order, ok := sortOrder(q.Sort)
	if !ok {
		return nil, 0, fmt.Errorf("ordinamento %q non valido (%s, con - per il verso decrescente)", q.Sort, strings.Join(SortKeys, "|"))
	}
	if q.Limit <= 0 || q.Limit > MaxDocPage {
		q.Limit = 50
	}
	if q.Offset < 0 {
		q.Offset = 0
	}
	var conds []string
	var args []any
	if q.JobID > 0 {
		conds = append(conds, `d.eid IN (SELECT eid FROM job_docs WHERE job_id=?)`)
		args = append(args, q.JobID)
	}
	if t := strings.TrimSpace(q.Text); t != "" {
		like := "%" + likeEscape(t) + "%"
		conds = append(conds, `(d.title LIKE ? ESCAPE '\' OR d.creator LIKE ? ESCAPE '\' OR d.source LIKE ? ESCAPE '\' OR d.doi LIKE ? ESCAPE '\' OR d.abstract LIKE ? ESCAPE '\')`)
		args = append(args, like, like, like, like, like)
	}
	if q.YearFrom > 0 {
		conds = append(conds, `d.year>=?`)
		args = append(args, q.YearFrom)
	}
	if q.YearTo > 0 {
		conds = append(conds, `d.year<=?`)
		args = append(args, q.YearTo)
	}
	if q.MinCited > 0 {
		conds = append(conds, `d.cited_by>=?`)
		args = append(args, q.MinCited)
	}
	switch q.Enriched {
	case "", "any":
	case "yes":
		conds = append(conds, `d.enriched=1`)
	case "no":
		conds = append(conds, `d.enriched<>1`)
	default:
		return nil, 0, fmt.Errorf("filtro enriched %q non valido (yes|no)", q.Enriched)
	}
	switch q.HasPDF {
	case "", "any":
	case "yes":
		conds = append(conds, `EXISTS (SELECT 1 FROM files f WHERE f.eid=d.eid AND f.fmt='pdf' AND f.status='ok')`)
	case "no":
		conds = append(conds, `NOT EXISTS (SELECT 1 FROM files f WHERE f.eid=d.eid AND f.fmt='pdf' AND f.status='ok')`)
	default:
		return nil, 0, fmt.Errorf("filtro pdf %q non valido (yes|no)", q.HasPDF)
	}
	where := ""
	if len(conds) > 0 {
		where = " WHERE " + strings.Join(conds, " AND ")
	}
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM documents d`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	qargs := append(append([]any{}, args...), q.Limit, q.Offset)
	rows, err := s.db.Query(`SELECT `+strings.Replace(prefixCols("d."), "d.abstract", "''", 1)+` FROM documents d`+where+` ORDER BY `+order+` LIMIT ? OFFSET ?`, qargs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []model.Document
	for rows.Next() {
		d, err := scanDoc(rows)
		if err != nil {
			return nil, 0, err
		}
		d.Abstract = "" // pagine leggere: l'abstract si legge dal dettaglio
		out = append(out, d)
	}
	return out, total, rows.Err()
}

func prefixCols(p string) string {
	cols := strings.Split(docCols, ",")
	for i, c := range cols {
		cols[i] = p + c
	}
	return strings.Join(cols, ",")
}
