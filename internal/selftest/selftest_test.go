package selftest

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/guidocauli/scopuseye/internal/mockscopus"
	"github.com/guidocauli/scopuseye/internal/oa"
	"github.com/guidocauli/scopuseye/internal/scopus"
)

func clients(t *testing.T, n int) (*mockscopus.Mock, *scopus.Client, *oa.Client) {
	m := mockscopus.New(n)
	t.Cleanup(m.Close)
	m.SearchLimit, m.AbsLimit = 1000, 1000
	c := scopus.New(m.URL, "KEY", "", 1000)
	c.BackoffBase = time.Millisecond
	o := oa.New(m.URL+"/unpaywall/v2", "x@example.org")
	o.HostGap = time.Millisecond
	return m, c, o
}

func byName(steps []Step) map[string]Step {
	out := map[string]Step{}
	for _, s := range steps {
		out[s.Name] = s
	}
	return out
}

func TestSelftestAllGood(t *testing.T) {
	_, c, o := clients(t, 40)
	dir := t.TempDir()
	var seen int
	steps := Run(context.Background(), c, o, Opts{Query: "TITLE(x)", SaveDir: dir}, func(Step) { seen++ })
	if Failed(steps) || seen != len(steps) || len(steps) != 5 {
		t.Fatalf("%+v", steps)
	}
	m := byName(steps)
	for _, n := range []string{"Scopus Search", "Lettura dei record", "Abstract Retrieval", "Full text Elsevier", "Unpaywall (open access)"} {
		if m[n].Status != OK {
			t.Errorf("%s: %+v", n, m[n])
		}
	}
	for _, f := range []string{"search-count.json", "search-page.json", "abstract.json"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("risposta grezza %s non salvata", f)
		}
	}
}

func TestSelftestForbidden(t *testing.T) {
	m, c, o := clients(t, 5)
	m.Forbidden = true
	steps := Run(context.Background(), c, o, Opts{}, nil)
	if !Failed(steps) || steps[0].Status != Fail || len(steps) != 1 {
		t.Fatalf("%+v", steps)
	}
}

func TestSelftestNoClientAndNoEmail(t *testing.T) {
	if s := Run(context.Background(), nil, nil, Opts{}, nil); !Failed(s) {
		t.Fatal("senza client deve fallire")
	}
	_, c, _ := clients(t, 10)
	steps := Run(context.Background(), c, nil, Opts{Query: "TITLE(x)"}, nil)
	if byName(steps)["Unpaywall (open access)"].Status != Skip || Failed(steps) {
		t.Fatalf("%+v", steps)
	}
}

// Il full text non autorizzato è un avviso, non un errore.
func TestSelftestNoEntitlement(t *testing.T) {
	_, c, o := clients(t, 10)
	steps := Run(context.Background(), c, o, Opts{Query: "TITLE(x)", DOI: "10.1016/t2"}, nil) // i%4==2: 403 nel simulatore
	if s := byName(steps)["Full text Elsevier"]; s.Status != Warn {
		t.Fatalf("%+v", s)
	}
}
