package engine

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func runJob(t *testing.T, e *Engine) int64 {
	t.Helper()
	id, err := NewJob(e.Store, "t", "TITLE(x)", "STANDARD", "none", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.RunJob(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	return id
}

// Un documento che fallisce sempre (500 o JSON rotto) non deve fermare
// un arricchimento massivo; resta da arricchire per il giro successivo.
func TestEnrichSkipsBrokenDocuments(t *testing.T) {
	m := newMock(t, 30)
	e, _ := setup(t, m)
	var logs []string
	e.Log = func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }
	e.Client.MaxRetries = 1
	m.AbsFail = map[string]bool{"2-s2.0-1029": true}   // il più citato: sarebbe il primo
	m.AbsBroken = map[string]bool{"2-s2.0-1020": true} // JSON non valido
	runJob(t, e)
	res, err := e.Enrich(context.Background(), EnrichOpts{Workers: 3})
	if err != nil {
		t.Fatalf("l'arricchimento si è fermato: %v", err)
	}
	// 1003 non esiste (non disponibile), 1029 e 1020 falliscono
	if res.Failed != 2 || res.OK != 27 || res.Unavailable != 1 || res.Remaining != 0 {
		t.Fatalf("esito: %+v", res)
	}
	if !strings.Contains(strings.Join(logs, "\n"), "2-s2.0-1029") {
		t.Fatal("errore del documento non registrato nel log")
	}
	// al giro successivo si ritentano solo i due falliti
	m.AbsFail, m.AbsBroken = nil, nil
	res, err = e.Enrich(context.Background(), EnrichOpts{})
	if err != nil || res.OK != 2 || res.Failed != 0 {
		t.Fatalf("secondo giro: %+v %v", res, err)
	}
}

// Molti errori di fila indicano un guasto generale: ci si ferma.
func TestEnrichStopsOnSystematicFailure(t *testing.T) {
	m := newMock(t, 40)
	e, _ := setup(t, m)
	e.Client.MaxRetries = 0
	runJob(t, e)
	m.AbsFail = map[string]bool{}
	for i := 0; i < 40; i++ {
		m.AbsFail[fmt.Sprintf("2-s2.0-%d", 1000+i)] = true
	}
	res, err := e.Enrich(context.Background(), EnrichOpts{Workers: 1})
	if err == nil || !strings.Contains(err.Error(), "errori consecutivi") {
		t.Fatalf("atteso arresto per errori consecutivi: %v", err)
	}
	if res.Failed != maxConsecutiveFailures || res.OK != 0 {
		t.Fatalf("esito: %+v", res)
	}
}

// 403 riguarda tutta l'esecuzione: arresto immediato.
func TestEnrichStopsOnForbidden(t *testing.T) {
	m := newMock(t, 10)
	e, _ := setup(t, m)
	runJob(t, e)
	m.Forbidden = true
	res, err := e.Enrich(context.Background(), EnrichOpts{Workers: 1})
	if err == nil || !strings.Contains(err.Error(), "403") || res.Failed != 0 {
		t.Fatalf("atteso arresto per 403: %+v %v", res, err)
	}
}

func TestFileNameNoCollisions(t *testing.T) {
	if got := FileName("10.1016/j.cell.2020.01.001"); got != "10.1016_j.cell.2020.01.001" {
		t.Fatalf("DOI comune: nome cambiato in %q", got)
	}
	if FileName("10.1016/J.Cell.2020") != FileName("10.1016/j.cell.2020") {
		t.Fatal("i DOI non distinguono maiuscole e minuscole: stesso file atteso")
	}
	seen := map[string]string{}
	long := strings.Repeat("x", 200)
	for _, d := range []string{"10.1000/a/b", "10.1000/a_b", "10.1000/a:b", "10.1000/a b", "10.1007/978-3-030-1_7",
		"10.1000/" + long + "1", "10.1000/" + long + "2", "10.1000/..x", "10.1000/x"} {
		n := FileName(d)
		if len(n) > 150 {
			t.Errorf("%q: nome troppo lungo (%d)", d, len(n))
		}
		if strings.ContainsAny(n, "/\\:") {
			t.Errorf("%q: carattere non sicuro in %q", d, n)
		}
		if prev, ok := seen[n]; ok {
			t.Errorf("collisione: %q e %q -> %q", prev, d, n)
		}
		seen[n] = d
	}
}
