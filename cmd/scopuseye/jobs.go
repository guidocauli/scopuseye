package main

import (
	"context"
	"errors"
	"flag"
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
		return errors.New("job: sottocomando richiesto (new|list|status|run|edit|dup|rerun|dir|formats|rm)")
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
		split := j.Split
		if j.Split == "year" && j.YearFrom > 0 {
			split = fmt.Sprintf("year (%d-%d)", j.YearFrom, j.YearTo)
		}
		fmt.Printf("job %d  %s\nquery:  %s\nvista:  %s   split: %s\nstato:  %s", j.ID, j.Name, j.Query, j.View, split, j.Status)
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
		if len(j.ExportFormats) > 0 {
			fmt.Printf("export: %s, automatico in %s\n", strings.Join(j.ExportFormats, ", "), localSvc(a).JobExportDir(j))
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
		return autoExport(ctx, a, id, a.engine(*wait).RunJob(ctx, id))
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
	case "formats":
		fs, prof := newFlags("job formats")
		pos, err := parse(fs, rest)
		if err != nil || len(pos) < 1 || len(pos) > 2 {
			return fmt.Errorf("job formats <id> [formati]  (es. csv,bibtex,ris; senza formati: nessuna esportazione automatica)\nformati: %s", strings.Join(export.Formats, ", "))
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
		var list []string
		if len(pos) == 2 {
			list = []string{pos[1]}
		}
		svc := localSvc(a)
		defer svc.Close()
		f, err := svc.SetJobExportFormats(ctx, id, list)
		if err != nil {
			return err
		}
		if len(f) == 0 {
			fmt.Printf("job %d: nessuna esportazione automatica\n", id)
			return nil
		}
		j, _ := a.st.GetJob(id)
		fmt.Printf("job %d: esportazione automatica in %s (%s) a ogni aggiornamento\n", id, svc.JobExportDir(j), strings.Join(f, ", "))
		return nil
	case "edit":
		return jobEdit(ctx, rest)
	case "dup":
		fs, prof := newFlags("job dup")
		name := fs.String("name", "", "nome della copia (default: <nome> (copia))")
		run := fs.Bool("run", false, "esegue subito la copia")
		wait := fs.Bool("wait", false, "con --run: attende il reset della quota")
		pos, err := parse(fs, rest)
		if err != nil || len(pos) != 1 {
			return errors.New("job dup <id> [--name NOME] [--run [--wait]]")
		}
		id, err := jobID(pos[0])
		if err != nil {
			return err
		}
		a, err := openApp(*prof, *run)
		if err != nil {
			return err
		}
		defer a.close()
		svc := localSvc(a)
		nid, err := svc.DuplicateJob(ctx, id, service.DuplicateJobReq{Name: *name})
		svc.Close()
		if err != nil {
			return err
		}
		fmt.Printf("job %d creato come copia del job %d\n", nid, id)
		if !*run {
			return nil
		}
		return autoExport(ctx, a, nid, a.engine(*wait).RunJob(ctx, nid))
	case "rerun":
		fs, prof := newFlags("job rerun")
		wait := fs.Bool("wait", false, "a quota esaurita attende il reset")
		pos, err := parse(fs, rest)
		if err != nil || len(pos) != 1 {
			return errors.New("job rerun <id> [--wait]  (ricomincia dall'inizio; i documenti già trovati restano)")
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
		svc := localSvc(a)
		err = svc.ResetJob(ctx, id)
		svc.Close()
		if err != nil {
			return err
		}
		fmt.Printf("job %d riportato all'inizio\n", id)
		return autoExport(ctx, a, id, a.engine(*wait).RunJob(ctx, id))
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

// localSvc: servizio locale sugli stessi dati (per le operazioni condivise
// con GUI e API: cartelle, formati, esportazioni dei job).
func localSvc(a *app) *service.Service { return service.New(a.st, nil, nil, a.cfg.FilesDir()) }

// autoExport aggiorna le esportazioni automatiche dopo un'operazione riuscita
// (o sospesa per quota) su un job (0 = tutti i job con formati impostati).
func autoExport(ctx context.Context, a *app, jobID int64, err error) error {
	var p *engine.ErrPaused
	if err == nil || errors.As(err, &p) {
		svc := localSvc(a)
		svc.AutoExport(context.WithoutCancel(ctx), jobID, logf)
		svc.Close()
	}
	return err
}

// setOutputDir applica la stessa validazione del servizio (crea la cartella).
func setOutputDir(ctx context.Context, a *app, id int64, dir string) (string, error) {
	svc := service.New(a.st, nil, nil, a.cfg.FilesDir())
	defer svc.Close()
	return svc.SetJobOutputDir(ctx, id, dir)
}

// jobEdit modifica solo i campi indicati sulla riga di comando.
func jobEdit(ctx context.Context, args []string) error {
	fs, prof := newFlags("job edit")
	name := fs.String("name", "", "nuovo nome")
	query := fs.String("query", "", "nuova query (ricomincia l'estrazione)")
	view := fs.String("view", "", "STANDARD|COMPLETE (ricomincia l'estrazione)")
	split := fs.String("split", "", "none|year (ricomincia l'estrazione)")
	years := fs.String("years", "", "intervallo anni per la divisione per anno, es. 2015-2024")
	out := fs.String("out", "", "cartella di output (\"\" = predefinita)")
	formats := fs.String("formats", "", "formati di esportazione automatica (\"\" = nessuno)")
	pos, err := parse(fs, args)
	if err != nil || len(pos) != 1 {
		return errors.New("job edit <id> [--name] [--query] [--view] [--split] [--years A-B] [--out DIR] [--formats F]")
	}
	id, err := jobID(pos[0])
	if err != nil {
		return err
	}
	var req service.EditJobReq
	var ferr error
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "name":
			req.Name = name
		case "query":
			req.Query = query
		case "view":
			req.View = view
		case "split":
			req.Split = split
		case "years":
			from, to, err := parseYears(*years)
			if err != nil {
				ferr = err
			}
			req.YearFrom, req.YearTo = &from, &to
			if req.Split == nil && from > 0 {
				y := "year"
				req.Split = &y
			}
		case "out":
			d := ""
			if *out != "" {
				d, ferr = absDir(*out)
			}
			req.OutputDir = &d
		case "formats":
			f := []string{}
			if *formats != "" {
				f = strings.Split(*formats, ",")
			}
			req.ExportFormats = &f
		}
	})
	if ferr != nil {
		return ferr
	}
	if req == (service.EditJobReq{}) {
		return errors.New("job edit: nessuna modifica indicata")
	}
	a, err := openApp(*prof, false)
	if err != nil {
		return err
	}
	defer a.close()
	svc := localSvc(a)
	defer svc.Close()
	res, err := svc.EditJob(ctx, id, req)
	if err != nil {
		return err
	}
	if res.Restarted {
		fmt.Printf("job %d modificato: la definizione è cambiata, l'estrazione ricomincia (%d parti; i documenti restano nell'archivio)\n", id, res.Job.Parts)
	} else {
		fmt.Printf("job %d modificato\n", id)
	}
	return nil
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
	formats := fs.String("formats", "", "formati da scrivere nella cartella del job a ogni aggiornamento (es. csv,bibtex,ris)")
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
	fmts, err := service.NormFormats([]string{*formats})
	if err != nil {
		return err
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
	if len(fmts) > 0 {
		if err := a.st.SetJobExportFormats(id, fmts); err != nil {
			return err
		}
		fmt.Println("esportazione automatica:", strings.Join(fmts, ", "))
	}
	if *run {
		return autoExport(ctx, a, id, a.engine(*wait).RunJob(ctx, id))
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
	if *workers < 1 || *workers > 16 {
		return errors.New("--workers deve essere tra 1 e 16")
	}
	a, err := openApp(*prof, true)
	if err != nil {
		return err
	}
	defer a.close()
	res, err := a.engine(*wait).Enrich(ctx, engine.EnrichOpts{JobID: *job, MinCited: *minCited,
		YearFrom: from, YearTo: to, Limit: *limit, Workers: *workers})
	fmt.Printf("arricchiti: %d, non disponibili: %d, errori: %d, rimasti: %d\n", res.OK, res.Unavailable, res.Failed, res.Remaining)
	return autoExport(ctx, a, *job, err)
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
	format := fs.String("f", "jsonl", "formato, o più formati separati da virgola: "+strings.Join(export.Formats, "|"))
	out := fs.String("o", "", "file di output; \"-\" = stdout (default: stdout, o la cartella di output del job con --job)")
	refs := fs.Bool("refs", false, "includi i riferimenti (jsonl, json, xlsx)")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	a, err := openApp(*prof, false)
	if err != nil {
		return err
	}
	defer a.close()
	// formati verificati prima di toccare i file di destinazione
	fmts, err := service.NormFormats([]string{*format})
	if err != nil {
		return err
	}
	if len(fmts) == 0 {
		return errors.New("export: indica almeno un formato con -f")
	}
	if len(fmts) > 1 { // più formati: un file per formato in una cartella
		return exportMany(a, *job, fmts, *out, *refs)
	}
	*format = fmts[0]
	if *out == "" && *job > 0 {
		if j, _ := a.st.GetJob(*job); j != nil && j.OutputDir != "" {
			*out = filepath.Join(j.OutputDir, fmt.Sprintf("job-%d.%s", j.ID, export.Ext(*format)))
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

// exportMany scrive un file per formato: nella cartella -o, oppure in quella
// del job (--job), oppure in quella corrente.
func exportMany(a *app, job int64, fmts []string, out string, refs bool) error {
	if out == "-" {
		return errors.New("con più formati -o deve essere una cartella")
	}
	svc := localSvc(a)
	defer svc.Close()
	dir := out
	base := "scopuseye-export"
	if job > 0 {
		j, err := a.st.GetJob(job)
		if err != nil {
			return err
		}
		if j == nil {
			return fmt.Errorf("job %d inesistente", job)
		}
		if dir == "" {
			dir = svc.JobExportDir(j)
		}
		base = fmt.Sprintf("job-%d", job)
	}
	if dir == "" {
		dir = "."
	}
	if st, err := os.Stat(dir); err == nil && !st.IsDir() {
		return fmt.Errorf("%s non è una cartella", dir)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, f := range fmts {
		p := filepath.Join(dir, base+"."+export.Ext(f))
		tmp, err := os.CreateTemp(dir, ".scopuseye-export-*")
		if err != nil {
			return err
		}
		werr := svc.Export(context.Background(), tmp, f, job, refs || f != "csv" && f != "tsv")
		cerr := tmp.Close()
		if werr == nil {
			werr = cerr
		}
		if werr == nil {
			if werr = os.Chmod(tmp.Name(), 0o644); werr == nil {
				werr = os.Rename(tmp.Name(), p)
			}
		}
		os.Remove(tmp.Name())
		if werr != nil {
			return fmt.Errorf("%s: %w", f, werr)
		}
		logf("scritto %s", p)
	}
	return nil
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
	if *workers < 1 || *workers > 16 {
		return errors.New("--workers deve essere tra 1 e 16")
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
	return autoExport(ctx, a, *job, err)
}
