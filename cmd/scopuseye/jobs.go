package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/guidocauli/scopuseye/internal/engine"
	"github.com/guidocauli/scopuseye/internal/export"
	"github.com/guidocauli/scopuseye/internal/model"
	"github.com/guidocauli/scopuseye/internal/service"
	"github.com/guidocauli/scopuseye/internal/store"
)

func parseYears(s string) (int, int, error) {
	if s == "" {
		return 0, 0, nil
	}
	a, b, found := strings.Cut(s, "-")
	from, err := strconv.Atoi(strings.TrimSpace(a))
	if err != nil {
		return 0, 0, fmt.Errorf("--years %q non valido (es. 2015-2024)", s)
	}
	to := from
	if found {
		if to, err = strconv.Atoi(strings.TrimSpace(b)); err != nil {
			return 0, 0, fmt.Errorf("--years %q non valido (es. 2015-2024)", s)
		}
	}
	if to < from {
		return 0, 0, fmt.Errorf("--years %q: intervallo invertito", s)
	}
	return from, to, nil
}

func jobID(s string) (int64, error) {
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("id job %q non valido", s)
	}
	return id, nil
}

func cmdJob(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("job: sottocomando richiesto (new|list|status|run|rm)")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "new":
		return jobNew(ctx, rest)
	case "list":
		fs, prof := newFlags("job list")
		if _, err := parse(fs, rest); err != nil {
			return err
		}
		a, err := openApp(*prof, false)
		if err != nil {
			return err
		}
		defer a.close()
		jobs, err := a.st.ListJobs()
		if err != nil {
			return err
		}
		tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tNOME\tSTATO\tPARTI\tSCARICATI\tTOTALE\tQUERY")
		for _, j := range jobs {
			fmt.Fprintf(tw, "%d\t%s\t%s\t%d/%d\t%d\t%d\t%s\n", j.ID, trunc(j.Name, 20), j.Status, j.PartsDone, j.Parts,
				j.Fetched, j.Total, trunc(j.Query, 50))
		}
		return tw.Flush()
	case "status":
		fs, prof := newFlags("job status")
		pos, err := parse(fs, rest)
		if err != nil || len(pos) != 1 {
			return errors.New("job status <id>")
		}
		id, err := jobID(pos[0])
		if err != nil {
			return err
		}
		a, err := openApp(*prof, false)
		if err != nil {
			return err
		}
		defer a.close()
		j, err := a.st.GetJob(id)
		if err != nil {
			return err
		}
		if j == nil {
			return fmt.Errorf("job %d inesistente", id)
		}
		fmt.Printf("job %d  %s\nquery:  %s\nvista:  %s   split: %s\nstato:  %s", j.ID, j.Name, j.Query, j.View, j.Split, j.Status)
		if !j.ResumeAt.IsZero() {
			fmt.Printf("  (riprendibile dal %s)", j.ResumeAt.Local().Format("Mon 02 Jan 15:04"))
		}
		fmt.Println()
		if j.Error != "" {
			fmt.Println("nota:  ", j.Error)
		}
		if j.OutputDir != "" {
			fmt.Println("output:", j.OutputDir)
		} else {
			fmt.Println("output:", a.cfg.FilesDir(), "(predefinita)")
		}
		st, _ := a.st.Stats(j.ID)
		fmt.Printf("documenti: %d (arricchiti %d, non disponibili %d)\n", st.Docs, st.Enriched, st.Unavailable)
		parts, _ := a.st.Parts(j.ID)
		tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "PARTE\tSCARICATI\tTOTALE\tFATTO")
		for _, p := range parts {
			tot := "?"
			if p.Total >= 0 {
				tot = strconv.Itoa(p.Total)
			}
			fmt.Fprintf(tw, "%s\t%d\t%s\t%v\n", p.Label, p.Fetched, tot, p.Done)
		}
		return tw.Flush()
	case "run":
		fs, prof := newFlags("job run")
		wait := fs.Bool("wait", false, "a quota esaurita attende il reset")
		pos, err := parse(fs, rest)
		if err != nil || len(pos) != 1 {
			return errors.New("job run <id> [--wait]")
		}
		id, err := jobID(pos[0])
		if err != nil {
			return err
		}
		a, err := openApp(*prof, true)
		if err != nil {
			return err
		}
		defer a.close()
		return a.engine(*wait).RunJob(ctx, id)
	case "dir":
		fs, prof := newFlags("job dir")
		pos, err := parse(fs, rest)
		if err != nil || len(pos) < 1 || len(pos) > 2 {
			return errors.New("job dir <id> [cartella]  (senza cartella: torna alla predefinita)")
		}
		id, err := jobID(pos[0])
		if err != nil {
			return err
		}
		a, err := openApp(*prof, false)
		if err != nil {
			return err
		}
		defer a.close()
		dir := ""
		if len(pos) == 2 {
			if dir, err = absDir(pos[1]); err != nil {
				return err
			}
		}
		d, err := setOutputDir(ctx, a, id, dir)
		if err != nil {
			return err
		}
		if d == "" {
			fmt.Printf("job %d: cartella di output predefinita (%s)\n", id, a.cfg.FilesDir())
		} else {
			fmt.Printf("job %d: cartella di output %s (i file già scaricati restano dove sono)\n", id, d)
		}
		return nil
	case "rm":
		fs, prof := newFlags("job rm")
		pos, err := parse(fs, rest)
		if err != nil || len(pos) != 1 {
			return errors.New("job rm <id>")
		}
		id, err := jobID(pos[0])
		if err != nil {
			return err
		}
		a, err := openApp(*prof, false)
		if err != nil {
			return err
		}
		defer a.close()
		if err := a.st.DeleteJob(id); err != nil {
			return err
		}
		fmt.Println("job", id, "eliminato (i documenti restano nel database)")
		return nil
	}
	return fmt.Errorf("job: sottocomando %q sconosciuto", sub)
}

