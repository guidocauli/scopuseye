package store

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/guidocauli/scopuseye/internal/model"
)

func open(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func seed(t *testing.T, st *Store, n int, doi func(i int) string) int64 {
	t.Helper()
	id, err := st.CreateJob("t", "q", "STANDARD", "none", []PartSpec{{Label: "tutto", Query: "q"}})
	if err != nil {
		t.Fatal(err)
	}
	parts, _ := st.Parts(id)
	var docs []model.Document
	for i := 0; i < n; i++ {
		docs = append(docs, model.Document{EID: fmt.Sprintf("2-s2.0-%05d", i), DOI: doi(i), Title: fmt.Sprint("T", i)})
	}
	if _, err := st.SavePage(parts[0], docs, "", n, true); err != nil {
		t.Fatal(err)
	}
	return id
}

// L'esportazione a blocchi deve vedere ogni documento una sola volta, con i riferimenti.
func TestEachDocBatches(t *testing.T) {
	old := eachDocBatch
	eachDocBatch = 7
	defer func() { eachDocBatch = old }()
	st := open(t)
	job := seed(t, st, 50, func(i int) string { return fmt.Sprintf("10.1/%d", i) })
	st.SaveEnrichment("2-s2.0-00013", &model.Document{Abstract: "a", Refs: []model.Ref{{Idx: 1, Title: "r"}}}, 1)
	for _, f := range []DocFilter{{}, {JobID: job, WithRefs: true}} {
		seen := map[string]bool{}
		refs := 0
		err := st.EachDoc(f, func(d model.Document) error {
			if seen[d.EID] {
				t.Fatalf("documento ripetuto %s", d.EID)
			}
			seen[d.EID] = true
			refs += len(d.Refs)
			return nil
		})
		if err != nil || len(seen) != 50 {
			t.Fatalf("%+v: %d documenti, err %v", f, len(seen), err)
		}
		if f.WithRefs && refs != 1 {
			t.Fatalf("riferimenti: %d", refs)
		}
	}
	// multiplo esatto della dimensione del blocco
	eachDocBatch = 10
	n := 0
	st.EachDoc(DocFilter{}, func(model.Document) error { n++; return nil })
	if n != 50 {
		t.Fatalf("blocchi esatti: %d", n)
	}
}

func TestGetDocEmptyAndCase(t *testing.T) {
	st := open(t)
	seed(t, st, 3, func(i int) string {
		if i == 0 {
			return "" // senza DOI
		}
		return fmt.Sprintf("10.1016/J.X.%d", i)
	})
	for _, id := range []string{"", "  "} {
		if d, err := st.GetDoc(id, false); err != nil || d != nil {
			t.Fatalf("id %q: atteso nessun documento, ottenuto %+v", id, d)
		}
	}
	if d, _ := st.GetDoc("10.1016/j.x.2", false); d == nil || d.EID != "2-s2.0-00002" {
		t.Fatalf("DOI in minuscolo: %+v", d)
	}
	if d, _ := st.GetDoc("2-s2.0-00000", false); d == nil {
		t.Fatal("documento per EID")
	}
}

// Un database creato da una versione precedente (senza colonne di lease) si apre e migra.
func TestMigrateOldSchema(t *testing.T) {
	p := filepath.Join(t.TempDir(), "old.db")
	st, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`PRAGMA foreign_keys=OFF`, `DROP TABLE jobs`, `CREATE TABLE jobs(
  id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '', query TEXT NOT NULL,
  view TEXT NOT NULL DEFAULT 'STANDARD', split TEXT NOT NULL DEFAULT 'none', status TEXT NOT NULL DEFAULT 'pending',
  error TEXT NOT NULL DEFAULT '', resume_at INTEGER NOT NULL DEFAULT 0, created INTEGER NOT NULL, updated INTEGER NOT NULL)`} {
		if _, err := st.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	st.db.Exec(`INSERT INTO jobs(name,query,view,split,status,error,resume_at,created,updated) VALUES('v','q','STANDARD','none','running','',0,1,1)`)
	st.Close()
	st2, err := Open(p)
	if err != nil {
		t.Fatalf("migrazione: %v", err)
	}
	defer st2.Close()
	js, err := st2.ListJobs()
	if err != nil || len(js) != 1 || js[0].Status != "paused" {
		t.Fatalf("job dopo la migrazione: %+v %v", js, err)
	}
}
