// Package model contiene i tipi di dominio condivisi.
package model

type Author struct {
	Name string `json:"name"`
	ID   string `json:"id,omitempty"`
	AfID string `json:"afid,omitempty"`
}

type Affil struct {
	ID      string `json:"id,omitempty"`
	Name    string `json:"name"`
	City    string `json:"city,omitempty"`
	Country string `json:"country,omitempty"`
}

type Ref struct {
	Idx     int    `json:"idx"`
	SGR     string `json:"sgr,omitempty"`
	Title   string `json:"title,omitempty"`
	Year    string `json:"year,omitempty"`
	Source  string `json:"source,omitempty"`
	Authors string `json:"authors,omitempty"`
	Text    string `json:"text,omitempty"`
}

// Document è un record Scopus. Enriched: 0 = solo dati di ricerca,
// 1 = arricchito (abstract/riferimenti), 2 = non disponibile.
type Document struct {
	EID        string   `json:"eid"`
	ScopusID   string   `json:"scopus_id,omitempty"`
	DOI        string   `json:"doi,omitempty"`
	Title      string   `json:"title"`
	Creator    string   `json:"creator,omitempty"`
	Source     string   `json:"source,omitempty"`
	ISSN       string   `json:"issn,omitempty"`
	CoverDate  string   `json:"cover_date,omitempty"`
	Year       int      `json:"year,omitempty"`
	CitedBy    int      `json:"cited_by"`
	Subtype    string   `json:"subtype,omitempty"`
	AggType    string   `json:"agg_type,omitempty"`
	OpenAccess bool     `json:"open_access"`
	Abstract   string   `json:"abstract,omitempty"`
	Keywords   []string `json:"keywords,omitempty"`
	Authors    []Author `json:"authors,omitempty"`
	Affils     []Affil  `json:"affiliations,omitempty"`
	Enriched   int      `json:"enriched"`
	Refs       []Ref    `json:"references,omitempty"`
}
