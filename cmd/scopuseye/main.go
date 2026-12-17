// scopuseye: client CLI per Scopus con estrazioni massive riprendibili.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/guidocauli/scopuseye/internal/config"
	"github.com/guidocauli/scopuseye/internal/engine"
	"github.com/guidocauli/scopuseye/internal/oa"
	"github.com/guidocauli/scopuseye/internal/scopus"
	"github.com/guidocauli/scopuseye/internal/store"
	"github.com/guidocauli/scopuseye/internal/version"
)

const usage = `%s

Uso: scopuseye <comando> [opzioni]

Ricerca e stima
  search <query>        ricerca interattiva (non salva); --limit N, -f table|jsonl|csv, --count-only
  estimate <query>      stima chiamate e settimane di quota per estrarre tutto

Estrazioni massive (riprendibili)
  job new <query>       crea un job (--name, --view, --split year --years A-B, --out DIR, --formats csv,ris…, --run, --wait)
  job list              elenca i job
  job status <id>       dettaglio e partizioni
  job run <id>          esegue/riprende (--wait attende il reset della quota)
  job edit <id>         modifica (--name, --query, --view, --split, --years, --out, --formats); cambiare
                        query, vista, divisione o anni ricomincia l'estrazione (i documenti restano)
  job dup <id>          copia il job (--name, --run, --wait)
  job rerun <id>        ricomincia dall'inizio e riesegue (--wait); i documenti già trovati restano
  job dir <id> [DIR]    cartella di output del job: full text in DIR/<anno>/, export in DIR (senza DIR: predefinita)
  job formats <id> [F]  formati scritti nella cartella del job a ogni aggiornamento (es. csv,bibtex,ris,xlsx)
  job rm <id>           elimina il job (i documenti restano)
  fetch                 scarica full text PDF/XML (--job, --pdf, --xml, --source elsevier,oa, --retry, --dry-run, --limit, --wait)
  enrich                scarica abstract e riferimenti (--job, --min-cited, --years, --limit, --workers, --wait)

Dati
  show <eid|doi>        dettaglio documento (--json, --local)
  export                --job N, -f jsonl|json|csv|tsv|xlsx|bibtex|ris|csljson (anche più formati: -f csv,ris),
                        -o file|cartella|-, --refs (con --job e senza -o: nella cartella del job)
  stats                 conteggi (--job N)
  quota                 stato quote (--refresh, --forget)

Interfaccia testuale
  tui                   TUI interattiva (locale, o --remote URL con SCOPUSEYE_TOKEN)

Server API (REST + SSE, OpenAPI)
  serve                 avvia l'API (--listen, --tls-cert/--tls-key, --allow-origin, --allow-plain-http)
  token add|list|rm     gestisce i token API (--name, --scope ro|rw); il valore si mostra una sola volta

Configurazione
  selftest              verifica le API reali con poche chiamate (--query, --doi, --save DIR)
  config init|path|show
  version

Opzioni comuni: -p <profilo>
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintf(os.Stderr, usage, version.Banner())
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cmd, args := os.Args[1], os.Args[2:]
	var err error
	switch cmd {
	case "version", "--version", "-v":
		fmt.Println(version.Banner())
	case "help", "--help", "-h":
		fmt.Printf(usage, version.Banner())
	case "config":
		err = cmdConfig(args)
	case "search":
		err = cmdSearch(ctx, args)
	case "estimate":
		err = cmdEstimate(ctx, args)
	case "job":
		err = cmdJob(ctx, args)
	case "enrich":
		err = cmdEnrich(ctx, args)
	case "fetch":
		err = cmdFetch(ctx, args)
	case "show":
		err = cmdShow(ctx, args)
	case "export":
		err = cmdExport(args)
	case "selftest":
		err = cmdSelftest(ctx, args)
	case "tui":
		err = cmdTUI(ctx, args)
	case "serve":
		err = cmdServe(ctx, args)
	case "token":
		err = cmdToken(args)
	case "stats":
		err = cmdStats(args)
	case "quota":
		err = cmdQuota(ctx, args)
	default:
		fmt.Fprintf(os.Stderr, "comando sconosciuto %q\n\n", cmd)
		fmt.Fprintf(os.Stderr, usage, version.Banner())
		os.Exit(2)
	}
	if err != nil {
		var p *engine.ErrPaused
		switch {
		case errors.As(err, &p):
			fmt.Fprintln(os.Stderr, version.Name+":", err)
			os.Exit(75) // EX_TEMPFAIL: riprendibile
		case errors.Is(err, context.Canceled):
			fmt.Fprintln(os.Stderr, version.Name+": interrotto (lo stato è salvato, il job è riprendibile)")
			os.Exit(130)
		default:
			fmt.Fprintln(os.Stderr, version.Name+":", err)
			os.Exit(1)
		}
	}
}

// ---- infrastruttura comune ----

type app struct {
	cfg    *config.Config
	st     *store.Store
	client *scopus.Client
	oa     *oa.Client
	prof   string
}

func logf(format string, a ...any) { fmt.Fprintf(os.Stderr, format+"\n", a...) }

func newFlags(name string) (*flag.FlagSet, *string) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	p := fs.String("p", "", "profilo")
	return fs, p
}

// parse consente flag e argomenti posizionali intercalati.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos, nil
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
}

// openApp apre store e (se needClient) il client API.
func openApp(profile string, needClient bool) (*app, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		return nil, err
	}
	a := &app{cfg: cfg, st: st}
	if needClient {
		pr, name, err := cfg.Resolve(profile)
		if err != nil {
			st.Close()
			return nil, err
		}
		a.prof = name
		a.client = scopus.New(pr.BaseURL, pr.APIKey, pr.InstToken, pr.RPS)
		a.client.Quotas = st
		a.oa = oa.New(os.Getenv("SCOPUSEYE_UNPAYWALL_URL"), pr.UnpaywallEmail)
		a.oa.AllowPrivate = os.Getenv("SCOPUSEYE_OA_ALLOW_PRIVATE") == "1"
	}
	return a, nil
}

func (a *app) engine(wait bool) *engine.Engine {
	return &engine.Engine{Client: a.client, Store: a.st, Log: logf, Wait: wait, OA: a.oa, FilesDir: a.cfg.FilesDir()}
}

func (a *app) close() { a.st.Close() }

func cmdConfig(args []string) error {
	sub := "path"
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "path":
		fmt.Println(config.Path())
	case "init":
		p, err := config.Init()
		if err != nil {
			return err
		}
		fmt.Println("creato", p, "(permessi 0600): inserisci la API key")
	case "show":
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		fmt.Println("file:      ", config.Path())
		fmt.Println("data_dir:  ", cfg.DataDir)
		fmt.Println("db:        ", cfg.DBPath())
		fmt.Println("default:   ", cfg.DefaultProfile)
		for n, p := range cfg.Profiles {
			fmt.Printf("profilo %s: apikey=%s insttoken=%s\n", n, mask(p.APIKey), mask(p.InstToken))
		}
	default:
		return fmt.Errorf("config: sottocomando %q sconosciuto (init|path|show)", sub)
	}
	return nil
}

func mask(s string) string {
	switch {
	case s == "":
		return "(non impostato)"
	case len(s) <= 6:
		return "***"
	}
	return s[:3] + strings.Repeat("*", 6) + s[len(s)-2:]
}
