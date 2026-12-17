package store

import (
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/guidocauli/scopuseye/internal/model"
)

func TestUpdateJobDefResetsPartsAndDocs(t *testing.T) {
	st := open(t)
	id := seed(t, st, 5, func(int) string { return "" })
	name, out, formats := "nuovo", "/tmp/x", []string{"csv", "ris"}
	// solo nome, cartella e formati: dati e stato invariati
	if err := st.UpdateJob(id, JobUpdate{Name: &name, OutputDir: &out, Formats: &formats}); err != nil {
		t.Fatal(err)
	}
	j, _ := st.GetJob(id)
	if j.Name != "nuovo" || j.OutputDir != "/tmp/x" || len(j.ExportFormats) != 2 || j.Fetched != 5 {
		t.Fatalf("modifica semplice: %+v", j)
	}
	if s, _ := st.Stats(id); s.Docs != 5 {
		t.Fatalf("documenti del job persi: %d", s.Docs)
	}
	// nuova definizione: parti sostituite, job vuoto, documenti ancora in archivio
	def := &JobDef{Query: "q2", View: "COMPLETE", Split: "year", Parts: []PartSpec{{"2020", "q2 AND PUBYEAR IS 2020"}, {"2021", "q2 AND PUBYEAR IS 2021"}}}
	if err := st.UpdateJob(id, JobUpdate{Def: def}); err != nil {
		t.Fatal(err)
	}
	j, _ = st.GetJob(id)
	if j.Query != "q2" || j.View != "COMPLETE" || j.Parts != 2 || j.Fetched != 0 || j.Status != "pending" || j.YearFrom != 2020 || j.YearTo != 2021 {
		t.Fatalf("nuova definizione: %+v", j)
	}
	if s, _ := st.Stats(id); s.Docs != 0 {
		t.Fatalf("il job dovrebbe essere vuoto: %d", s.Docs)
	}
	if s, _ := st.Stats(0); s.Docs != 5 {
		t.Fatalf("i documenti devono restare nell'archivio: %d", s.Docs)
	}
	// in esecuzione: la definizione non si cambia, il nome sì
	st.ForceLease(id, "altro", time.Minute)
	if err := st.UpdateJob(id, JobUpdate{Def: def}); !errors.Is(err, ErrJobBusy) {
		t.Fatalf("atteso ErrJobBusy, ottenuto %v", err)
	}
	name = "ancora"
	if err := st.UpdateJob(id, JobUpdate{Name: &name}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateJob(999, JobUpdate{Name: &name}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("job inesistente: %v", err)
	}
}

func TestResetJobKeepsDocs(t *testing.T) {
	st := open(t)
	id := seed(t, st, 3, func(int) string { return "" })
	if err := st.SetJobStatus(id, "done", "", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := st.ResetJob(id); err != nil {
		t.Fatal(err)
	}
	j, _ := st.GetJob(id)
	ps, _ := st.Parts(id)
	if j.Status != "pending" || ps[0].Done || ps[0].Fetched != 0 || ps[0].Cursor != "" || ps[0].Total != -1 {
		t.Fatalf("reset: %+v %+v", j, ps[0])
	}
	if s, _ := st.Stats(id); s.Docs != 3 {
		t.Fatalf("i documenti del job devono restare: %d", s.Docs)
	}
	// ritrovare gli stessi documenti non li duplica
	if _, err := st.SavePage(ps[0], []model.Document{{EID: "2-s2.0-00000"}}, "", 3, true); err != nil {
		t.Fatal(err)
	}
	if s, _ := st.Stats(id); s.Docs != 3 {
		t.Fatalf("duplicati: %d", s.Docs)
	}
	st.ForceLease(id, "altro", time.Minute)
	if err := st.ResetJob(id); !errors.Is(err, ErrJobBusy) {
		t.Fatalf("atteso ErrJobBusy: %v", err)
	}
	if err := st.ResetJob(999); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("job inesistente: %v", err)
	}
}

func TestDocSortKeys(t *testing.T) {
	st := open(t)
	id, _ := st.CreateJob("t", "q", "STANDARD", "none", []PartSpec{{Label: "tutto", Query: "q"}})
	ps, _ := st.Parts(id)
	docs := []model.Document{
		{EID: "e1", Title: "beta", Creator: "Rossi", Year: 2020, CitedBy: 5, Source: "Z"},
		{EID: "e2", Title: "Alfa", Creator: "", Year: 0, CitedBy: 9, Source: ""},
		{EID: "e3", Title: "gamma", Creator: "bianchi", Year: 2018, CitedBy: 1, Source: "a"},
	}
	if _, err := st.SavePage(ps[0], docs, "", 3, true); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"":         "e2e1e3",
		"cited":    "e3e1e2",
		"title":    "e2e1e3",
		"-title":   "e3e1e2",
		"year":     "e3e1e2", // anno sconosciuto in fondo
		"-year":    "e1e3e2",
		"creator":  "e3e1e2", // senza maiuscole/minuscole, vuoti in fondo
		"-creator": "e1e3e2",
		"source":   "e3e1e2",
		"eid":      "e1e2e3",
		"-eid":     "e3e2e1",
	}
	for key, want := range cases {
		got, _, err := st.QueryDocs(DocQuery{Sort: key, Limit: 10})
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		s := ""
		for _, d := range got {
			s += d.EID
		}
		if s != want {
			t.Errorf("ordine %q: %s, atteso %s", key, s, want)
		}
	}
	for _, k := range SortKeys {
		for _, p := range []string{"", "-"} {
			if _, _, err := st.QueryDocs(DocQuery{Sort: p + k, Limit: 1}); err != nil {
				t.Errorf("%s%s: %v", p, k, err)
			}
		}
	}
	if _, _, err := st.QueryDocs(DocQuery{Sort: "x; DROP TABLE"}); err == nil {
		t.Fatal("chiave non valida accettata")
	}
}
