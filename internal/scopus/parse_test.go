package scopus

import "testing"

func TestParseSearchEmptyAndMixedTypes(t *testing.T) {
	empty := `{"search-results":{"opensearch:totalResults":"0","entry":[{"@_fa":"true","error":"Result set was empty"}]}}`
	p, err := ParseSearch([]byte(empty))
	if err != nil || p.Total != 0 || len(p.Docs) != 0 {
		t.Fatalf("p=%+v err=%v", p, err)
	}
	// totalResults numerico, affiliation singola, author singolo, openaccessFlag booleano
	body := `{"search-results":{"opensearch:totalResults":2,"cursor":{"@next":"AoE"},"entry":[
	 {"eid":"2-s2.0-5","dc:title":"A","citedby-count":"7","prism:coverDate":"2019-12-31","openaccessFlag":true,
	  "affiliation":{"affilname":"X","affiliation-country":"Italy"},"author":{"authname":"Rossi M.","authid":"1"},
	  "authkeywords":"uno | due|tre"},
	 {"dc:identifier":"SCOPUS_ID:9","dc:title":"B"}]}}`
	p, err = ParseSearch([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if p.Total != 2 || p.NextCursor != "AoE" || len(p.Docs) != 2 {
		t.Fatalf("%+v", p)
	}
	a := p.Docs[0]
	if a.CitedBy != 7 || a.Year != 2019 || !a.OpenAccess || len(a.Affils) != 1 || len(a.Authors) != 1 || len(a.Keywords) != 3 {
		t.Fatalf("%+v", a)
	}
	if p.Docs[1].EID != "2-s2.0-9" {
		t.Fatalf("EID ricavato da SCOPUS_ID: %q", p.Docs[1].EID)
	}
	if _, err := ParseSearch([]byte(`{"foo":1}`)); err == nil {
		t.Fatal("risposta senza search-results accettata")
	}
	if _, err := ParseSearch([]byte(`non json`)); err == nil {
		t.Fatal("JSON non valido accettato")
	}
}

func TestParseAbstractNoRefs(t *testing.T) {
	body := `{"abstracts-retrieval-response":{"coredata":{"eid":"2-s2.0-1","dc:title":"T","dc:description":"abs"},"item":{"bibrecord":{"tail":null}}}}`
	d, err := ParseAbstract([]byte(body))
	if err != nil || d.Abstract != "abs" || len(d.Refs) != 0 || d.Enriched != 1 {
		t.Fatalf("%+v %v", d, err)
	}
}

func TestEscapeDOI(t *testing.T) {
	cases := map[string]string{
		"10.1016/j.cell.2020.01.001":    "10.1016/j.cell.2020.01.001",
		"10.1002/(SICI)1097-4571#a":     "10.1002/%28SICI%291097-4571%23a",
		"10.1/a b?c":                    "10.1/a%20b%3Fc",
		"10.1016/S0140-6736(20)30183-5": "10.1016/S0140-6736%2820%2930183-5",
	}
	for in, want := range cases {
		if got := EscapeDOI(in); got != want {
			t.Errorf("EscapeDOI(%q) = %q, atteso %q", in, got, want)
		}
	}
}
