package export

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/xuri/excelize/v2"

	"github.com/guidocauli/scopuseye/internal/model"
)

// ---- JSON e CSL-JSON: un array scritto in streaming ----

type arrayW struct {
	w    io.Writer
	conv func(model.Document) any
	n    int
}

func (a *arrayW) Add(d model.Document) error {
	b, err := json.MarshalIndent(a.conv(d), "  ", "  ")
	if err != nil {
		return err
	}
	sep := ",\n  "
	if a.n == 0 {
		sep = "[\n  "
	}
	a.n++
	if _, err := io.WriteString(a.w, sep); err != nil {
		return err
	}
	_, err = a.w.Write(b)
	return err
}

func (a *arrayW) Close() error {
	end := "\n]\n"
	if a.n == 0 {
		end = "[]\n"
	}
	_, err := io.WriteString(a.w, end)
	return err
}

// cslItem converte un documento in un elemento CSL-JSON (Zotero, pandoc).
func cslItem(d model.Document) map[string]any {
	typ := map[string]string{"ar": "article-journal", "re": "article-journal", "le": "article-journal", "no": "article-journal",
		"sh": "article-journal", "er": "article-journal", "ed": "article-journal", "cp": "paper-conference", "ch": "chapter", "bk": "book"}[d.Subtype]
	if typ == "" {
		typ = "article"
	}
	it := map[string]any{"id": d.EID, "type": typ, "title": d.Title}
	var authors []map[string]string
	for _, a := range bibAuthors(d) {
		fam, giv := SplitName(a)
		au := map[string]string{"family": fam}
		if giv != "" {
			au["given"] = giv
		}
		authors = append(authors, au)
	}
	if len(authors) > 0 {
		it["author"] = authors
	}
	if d.Source != "" {
		it["container-title"] = d.Source
	}
	if parts := dateParts(d); len(parts) > 0 {
		it["issued"] = map[string]any{"date-parts": [][]int{parts}}
	}
	for k, v := range map[string]string{"DOI": d.DOI, "ISSN": d.ISSN, "abstract": d.Abstract} {
		if v != "" {
			it[k] = v
		}
	}
	if len(d.Keywords) > 0 {
		it["keyword"] = strings.Join(d.Keywords, ", ")
	}
	if d.CitedBy > 0 {
		it["note"] = fmt.Sprintf("Scopus EID %s; citato %d volte", d.EID, d.CitedBy)
	} else {
		it["note"] = "Scopus EID " + d.EID
	}
	return it
}

func dateParts(d model.Document) []int {
	var out []int
	for _, p := range strings.Split(d.CoverDate, "-") {
		n, err := strconv.Atoi(p)
		if err != nil || n <= 0 {
			break
		}
		out = append(out, n)
	}
	if len(out) == 0 && d.Year > 0 {
		out = []int{d.Year}
	}
	return out
}

// ---- Excel ----

const (
	xlsxMaxCell = 32767   // caratteri per cella
	xlsxMaxRows = 1048576 // righe per foglio
)

type xlsxW struct {
	w          io.Writer
	f          *excelize.File
	docs, refs *excelize.StreamWriter
	nDocs      int
	nRefs      int
}

func newXLSX(w io.Writer) (Writer, error) {
	f := excelize.NewFile()
	f.SetSheetName("Sheet1", "Documenti")
	if _, err := f.NewSheet("Riferimenti"); err != nil {
		return nil, err
	}
	docs, err := f.NewStreamWriter("Documenti")
	if err != nil {
		return nil, err
	}
	refs, err := f.NewStreamWriter("Riferimenti")
	if err != nil {
		return nil, err
	}
	bold, _ := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true}})
	head := func(sw *excelize.StreamWriter, cols []string) error {
		row := make([]any, len(cols))
		for i, c := range cols {
			row[i] = excelize.Cell{StyleID: bold, Value: c}
		}
		return sw.SetRow("A1", row)
	}
	if err := head(docs, csvHeader); err != nil {
		return nil, err
	}
	if err := head(refs, []string{"eid", "n", "titolo", "autori", "fonte", "anno", "sgr", "testo"}); err != nil {
		return nil, err
	}
	_ = docs.SetPanes(&excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"})
	return &xlsxW{w: w, f: f, docs: docs, refs: refs}, nil
}

func clipCell(s string) string {
	if len(s) <= xlsxMaxCell {
		return s
	}
	r := []rune(s)
	if len(r) > xlsxMaxCell-1 {
		r = r[:xlsxMaxCell-1]
	}
	return string(r) + "…"
}

func (x *xlsxW) Add(d model.Document) error {
	if x.nDocs+2 > xlsxMaxRows {
		return fmt.Errorf("oltre %d righe: troppe per Excel, usa csv o jsonl", xlsxMaxRows)
	}
	cols := csvRow(d, clipCell) // in Excel il testo resta testo: niente protezione con l'apostrofo
	row := make([]any, len(cols))
	for i, c := range cols {
		row[i] = c
	}
	row[7], row[8], row[15], row[16] = d.Year, d.CitedBy, len(d.Refs), d.Enriched // colonne numeriche
	x.nDocs++
	cellName, _ := excelize.CoordinatesToCellName(1, x.nDocs+1)
	if err := x.docs.SetRow(cellName, row); err != nil {
		return err
	}
	for _, r := range d.Refs {
		if x.nRefs+2 > xlsxMaxRows {
			return fmt.Errorf("oltre %d riferimenti: troppi per Excel, usa jsonl", xlsxMaxRows)
		}
		x.nRefs++
		cellName, _ := excelize.CoordinatesToCellName(1, x.nRefs+1)
		if err := x.refs.SetRow(cellName, []any{d.EID, r.Idx, clipCell(r.Title), clipCell(r.Authors), clipCell(r.Source), r.Year, r.SGR, clipCell(r.Text)}); err != nil {
			return err
		}
	}
	return nil
}

func (x *xlsxW) Close() error {
	defer x.f.Close()
	if err := x.docs.Flush(); err != nil {
		return err
	}
	if err := x.refs.Flush(); err != nil {
		return err
	}
	if x.nRefs == 0 {
		_ = x.f.DeleteSheet("Riferimenti")
	}
	_, err := x.f.WriteTo(x.w)
	return err
}