// absDir rende assoluta una cartella data da riga di comando (~ ammesso).
func absDir(d string) (string, error) {
	if strings.HasPrefix(d, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			d = filepath.Join(h, d[2:])
		}
	}
	return filepath.Abs(d)
}

// setOutputDir applica la stessa validazione del servizio (crea la cartella).
func setOutputDir(ctx context.Context, a *app, id int64, dir string) (string, error) {
	svc := service.New(a.st, nil, nil, a.cfg.FilesDir())
	defer svc.Close()
	return svc.SetJobOutputDir(ctx, id, dir)
}

func jobNew(ctx context.Context, args []string) error {
	fs, prof := newFlags("job new")
	name := fs.String("name", "", "nome del job")
	view := fs.String("view", "STANDARD", "STANDARD|COMPLETE")
	split := fs.String("split", "none", "none|year")
	years := fs.String("years", "", "intervallo anni per --split year (es. 2015-2024)")
	run := fs.Bool("run", false, "esegue subito")
	wait := fs.Bool("wait", false, "con --run: attende il reset della quota")
	out := fs.String("out", "", "cartella di output del job (full text ed export); default <data_dir>/files")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("job new: serve esattamente una query (tra apici)")
	}
	from, to, err := parseYears(*years)
	if err != nil {
		return err
	}
	a, err := openApp(*prof, *run)
	if err != nil {
		return err
	}
	defer a.close()
	outDir := ""
	if *out != "" {
		if outDir, err = absDir(*out); err != nil {
			return err
		}
	}
	id, err := engine.NewJob(a.st, *name, pos[0], *view, *split, from, to)
	if err != nil {
		return err
	}
	if outDir != "" {
		if outDir, err = setOutputDir(ctx, a, id, outDir); err != nil {
			_ = a.st.DeleteJob(id)
			return err
		}
		fmt.Println("creato job", id, "- output in", outDir)
	} else {
		fmt.Println("creato job", id)
	}
	if *run {
		return a.engine(*wait).RunJob(ctx, id)
	}
	return nil
}

func cmdEnrich(ctx context.Context, args []string) error {
	fs, prof := newFlags("enrich")
	job := fs.Int64("job", 0, "limita a un job")
	minCited := fs.Int("min-cited", 0, "solo documenti con almeno N citazioni")
	years := fs.String("years", "", "solo anni A-B")
	limit := fs.Int("limit", 0, "massimo di chiamate in questa esecuzione")
	workers := fs.Int("workers", 4, "richieste parallele")
	wait := fs.Bool("wait", false, "a quota esaurita attende il reset")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	from, to, err := parseYears(*years)
	if err != nil {
		return err
	}
	a, err := openApp(*prof, true)
	if err != nil {
		return err
	}
	defer a.close()
	res, err := a.engine(*wait).Enrich(ctx, engine.EnrichOpts{JobID: *job, MinCited: *minCited,
		YearFrom: from, YearTo: to, Limit: *limit, Workers: *workers})
	fmt.Printf("arricchiti: %d, non disponibili: %d, errori: %d, rimasti: %d\n", res.OK, res.Unavailable, res.Failed, res.Remaining)
	return err
}

