package export

import (
	"bytes"
	"encoding/csv"
	"strings"
	"testing"

	"github.com/guidocauli/scopuseye/internal/model"
)

func TestSplitName(t *testing.T) {
	cases := []struct{ in, last, ini string }{
		{"Smith J.", "Smith", "J."},
		{"Smith J.A.", "Smith", "J.A."},
		{"van der Berg J.A.", "van der Berg", "J.A."},
		{"Rossi M.-C.", "Rossi", "M.-C."},
		{"Smith, John", "Smith", "John"},
		{"Plato", "Plato", ""},
		{"De Luca G. M.", "De Luca", "G. M."},
	}
	for _, c := range cases {
		l, i := SplitName(c.in)
		if l != c.last || i != c.ini {
			t.Errorf("SplitName(%q) = %q,%q; atteso %q,%q", c.in, l, i, c.last, c.ini)
		}
	}
}

func sample() []model.Document {
	return []model.Document{
		{EID: "2-s2.0-1", Title: "Genes & {Proteins}: 100% _test_", Creator: "Rossi M.", Source: "J. of Tests", Year: 2021,
			DOI: "10.1/x", Subtype: "ar", Keywords: []string{"dna", "rna"}, CoverDate: "2021-03-01",
			Authors:  []model.Author{{Name: "Rossi M."}, {Name: "van der Berg J.A."}},
			Abstract: "Riga uno,\n\"citazione\", riga due"},
		{EID: "2-s2.0-2", Title: "Altro", Creator: "Rossi M.", Year: 2021, Subtype: "cp", Source: "Conf"},
		{EID: "2-s2.0-3", Title: "Senza autore", Subtype: "xx"},
	}
}

func run(t *testing.T, format string) string {
	t.Helper()
	var b bytes.Buffer
	w, err := New(format, &b)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range sample() {
		if err := w.Add(d); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestBibTeX(t *testing.T) {
	out := run(t, "bibtex")
	for _, want := range []string{
		"@article{Rossi2021,", "@inproceedings{Rossi2021a,", "@misc{anonnd,",
		`title = {{Genes \& \{Proteins\}: 100\% \_test\_}}`,
		"author = {Rossi, M. and van der Berg, J.A.}",
		"journal = {J. of Tests}", "booktitle = {Conf}", "doi = {10.1/x}",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("manca %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\n\n\n") || strings.Count(out, "@") != 3 {
		t.Errorf("struttura inattesa:\n%s", out)
	}
	if strings.Contains(out, "Riga uno,\n") {
		t.Error("newline non neutralizzati nell'abstract")
	}
}

func TestRIS(t *testing.T) {
	out := run(t, "ris")
	if strings.Count(out, "ER  - ") != 3 || !strings.Contains(out, "TY  - JOUR") ||
		!strings.Contains(out, "TY  - CONF") || !strings.Contains(out, "TY  - GEN") ||
		!strings.Contains(out, "AU  - van der Berg, J.A.") || !strings.Contains(out, "DA  - 2021/03/01") ||
		!strings.Contains(out, "KW  - dna") {
		t.Errorf("RIS inatteso:\n%s", out)
	}
	if strings.Contains(out, "AB  - Riga uno,\n") {
		t.Error("newline nell'abstract")
	}
}

func TestCSVRoundTrip(t *testing.T) {
	recs, err := csv.NewReader(strings.NewReader(run(t, "csv"))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 4 {
		t.Fatalf("righe = %d", len(recs))
	}
	col := map[string]int{}
	for i, h := range recs[0] {
		col[h] = i
	}
	if got := recs[1][col["abstract"]]; got != "Riga uno,\n\"citazione\", riga due" {
		t.Errorf("abstract non preservato: %q", got)
	}
	if recs[1][col["authors"]] != "Rossi M.; van der Berg J.A." || recs[2][col["authors"]] != "Rossi M." {
		t.Errorf("autori: %q / %q", recs[1][col["authors"]], recs[2][col["authors"]])
	}
}

func TestJSONLAndUnknown(t *testing.T) {
	out := run(t, "jsonl")
	if strings.Count(out, "\n") != 3 {
		t.Errorf("jsonl: %q", out)
	}
	if _, err := New("xml", &bytes.Buffer{}); err == nil {
		t.Error("formato sconosciuto accettato")
	}
}
