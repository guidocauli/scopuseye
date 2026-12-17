// Package export serializza documenti in JSONL, CSV, BibTeX e RIS.
package export

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/guidocauli/scopuseye/internal/model"
)

// Formats sono i formati di esportazione (nomi canonici).
var Formats = []string{"jsonl", "json", "csv", "tsv", "xlsx", "bibtex", "ris", "csljson"}

var aliases = map[string]string{"bib": "bibtex", "csl": "csljson", "csl-json": "csljson", "excel": "xlsx", "ndjson": "jsonl"}

// Canonical restituisce il nome canonico di un formato ("" se sconosciuto).
func Canonical(f string) string {
	f = strings.ToLower(strings.TrimSpace(f))
	if a, ok := aliases[f]; ok {
		f = a
	}
	for _, x := range Formats {
		if x == f {
			return f
		}
	}
	return ""
}

// Ext è l'estensione dei file del formato.
func Ext(f string) string {
	switch Canonical(f) {
	case "bibtex":
		return "bib"
	case "csljson":
		return "csl.json"
	case "":
		return ""
	}
	return Canonical(f)
}

// ContentType è il tipo MIME del formato.
func ContentType(f string) string {
	switch Canonical(f) {
	case "jsonl":
		return "application/x-ndjson"
	case "json", "csljson":
		return "application/json"
	case "csv":
		return "text/csv; charset=utf-8"
	case "tsv":
		return "text/tab-separated-values; charset=utf-8"
	case "xlsx":
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	case "bibtex":
		return "application/x-bibtex; charset=utf-8"
	case "ris":
		return "application/x-research-info-systems; charset=utf-8"
	}
	return "application/octet-stream"
}

// Describe descrive in breve un formato (per le interfacce).
func Describe(f string) string {
	return map[string]string{
		"jsonl":   "JSON Lines: un documento per riga, completo (anche abstract e riferimenti)",
		"json":    "JSON: un unico array di documenti",
		"csv":     "CSV per fogli di calcolo e R/pandas",
		"tsv":     "come CSV ma separato da tabulazioni",
		"xlsx":    "Excel, con un foglio per i riferimenti",
		"bibtex":  "BibTeX per LaTeX",
		"ris":     "RIS per Zotero, Mendeley, EndNote",
		"csljson": "CSL-JSON per Zotero, pandoc, citeproc",
	}[Canonical(f)]
}

// Writer scrive documenti uno alla volta in streaming.
type Writer interface {
	Add(model.Document) error
	Close() error
}

var csvHeader = []string{"eid", "doi", "title", "creator", "source", "issn", "cover_date", "year",
	"cited_by", "subtype", "open_access", "keywords", "authors", "affiliations", "abstract", "n_references", "enriched"}

func New(format string, w io.Writer) (Writer, error) {
	switch Canonical(format) {
	case "jsonl":
		return &jsonlW{enc: json.NewEncoder(w)}, nil
	case "json":
		return &arrayW{w: w, conv: func(d model.Document) any { return d }}, nil
	case "csljson":
		return &arrayW{w: w, conv: func(d model.Document) any { return cslItem(d) }}, nil
	case "csv", "tsv":
		cw := csv.NewWriter(w)
		if Canonical(format) == "tsv" {
			cw.Comma = '\t'
		}
		err := cw.Write(csvHeader)
		return &csvW{w: cw}, err
	case "xlsx":
		return newXLSX(w)
	case "bibtex":
		return &bibW{w: w, used: map[string]int{}}, nil
	case "ris":
		return &risW{w: w}, nil
	}
	return nil, fmt.Errorf("formato %q non supportato (%s)", format, strings.Join(Formats, "|"))
}

// ---- JSONL ----

type jsonlW struct{ enc *json.Encoder }

func (j *jsonlW) Add(d model.Document) error { return j.enc.Encode(d) }
func (j *jsonlW) Close() error               { return nil }

// ---- CSV ----

type csvW struct{ w *csv.Writer }

