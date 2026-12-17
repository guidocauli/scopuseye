package scopus

import (
	"context"
	"io"
	"net/url"
	"strconv"
	"strings"

	"github.com/guidocauli/scopuseye/internal/model"
)

// Limiti per pagina documentati: STANDARD fino a 200, COMPLETE fino a 25.
const (
	MaxCountStandard = 200
	MaxCountComplete = 25
)

type SearchParams struct {
	Query  string
	View   string // STANDARD | COMPLETE
	Count  int    // 0 = massimo consentito dalla vista
	Cursor string // "*" per iniziare
	Sort   string
}

// PageSize restituisce la dimensione pagina effettiva per la vista.
func PageSize(view string, want int) int {
	max := MaxCountStandard
	if view == "COMPLETE" {
		max = MaxCountComplete
	}
	if want <= 0 || want > max {
		return max
	}
	return want
}

// Search esegue una pagina di Scopus Search con paginazione a cursore.
// Restituisce anche il corpo grezzo per la cache.
func (c *Client) Search(ctx context.Context, p SearchParams) (*SearchPage, []byte, error) {
	if p.View == "" {
		p.View = "STANDARD"
	}
	if p.Cursor == "" {
		p.Cursor = "*"
	}
	v := url.Values{}
	v.Set("query", p.Query)
	v.Set("view", p.View)
	v.Set("count", strconv.Itoa(PageSize(p.View, p.Count)))
	v.Set("cursor", p.Cursor)
	if p.Sort != "" {
		v.Set("sort", p.Sort)
	}
	body, err := c.get(ctx, APISearch, "/content/search/scopus", v)
	if err != nil {
		return nil, nil, err
	}
	page, err := ParseSearch(body)
	if err != nil {
		return nil, body, err
	}
	return page, body, nil
}

// Abstract recupera il dettaglio di un documento (view FULL: abstract,
// autori, parole chiave, riferimenti). ref è un EID oppure, con byDOI, un DOI.
func (c *Client) Abstract(ctx context.Context, ref string, byDOI bool) (*model.Document, []byte, error) {
	kind := "eid"
	if byDOI {
		kind = "doi"
	}
	v := url.Values{}
	v.Set("view", "FULL")
	path := "/content/abstract/" + kind + "/" + url.PathEscape(ref)
	if byDOI {
		path = "/content/abstract/doi/" + EscapeDOI(ref)
	}
	body, err := c.get(ctx, APIAbstract, path, v)
	if err != nil {
		return nil, nil, err
	}
	d, err := ParseAbstract(body)
	return d, body, err
}

// EscapeDOI codifica un DOI per l'uso nel percorso: le "/" restano separatori,
// ogni altro carattere speciale (#, ?, <, spazi...) viene codificato.
func EscapeDOI(doi string) string {
	parts := strings.Split(doi, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}

// APIArticle è la quota dell'Article Retrieval API (ScienceDirect).
const APIArticle = "sd_article"

// Article scarica il full text Elsevier di un DOI. accept: application/pdf
// oppure text/xml. 401/403 (HTTPError) = nessun entitlement; ErrNotFound =
// non presente su ScienceDirect.
func (c *Client) Article(ctx context.Context, doi, accept string) ([]byte, error) {
	return c.do(ctx, APIArticle, "/content/article/doi/"+EscapeDOI(doi), articleParams(accept), accept)
}

// ArticleTo è Article in streaming: il contenuto va a sink (vedi doStream).
func (c *Client) ArticleTo(ctx context.Context, doi, accept string, sink func(io.Reader) error) error {
	return c.doStream(ctx, APIArticle, "/content/article/doi/"+EscapeDOI(doi), articleParams(accept), accept, sink)
}

func articleParams(accept string) url.Values {
	v := url.Values{}
	if strings.Contains(accept, "xml") {
		v.Set("view", "FULL")
	}
	return v
}
