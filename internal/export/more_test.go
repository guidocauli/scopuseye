package export

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"

	"github.com/guidocauli/scopuseye/internal/model"
)

var sampleDocs = []model.Document{
	{EID: "2-s2.0-1", DOI: "10.1016/x", Title: "=Primo", Creator: "Rossi M.", Source: "Nature", CoverDate: "2021-03-05", Year: 2021,
		CitedBy: 12, Subtype: "ar", Abstract: strings.Repeat("a", 40000), Keywords: []string{"k1", "k2"},
		Authors: []model.Author{{Name: "Rossi M."}, {Name: "van der Berg J.A."}},
		Refs:    []model.Ref{{Idx: 1, Title: "R1"}, {Idx: 2, Title: "R2"}}, Enriched: 1},
	{EID: "2-s2.0-2", Title: "Secondo", Year: 2020, Subtype: "cp"},
}

func writeFmt(t *testing.T, f string, docs []model.Document) []byte {
	t.Helper()
	var b bytes.Buffer
	w, err := New(f, &b)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range docs {
		if err := w.Add(d); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestFormatsRegistry(t *testing.T) {
	for _, f := range Formats {
		if Canonical(f) != f || Ext(f) == "" || ContentType(f) == "application/octet-stream" || Describe(f) == "" {
			t.Errorf("formato %s incompleto", f)
		}
	}
	if Canonical("BIB") != "bibtex" || Canonical("Excel") != "xlsx" || Canonical("pdf") != "" || Ext("csljson") != "csl.json" {
		t.Fatal("alias o estensioni")
	}
}

func TestJSONArrayAndEmpty(t *testing.T) {
	var docs []model.Document
	if err := json.Unmarshal(writeFmt(t, "json", sampleDocs), &docs); err != nil || len(docs) != 2 || len(docs[0].Refs) != 2 {
		t.Fatalf("json: %v %d", err, len(docs))
	}
	if strings.TrimSpace(string(writeFmt(t, "json", nil))) != "[]" {
		t.Fatal("array vuoto")
	}
}

func TestCSLJSON(t *testing.T) {
	var items []map[string]any
	if err := json.Unmarshal(writeFmt(t, "csljson", sampleDocs), &items); err != nil || len(items) != 2 {
		t.Fatalf("csl: %v", err)
	}
	it := items[0]
	if it["type"] != "article-journal" || it["DOI"] != "10.1016/x" || it["container-title"] != "Nature" {
		t.Fatalf("campi: %v", it)
	}
	dp := it["issued"].(map[string]any)["date-parts"].([]any)[0].([]any)
	if len(dp) != 3 || dp[0].(float64) != 2021 || dp[2].(float64) != 5 {
		t.Fatalf("data: %v", dp)
	}
	au := it["author"].([]any)[1].(map[string]any)
	if au["family"] != "van der Berg" || au["given"] != "J.A." {
		t.Fatalf("autore: %v", au)
	}
	if items[1]["type"] != "paper-conference" {
		t.Fatal("tipo conferenza")
	}
}

func TestTSV(t *testing.T) {
	r := csv.NewReader(bytes.NewReader(writeFmt(t, "tsv", sampleDocs)))
	r.Comma = '\t'
	recs, err := r.ReadAll()
	if err != nil || len(recs) != 3 || recs[1][2] != "'=Primo" {
		t.Fatalf("tsv: %v %v", err, recs[1][:3])
	}
}

func TestXLSX(t *testing.T) {
	b := writeFmt(t, "xlsx", sampleDocs)
	f, err := excelize.OpenReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rows, _ := f.GetRows("Documenti")
	if len(rows) != 3 || rows[1][2] != "=Primo" || rows[0][0] != "eid" {
		t.Fatalf("righe: %d %v", len(rows), rows[1][:3])
	}
	if f, _ := f.GetCellFormula("Documenti", "C2"); f != "" {
		t.Fatal("il titolo è diventato una formula")
	}
	if n := len([]rune(rows[1][14])); n > xlsxMaxCell {
		t.Fatalf("abstract oltre il limite di Excel: %d", n)
	}
	if v, _ := f.GetCellType("Documenti", "I2"); v != excelize.CellTypeNumber && v != excelize.CellTypeUnset {
		t.Fatalf("citazioni non numeriche: %v", v)
	}
	refs, _ := f.GetRows("Riferimenti")
	if len(refs) != 3 || refs[2][2] != "R2" {
		t.Fatalf("riferimenti: %v", refs)
	}
	// senza riferimenti il foglio non c'è
	g, _ := excelize.OpenReader(bytes.NewReader(writeFmt(t, "xlsx", sampleDocs[1:])))
	defer g.Close()
	for _, s := range g.GetSheetList() {
		if s == "Riferimenti" {
			t.Fatal("foglio Riferimenti vuoto presente")
		}
	}
}