func (c *csvW) Add(d model.Document) error { return c.w.Write(csvRow(d, cell)) }

// csvRow: una riga con le colonne di csvHeader; esc protegge i campi di testo.
func csvRow(d model.Document, esc func(string) string) []string {
	var au, af []string
	for _, a := range d.Authors {
		au = append(au, a.Name)
	}
	for _, a := range d.Affils {
		af = append(af, strings.TrimRight(a.Name+", "+a.City+", "+a.Country, ", "))
	}
	if len(au) == 0 && d.Creator != "" {
		au = []string{d.Creator}
	}
	return []string{d.EID, d.DOI, esc(d.Title), esc(d.Creator), esc(d.Source), d.ISSN, d.CoverDate,
		itoa(d.Year), itoa(d.CitedBy), d.Subtype, boolStr(d.OpenAccess),
		esc(strings.Join(d.Keywords, "; ")), esc(strings.Join(au, "; ")), esc(strings.Join(af, "; ")),
		esc(d.Abstract), itoa(len(d.Refs)), itoa(d.Enriched)}
}

// cell neutralizza le formule nei fogli di calcolo (CSV injection): i testi
// vengono da terzi e una cella che inizia con = + - @ verrebbe eseguita da
// Excel o LibreOffice. Si antepone un apostrofo, come raccomanda OWASP.
func cell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}
func (c *csvW) Close() error { c.w.Flush(); return c.w.Error() }

func itoa(n int) string { return strconv.Itoa(n) }
func boolStr(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// ---- nomi autore ----

var initialsTok = regexp.MustCompile(`^(\p{Lu}\.?-?)+$`)

// SplitName separa "van der Berg J.A." in cognome e iniziali.
func SplitName(n string) (last, initials string) {
	n = strings.TrimSpace(n)
	if i := strings.Index(n, ","); i > 0 { // già "Cognome, N."
		return strings.TrimSpace(n[:i]), strings.TrimSpace(n[i+1:])
	}
	toks := strings.Fields(n)
	k := len(toks)
	for k > 1 && initialsTok.MatchString(toks[k-1]) {
		k--
	}
	if k == len(toks) { // nessuna iniziale riconoscibile
		return n, ""
	}
	return strings.Join(toks[:k], " "), strings.Join(toks[k:], " ")
}

func bibAuthors(d model.Document) []string {
	var out []string
	add := func(n string) {
		if n == "" {
			return
		}
		l, i := SplitName(n)
		if i == "" {
			out = append(out, l)
		} else {
			out = append(out, l+", "+i)
		}
	}
	for _, a := range d.Authors {
		add(a.Name)
	}
	if len(out) == 0 {
		add(d.Creator)
	}
	return out
}

// ---- BibTeX ----

type bibW struct {
	w    io.Writer
	used map[string]int
}

func bibType(d model.Document) (typ, venue string) {
	switch d.Subtype {
	case "ar", "re", "le", "no", "sh", "er", "ed":
		return "article", "journal"
	case "cp":
		return "inproceedings", "booktitle"
	case "ch":
		return "incollection", "booktitle"
	case "bk":
		return "book", "series"
	}
	return "misc", "howpublished"
}

var nonKey = regexp.MustCompile(`[^A-Za-z0-9]+`)

func (b *bibW) key(d model.Document) string {
	last := "anon"
	if as := bibAuthors(d); len(as) > 0 {
		l, _ := SplitName(as[0])
		if l = nonKey.ReplaceAllString(stripAccents(l), ""); l != "" {
			last = l
		}
	}
	k := last + itoa(d.Year)
	if d.Year == 0 {
		k = last + "nd"
	}
	b.used[k]++
	if n := b.used[k]; n > 1 { // chiave duplicata: suffisso a…z, aa, ab…
		k += suffix(n - 2)
	}
	return k
}

// suffix: 0 -> a, 25 -> z, 26 -> aa, 27 -> ab… (mai ripetuto).
func suffix(i int) string {
	var b []byte
	for {
		b = append([]byte{byte('a' + i%26)}, b...)
		i = i/26 - 1
		if i < 0 {
			return string(b)
		}
	}
}

func stripAccents(s string) string {
	r := strings.NewReplacer("à", "a", "á", "a", "è", "e", "é", "e", "ì", "i", "í", "i", "ò", "o", "ó", "o",
		"ù", "u", "ú", "u", "ö", "o", "ü", "u", "ä", "a", "ñ", "n", "ç", "c", "ß", "ss",
		"À", "A", "È", "E", "É", "E", "Ö", "O", "Ü", "U", "Ä", "A")
	return r.Replace(s)
}

// bibEscape protegge i caratteri speciali di BibTeX nei valori tra graffe.
func bibEscape(s string) string {
	s = strings.NewReplacer(`\`, `\textbackslash{}`, `{`, `\{`, `}`, `\}`, `&`, `\&`, `%`, `\%`, `$`, `\$`,
		`#`, `\#`, `_`, `\_`, `~`, `\textasciitilde{}`, `^`, `\textasciicircum{}`).Replace(s)
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		return r
	}, s)
}

