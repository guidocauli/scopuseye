package scopus

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/guidocauli/scopuseye/internal/model"
)

// Helper tolleranti: l'API restituisce a volte oggetti, a volte array,
// a volte stringhe o numeri.

type obj = map[string]any

func asObj(v any) obj {
	if m, ok := v.(obj); ok {
		return m
	}
	return nil
}

// many normalizza "oggetto singolo oppure array" in slice di oggetti.
func many(v any) []obj {
	switch t := v.(type) {
	case []any:
		out := make([]obj, 0, len(t))
		for _, e := range t {
			if m := asObj(e); m != nil {
				out = append(out, m)
			}
		}
		return out
	case obj:
		return []obj{t}
	}
	return nil
}

func dig(v any, path ...string) any {
	for _, p := range path {
		m := asObj(v)
		if m == nil {
			return nil
		}
		v = m[p]
	}
	return v
}

// text estrae testo da stringa, numero o {"$": ...}.
func text(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(t)
	case obj:
		if s, ok := t["$"]; ok {
			return text(s)
		}
	}
	return ""
}

func atoi(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

func splitKeywords(s string) []string {
	if s == "" {
		return nil
	}
	var out []string
	for _, k := range strings.Split(s, "|") {
		if k = strings.TrimSpace(k); k != "" {
			out = append(out, k)
		}
	}
	return out
}

// SearchPage è una pagina di risultati della Scopus Search.
type SearchPage struct {
	Total      int
	Docs       []model.Document
	NextCursor string
}

func parseEntry(e obj) (model.Document, bool) {
	if _, bad := e["error"]; bad {
		return model.Document{}, false
	}
	d := model.Document{
		EID:       text(e["eid"]),
		ScopusID:  strings.TrimPrefix(text(e["dc:identifier"]), "SCOPUS_ID:"),
		DOI:       text(e["prism:doi"]),
		Title:     text(e["dc:title"]),
		Creator:   text(e["dc:creator"]),
		Source:    text(e["prism:publicationName"]),
		ISSN:      text(e["prism:issn"]),
		CoverDate: text(e["prism:coverDate"]),
		CitedBy:   atoi(text(e["citedby-count"])),
		Subtype:   text(e["subtype"]),
		AggType:   text(e["prism:aggregationType"]),
		Abstract:  text(e["dc:description"]),
		Keywords:  splitKeywords(text(e["authkeywords"])),
	}
	if d.EID == "" {
		if d.ScopusID == "" {
			return d, false
		}
		d.EID = "2-s2.0-" + d.ScopusID
	}
	if len(d.CoverDate) >= 4 {
		d.Year = atoi(d.CoverDate[:4])
	}
	oa := text(e["openaccess"])
	d.OpenAccess = oa == "1" || oa == "true" || text(e["openaccessFlag"]) == "true"
	for _, a := range many(e["affiliation"]) {
		d.Affils = append(d.Affils, model.Affil{
			ID: text(a["afid"]), Name: text(a["affilname"]),
			City: text(a["affiliation-city"]), Country: text(a["affiliation-country"]),
		})
	}
	for _, a := range many(e["author"]) {
		d.Authors = append(d.Authors, model.Author{
			Name: text(a["authname"]), ID: text(a["authid"]), AfID: text(a["afid"]),
		})
	}
	return d, true
}

// ParseSearch interpreta la risposta JSON di Scopus Search.
func ParseSearch(body []byte) (*SearchPage, error) {
	var root obj
	if err := json.Unmarshal(body, &root); err != nil {
		return nil, err
	}
	sr := asObj(root["search-results"])
	if sr == nil {
		return nil, &HTTPError{Status: 200, Body: "risposta senza search-results"}
	}
	p := &SearchPage{Total: atoi(text(sr["opensearch:totalResults"]))}
	for _, e := range many(sr["entry"]) {
		if d, ok := parseEntry(e); ok {
			p.Docs = append(p.Docs, d)
		}
	}
	p.NextCursor = text(dig(sr, "cursor", "@next"))
	return p, nil
}

// ParseAbstract interpreta Abstract Retrieval (view FULL): dettagli e riferimenti.
func ParseAbstract(body []byte) (*model.Document, error) {
	var root obj
	if err := json.Unmarshal(body, &root); err != nil {
		return nil, err
	}
	r := asObj(root["abstracts-retrieval-response"])
	if r == nil {
		return nil, &HTTPError{Status: 200, Body: "risposta senza abstracts-retrieval-response"}
	}
	core := asObj(r["coredata"])
	d := &model.Document{
		EID:       text(core["eid"]),
		ScopusID:  strings.TrimPrefix(text(core["dc:identifier"]), "SCOPUS_ID:"),
		DOI:       text(core["prism:doi"]),
		Title:     text(core["dc:title"]),
		Creator:   text(core["dc:creator"]),
		Source:    text(core["prism:publicationName"]),
		ISSN:      text(core["prism:issn"]),
		CoverDate: text(core["prism:coverDate"]),
		CitedBy:   atoi(text(core["citedby-count"])),
		Subtype:   text(core["subtype"]),
		AggType:   text(core["prism:aggregationType"]),
		Abstract:  text(core["dc:description"]),
		Enriched:  1,
	}
	if len(d.CoverDate) >= 4 {
		d.Year = atoi(d.CoverDate[:4])
	}
	oa := text(core["openaccess"])
	d.OpenAccess = oa == "1" || oa == "true"

	for _, k := range many(dig(r, "authkeywords", "author-keyword")) {
		if s := text(k); s != "" {
			d.Keywords = append(d.Keywords, s)
		}
	}
	for _, a := range many(dig(r, "authors", "author")) {
		au := model.Author{Name: text(a["ce:indexed-name"]), ID: text(a["@auid"])}
		if au.Name == "" {
			au.Name = text(a["preferred-name"])
		}
		if af := many(a["affiliation"]); len(af) > 0 {
			au.AfID = text(af[0]["@id"])
		}
		d.Authors = append(d.Authors, au)
	}
	for _, a := range many(r["affiliation"]) {
		d.Affils = append(d.Affils, model.Affil{
			ID: text(a["@id"]), Name: text(a["affilname"]),
			City: text(a["affiliation-city"]), Country: text(a["affiliation-country"]),
		})
	}
	refs := many(dig(r, "item", "bibrecord", "tail", "bibliography", "reference"))
	for i, ref := range refs {
		info := asObj(ref["ref-info"])
		rf := model.Ref{
			Idx:    i + 1,
			Title:  text(dig(info, "ref-title", "ref-titletext")),
			Year:   text(dig(info, "ref-publicationyear", "@first")),
			Source: text(dig(info, "ref-sourcetitle")),
			Text:   text(ref["ref-fulltext"]),
		}
		for _, id := range many(dig(info, "refd-itemidlist", "itemid")) {
			if text(id["@idtype"]) == "SGR" {
				rf.SGR = text(id)
			}
		}
		var names []string
		for _, a := range many(dig(info, "ref-authors", "author")) {
			if n := text(a["ce:indexed-name"]); n != "" {
				names = append(names, n)
			}
		}
		rf.Authors = strings.Join(names, "; ")
		d.Refs = append(d.Refs, rf)
	}
	return d, nil
}