func cmdStats(args []string) error {
	fs, prof := newFlags("stats")
	job := fs.Int64("job", 0, "limita a un job")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	a, err := openApp(*prof, false)
	if err != nil {
		return err
	}
	defer a.close()
	st, err := a.st.Stats(*job)
	if err != nil {
		return err
	}
	fmt.Printf("documenti %d, arricchiti %d, non disponibili %d, riferimenti %d\n", st.Docs, st.Enriched, st.Unavailable, st.Refs)
	fs2, err := a.st.FileStats(*job)
	if err != nil {
		return err
	}
	for _, f := range []string{"pdf", "xml"} {
		if m := fs2[f]; len(m) > 0 {
			var parts []string
			for _, k := range []string{"ok", "no_entitlement", "not_oa", "not_available", "error"} {
				if m[k] > 0 {
					parts = append(parts, fmt.Sprintf("%s %d", k, m[k]))
				}
			}
			fmt.Printf("full text %s: %s\n", f, strings.Join(parts, ", "))
		}
	}
	return nil
}

func cmdShow(ctx context.Context, args []string) error {
	fs, prof := newFlags("show")
	asJSON := fs.Bool("json", false, "output JSON")
	local := fs.Bool("local", false, "solo database locale, nessuna chiamata")
	pos, err := parse(fs, args)
	if err != nil || len(pos) != 1 {
		return errors.New("show <eid|doi>")
	}
	id := pos[0]
	a, err := openApp(*prof, !*local)
	if err != nil {
		return err
	}
	defer a.close()
	d, err := a.st.GetDoc(id, true)
	if err != nil {
		return err
	}
	if (d == nil || d.Enriched != 1) && !*local {
		isEID := strings.HasPrefix(id, "2-s2.0-")
		nd, raw, err := a.client.Abstract(ctx, id, !isEID)
		if err != nil {
			if d == nil {
				return err
			}
			logf("avviso: arricchimento non riuscito: %v", err)
		} else {
			if d != nil {
				_ = a.st.PutRaw("abstract:"+d.EID, raw)
				if err := a.st.SaveEnrichment(d.EID, nd, 1); err != nil {
					return err
				}
				d, _ = a.st.GetDoc(d.EID, true)
			} else {
				d = nd
			}
		}
	}
	if d == nil {
		return fmt.Errorf("%s non presente nel database locale", id)
	}
	w, _ := export.New("jsonl", os.Stdout)
	if *asJSON {
		return w.Add(*d)
	}
	fmt.Printf("%s\n  EID %s   DOI %s\n  %s %d   citazioni %d   %s\n", d.Title, d.EID, d.DOI, d.Source, d.Year, d.CitedBy, d.Subtype)
	var au []string
	for _, x := range d.Authors {
		au = append(au, x.Name)
	}
	if len(au) == 0 && d.Creator != "" {
		au = append(au, d.Creator+" et al.")
	}
	fmt.Println("  autori:", strings.Join(au, "; "))
	if len(d.Keywords) > 0 {
		fmt.Println("  parole chiave:", strings.Join(d.Keywords, "; "))
	}
	if fl, _ := a.st.FilesOf(d.EID); len(fl) > 0 {
		for _, f := range fl {
			if f.Status == "ok" {
				fmt.Printf("  full text %s: %s (%s)\n", f.Fmt, f.Path, f.Source)
			} else {
				fmt.Printf("  full text %s: %s %s\n", f.Fmt, f.Status, f.Detail)
			}
		}
	}
	if d.Abstract != "" {
		fmt.Printf("\n%s\n", d.Abstract)
	}
	if len(d.Refs) > 0 {
		fmt.Printf("\nRiferimenti (%d):\n", len(d.Refs))
		for _, r := range d.Refs {
			t := r.Title
			if t == "" {
				t = r.Text
			}
			fmt.Printf("  %3d. %s %s (%s) %s\n", r.Idx, trunc(r.Authors, 30), trunc(t, 70), r.Year, trunc(r.Source, 25))
		}
	}
	return nil
}

func cmdExport(args []string) error {
	fs, prof := newFlags("export")
	job := fs.Int64("job", 0, "limita a un job (0 = tutto il database)")
	format := fs.String("f", "jsonl", strings.Join(export.Formats, "|"))
	out := fs.String("o", "", "file di output; \"-\" = stdout (default: stdout, o la cartella di output del job con --job)")
	refs := fs.Bool("refs", false, "includi i riferimenti (jsonl)")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	a, err := openApp(*prof, false)
	if err != nil {
		return err
	}
	defer a.close()
	// formato verificato prima di toccare il file di destinazione
	if _, err := export.New(*format, io.Discard); err != nil {
		return err
	}
	if *out == "" && *job > 0 {
		if j, _ := a.st.GetJob(*job); j != nil && j.OutputDir != "" {
			ext := map[string]string{"jsonl": "jsonl", "json": "jsonl", "csv": "csv", "bibtex": "bib", "bib": "bib", "ris": "ris"}[strings.ToLower(*format)]
			*out = filepath.Join(j.OutputDir, fmt.Sprintf("job-%d.%s", j.ID, ext))
		}
	}
	if *out == "-" {
		*out = ""
	}
	var dst io.Writer = os.Stdout
	var tmp *os.File
	if *out != "" {
		// scrittura in un file temporaneo accanto alla destinazione, rinominato
		// solo a esportazione riuscita: un errore non lascia file a metà né
		// distrugge un file esistente
		tmp, err = os.CreateTemp(filepath.Dir(*out), ".scopuseye-export-*")
		if err != nil {
			return err
		}
		defer os.Remove(tmp.Name())
		dst = tmp
	}
	w, _ := export.New(*format, dst)
	n := 0
	err = a.st.EachDoc(store.DocFilter{JobID: *job, WithRefs: *refs}, func(d model.Document) error {
		n++
		return w.Add(d)
	})
	if err == nil {
		err = w.Close()
	}
	if tmp != nil {
		if cerr := tmp.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			if err = os.Chmod(tmp.Name(), 0o644); err == nil {
				err = os.Rename(tmp.Name(), *out)
			}
		}
	}
	if err == nil {
		where := "stdout"
		if *out != "" {
			where = *out
		}
		logf("esportati %d documenti in %s (%s)", n, where, time.Now().Format("15:04:05"))
	}
	return err
}

