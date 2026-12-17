package export

import (
	"bytes"
	"encoding/csv"
	"strings"
	"testing"

	"github.com/guidocauli/scopuseye/internal/model"
)

func TestBibtexDOIVerbatim(t *testing.T) {
	var b bytes.Buffer
	w, _ := New("bibtex", &b)
	w.Add(model.Document{EID: "e", Title: "T ~ x^2", DOI: "10.1007/978-3-030-12345-6_7", Year: 2020, Creator: "Rossi M."})
	out := b.String()
	if !strings.Contains(out, "doi = {10.1007/978-3-030-12345-6_7}") {
		t.Fatalf("DOI alterato:\n%s", out)
	}
	if !strings.Contains(out, `\textasciitilde{}`) || !strings.Contains(out, `\textasciicircum{}`) {
		t.Fatalf("~ e ^ non protetti:\n%s", out)
	}
}

func TestBibtexKeysNeverRepeat(t *testing.T) {
	var b bytes.Buffer
	w, _ := New("bibtex", &b)
	for i := 0; i < 800; i++ {
		w.Add(model.Document{EID: "e", Title: "T", Year: 2020, Creator: "Rossi M."})
	}
	keys := map[string]bool{}
	for _, l := range strings.Split(b.String(), "\n") {
		if strings.HasPrefix(l, "@") {
			k := l[strings.Index(l, "{")+1 : len(l)-1]
			if keys[k] {
				t.Fatalf("chiave ripetuta %q", k)
			}
			keys[k] = true
		}
	}
	if len(keys) != 800 || !keys["Rossi2020"] || !keys["Rossi2020z"] || !keys["Rossi2020aa"] {
		t.Fatalf("chiavi: %d", len(keys))
	}
	if suffix(0) != "a" || suffix(25) != "z" || suffix(26) != "aa" || suffix(701) != "zz" || suffix(702) != "aaa" {
		t.Fatal("suffissi")
	}
}

func TestCSVFormulaInjection(t *testing.T) {
	var b bytes.Buffer
	w, _ := New("csv", &b)
	w.Add(model.Document{EID: "e", Title: "=HYPERLINK(\"http://x\")", Abstract: "+1 risultato", Creator: "-x", Source: "@s", DOI: "10.1/x"})
	w.Close()
	recs, err := csv.NewReader(&b).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	row := recs[1]
	for _, v := range []string{row[2], row[3], row[4], row[14]} {
		if !strings.HasPrefix(v, "'") {
			t.Errorf("cella non neutralizzata: %q", v)
		}
	}
	if row[1] != "10.1/x" || row[0] != "e" {
		t.Fatal("campi identificativi alterati")
	}
}
