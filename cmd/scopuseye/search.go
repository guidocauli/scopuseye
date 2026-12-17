package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/guidocauli/scopuseye/internal/engine"
	"github.com/guidocauli/scopuseye/internal/model"
	"github.com/guidocauli/scopuseye/internal/scopus"
)

func trunc(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func cmdSearch(ctx context.Context, args []string) error {
	fs, prof := newFlags("search")
	view := fs.String("view", "STANDARD", "STANDARD|COMPLETE")
	limit := fs.Int("limit", 25, "massimo di risultati (0 = tutti)")
	format := fs.String("f", "table", "table|jsonl|csv")
	countOnly := fs.Bool("count-only", false, "solo il numero di risultati (1 chiamata)")
	sortBy := fs.String("sort", "", "es. -citedby-count, -coverDate")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("search: serve esattamente una query (tra apici)")
	}
	a, err := openApp(*prof, true)
	if err != nil {
		return err
	}
	defer a.close()
	v := strings.ToUpper(*view)

	if *countOnly {
		page, _, err := a.client.Search(ctx, scopus.SearchParams{Query: pos[0], View: "STANDARD", Count: 1})
		if err != nil {
			return err
		}
		fmt.Println(page.Total)
		return nil
	}

	var out func(model.Document) error
	var done func()
	switch *format {
	case "jsonl":
		enc := json.NewEncoder(os.Stdout)
		out, done = func(d model.Document) error { return enc.Encode(d) }, func() {}
	case "csv":
		w := csv.NewWriter(os.Stdout)
		_ = w.Write([]string{"eid", "year", "cited_by", "creator", "title", "source", "doi"})
		out = func(d model.Document) error {
			return w.Write([]string{d.EID, fmt.Sprint(d.Year), fmt.Sprint(d.CitedBy), d.Creator, d.Title, d.Source, d.DOI})
		}
		done = w.Flush
	case "table":
		tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "EID\tANNO\tCIT\tAUTORE\tTITOLO\tFONTE")
		out = func(d model.Document) error {
			_, err := fmt.Fprintf(tw, "%s\t%d\t%d\t%s\t%s\t%s\n", d.EID, d.Year, d.CitedBy,
				trunc(d.Creator, 18), trunc(d.Title, 60), trunc(d.Source, 28))
			return err
		}
		done = func() { tw.Flush() }
	default:
		return fmt.Errorf("formato %q non valido", *format)
	}

	cursor, got, total := "*", 0, -1
	for {
		want := scopus.PageSize(v, 0)
		if *limit > 0 && *limit-got < want {
			want = *limit - got
		}
		page, _, err := a.client.Search(ctx, scopus.SearchParams{Query: pos[0], View: v, Count: want, Cursor: cursor, Sort: *sortBy})
		if err != nil {
			done()
			return err
		}
		total = page.Total
		for _, d := range page.Docs {
			if *limit > 0 && got >= *limit {
				break
			}
			if err := out(d); err != nil {
				return err
			}
			got++
		}
		if len(page.Docs) == 0 || page.NextCursor == "" || page.NextCursor == cursor ||
			(*limit > 0 && got >= *limit) || got >= page.Total {
			break
		}
		cursor = page.NextCursor
	}
	done()
	logf("%d risultati mostrati su %d totali", got, total)
	return nil
}

func quotaWeek(a *app, api string, def int) int {
	if q, ok := a.client.QuotaState(api); ok && q.Limit > 0 {
		return q.Limit
	}
	return def
}

func cmdEstimate(ctx context.Context, args []string) error {
	fs, prof := newFlags("estimate")
	view := fs.String("view", "STANDARD", "STANDARD|COMPLETE")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("estimate: serve esattamente una query")
	}
	a, err := openApp(*prof, true)
	if err != nil {
		return err
	}
	defer a.close()
	page, _, err := a.client.Search(ctx, scopus.SearchParams{Query: pos[0], View: "STANDARD", Count: 1})
	if err != nil {
		return err
	}
	v := strings.ToUpper(*view)
	e := engine.MakeEstimate(page.Total, v, quotaWeek(a, scopus.APISearch, 0), quotaWeek(a, scopus.APIAbstract, 0))
	fmt.Printf("risultati:        %d\n", e.Total)
	fmt.Printf("elenco (%s):  ~%d chiamate  = %.2f settimane di quota Search (%d/sett.)\n", v, e.SearchCalls, e.SearchWeeks, e.SearchQuotaWeek)
	fmt.Printf("arricchimento:    ~%d chiamate  = %.1f settimane di quota Abstract (%d/sett.)\n", e.EnrichCalls, e.EnrichWeeks, e.EnrichQuotaWeek)
	if n := e.QuotaNote(); n != "" {
		fmt.Println("nota:", n)
	}
	fmt.Println("(le quote reali si leggono dagli header; `scopuseye quota --refresh`)")
	if e.EnrichWeeks > 1 {
		fmt.Println("suggerimento: arricchire solo i documenti prioritari (enrich --min-cited N / --years A-B / --limit N)")
	}
	return nil
}

func cmdQuota(ctx context.Context, args []string) error {
	fs, prof := newFlags("quota")
	refresh := fs.Bool("refresh", false, "aggiorna con una chiamata di prova (1 unità di quota Search)")
	forget := fs.Bool("forget", false, "dimentica lo stato noto delle quote (es. quota rinnovata/aumentata)")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	a, err := openApp(*prof, true)
	if err != nil {
		return err
	}
	defer a.close()
	if *forget {
		if err := a.st.ForgetQuota(); err != nil {
			return err
		}
		fmt.Println("stato delle quote azzerato: la prossima chiamata lo rilegge dal server")
		return nil
	}
	if *refresh {
		if _, _, err := a.client.Search(ctx, scopus.SearchParams{Query: "TITLE(test)", View: "STANDARD", Count: 1}); err != nil {
			return err
		}
	}
	found := false
	for _, api := range []string{scopus.APISearch, scopus.APIAbstract, scopus.APIArticle} {
		q, ok := a.st.LoadQuota(api)
		if !ok {
			fmt.Printf("%-16s nessun dato (usa --refresh o esegui qualche richiesta)\n", api)
			continue
		}
		found = true
		reset := "?"
		if !q.Reset.IsZero() {
			reset = q.Reset.Local().Format("Mon 02 Jan 15:04") + fmt.Sprintf(" (tra %s)", time.Until(q.Reset).Round(time.Minute))
		}
		fmt.Printf("%-16s %d/%d rimaste, reset %s  [aggiornato %s]\n", api, q.Remaining, q.Limit, reset, q.Updated.Local().Format("15:04"))
	}
	_ = found
	return nil
}