func cmdFetch(ctx context.Context, args []string) error {
	fs, prof := newFlags("fetch")
	job := fs.Int64("job", 0, "limita a un job")
	minCited := fs.Int("min-cited", 0, "solo documenti con almeno N citazioni")
	years := fs.String("years", "", "solo anni A-B")
	limit := fs.Int("limit", 0, "massimo di documenti in questa esecuzione")
	workers := fs.Int("workers", 3, "download paralleli")
	pdf := fs.Bool("pdf", true, "scarica i PDF")
	xml := fs.Bool("xml", false, "scarica anche l'XML full text (solo Elsevier)")
	source := fs.String("source", "elsevier,oa", "fonti: elsevier (abbonamento), oa (Unpaywall, solo open access)")
	retry := fs.String("retry", "error", "stati da ritentare: error,no_entitlement,not_oa,not_available oppure all")
	dry := fs.Bool("dry-run", false, "mostra cosa verrebbe scaricato senza scaricare")
	dir := fs.String("dir", "", "cartella di destinazione (default: quella del job con --job, altrimenti <data_dir>/files)")
	wait := fs.Bool("wait", false, "a quota esaurita attende il reset")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	from, to, err := parseYears(*years)
	if err != nil {
		return err
	}
	o := engine.FetchOpts{JobID: *job, MinCited: *minCited, YearFrom: from, YearTo: to, Limit: *limit,
		Workers: *workers, DryRun: *dry}
	if *pdf {
		o.Formats = append(o.Formats, "pdf")
	}
	if *xml {
		o.Formats = append(o.Formats, "xml")
	}
	if len(o.Formats) == 0 {
		return errors.New("fetch: nessun formato richiesto (--pdf/--xml)")
	}
	for _, s := range strings.Split(*source, ",") {
		switch strings.TrimSpace(s) {
		case "elsevier":
			o.Elsevier = true
		case "oa":
			o.OA = true
		case "":
		default:
			return fmt.Errorf("fonte %q sconosciuta (elsevier|oa)", s)
		}
	}
	for _, r := range strings.Split(*retry, ",") {
		if r = strings.TrimSpace(r); r != "" {
			o.Retry = append(o.Retry, r)
		}
	}
	a, err := openApp(*prof, true)
	if err != nil {
		return err
	}
	defer a.close()
	e := a.engine(*wait)
	if *dir != "" {
		if o.Dir, err = absDir(*dir); err != nil {
			return err
		}
	}
	res, err := e.Fetch(ctx, o)
	if *dry {
		if err != nil {
			return err
		}
		fmt.Printf("da scaricare: %d file in %s (senza DOI esclusi: %d)\n", res.Pending, res.Dir, res.NoDOI)
		type kv struct {
			k string
			n int
		}
		var l []kv
		for k, n := range res.Prefixes {
			l = append(l, kv{k, n})
		}
		sort.Slice(l, func(i, j int) bool { return l[i].n > l[j].n || (l[i].n == l[j].n && l[i].k < l[j].k) })
		for i, x := range l {
			if i >= 8 {
				break
			}
			tag := ""
			if x.k == "10.1016" {
				tag = "  (Elsevier: PDF solo con entitlement)"
			}
			fmt.Printf("  prefisso %-10s %6d%s\n", x.k, x.n, tag)
		}
		return nil
	}
	fmt.Printf("ok: %d, non autorizzati: %d, non open access: %d, non disponibili: %d, errori: %d, rimasti: %d\n",
		res.OK, res.NoEntitlement, res.NotOA, res.NotAvailable, res.Errors, res.Remaining)
	return err
}