func (b *bibW) Add(d model.Document) error {
	typ, venue := bibType(d)
	var sb strings.Builder
	fmt.Fprintf(&sb, "@%s{%s,\n", typ, b.key(d))
	field := func(name, val string) {
		if strings.TrimSpace(val) != "" {
			fmt.Fprintf(&sb, "  %s = {%s},\n", name, bibEscape(val))
		}
	}
	// i titoli mantengono maiuscole/minuscole: doppia graffa
	if d.Title != "" {
		fmt.Fprintf(&sb, "  title = {{%s}},\n", bibEscape(d.Title))
	}
	field("author", strings.Join(bibAuthors(d), " and "))
	field(venue, d.Source)
	if d.Year > 0 {
		field("year", itoa(d.Year))
	}
	// il DOI è verbatim in biblatex (e nei pacchetti doi/url): niente escape,
	// solo le graffe, che chiuderebbero il campo
	if doi := strings.NewReplacer("{", "", "}", "", "\n", "", "\r", "").Replace(d.DOI); doi != "" {
		fmt.Fprintf(&sb, "  doi = {%s},\n", doi)
	}
	field("issn", d.ISSN)
	field("keywords", strings.Join(d.Keywords, ", "))
	field("abstract", d.Abstract)
	field("note", "Scopus EID "+d.EID)
	sb.WriteString("}\n\n")
	_, err := io.WriteString(b.w, sb.String())
	return err
}
func (b *bibW) Close() error { return nil }

// ---- RIS ----

type risW struct{ w io.Writer }

func risType(d model.Document) string {
	switch d.Subtype {
	case "ar", "re", "le", "no", "sh", "er", "ed":
		return "JOUR"
	case "cp":
		return "CONF"
	case "ch":
		return "CHAP"
	case "bk":
		return "BOOK"
	}
	return "GEN"
}

func risClean(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s))
}

func (r *risW) Add(d model.Document) error {
	var sb strings.Builder
	line := func(tag, val string) {
		if val = risClean(val); val != "" {
			fmt.Fprintf(&sb, "%s  - %s\n", tag, val)
		}
	}
	line("TY", risType(d))
	line("TI", d.Title)
	for _, a := range bibAuthors(d) {
		line("AU", a)
	}
	line("T2", d.Source)
	if d.Year > 0 {
		line("PY", itoa(d.Year))
	}
	line("DA", strings.ReplaceAll(d.CoverDate, "-", "/"))
	line("DO", d.DOI)
	line("SN", d.ISSN)
	line("AB", d.Abstract)
	for _, k := range d.Keywords {
		line("KW", k)
	}
	line("AN", d.EID)
	sb.WriteString("ER  - \n\n")
	_, err := io.WriteString(r.w, sb.String())
	return err
}
func (r *risW) Close() error { return nil }
