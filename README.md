# scopuseye

**Italiano** · [English](#english)

Client per le API Scopus ed Elsevier, pensato per **estrazioni bibliografiche massive e riprendibili**: ricerche con la sintassi di query di Scopus, abstract, riferimenti bibliografici e PDF/XML full text dove l'accesso lo consente. Un unico nucleo in Go, quattro interfacce: riga di comando, terminale (TUI), grafica (GUI) e API REST.

> **Stato: 0.6.0-dev, in sviluppo; ultima release 0.5.0 ([download](https://github.com/guidocauli/scopuseye/releases)).** I parser e i flussi sono verificati con un server Scopus simulato incluso nel repo (`internal/mockscopus`); non sono ancora stati provati sulle API reali di Elsevier. Vedi [Limiti noti](#limiti-noti).

---

> **Manuale completo passo passo:** [docs/MANUALE.md](docs/MANUALE.md) (anche in [PDF](docs/scopuseye-manuale.pdf)).

## Indice

- [Perché](#perché)
- [Funzioni](#funzioni)
- [Compilare](#compilare)
- [Configurazione](#configurazione)
- [Avvio rapido](#avvio-rapido)
- [Interfacce](#interfacce)
- [Cartella di output per job](#cartella-di-output-per-job)
- [Full text (PDF/XML)](#full-text-pdfxml)
- [Come funziona](#come-funziona)
- [Sicurezza](#sicurezza)
- [Provare senza API key](#provare-senza-api-key)
- [Architettura e sviluppo](#architettura-e-sviluppo)
- [Limiti noti](#limiti-noti)
- [Note d'uso dei dati Elsevier](#note-duso-dei-dati-elsevier)
- [Crediti](#crediti)

## Perché

Estrarre decine di migliaia di record da Scopus con script ad hoc significa scontrarsi con quote settimanali, cursori che scadono, interruzioni di rete e PDF accessibili solo in parte. scopuseye tratta questi problemi come il caso normale: ogni estrazione è un **job** che si interrompe e riprende senza perdere lavoro, rispetta le quote lette dagli header del server e salva tutto in un database locale interrogabile.

## Funzioni

- **Ricerca** con la sintassi nativa di Scopus (`TITLE-ABS-KEY(...)`, `AFFILCOUNTRY(...)`, `PUBYEAR > ...`), con stima preventiva di chiamate e settimane di quota.
- **Job riprendibili**: cursore e documenti vengono salvati nella stessa transazione SQLite; Ctrl-C, riavvio, errori di rete o quota esaurita non fanno perdere nulla. Paginazione a cursore (nessun limite di 5000 risultati come con l'offset) e, a scelta, divisione per anno in parti più piccole e più rapide da riprendere. Un job gira in un solo processo alla volta, anche se server e CLI condividono gli stessi dati.
- **Arricchimento a priorità**: abstract, parole chiave, affiliazioni complete e riferimenti bibliografici, partendo dai documenti più citati.
- **Full text**: PDF e XML da Elsevier (ScienceDirect) per le risorse a cui l'istituzione ha diritto, con ripiego sulle versioni open access indicate da Unpaywall. I PDF sono verificati e salvati con SHA-256.
- **Quote** lette dagli header `X-RateLimit-*` e persistite: a quota esaurita il job si sospende (o attende il reset con `--wait`).
- **Esportazione** in JSONL, JSON, CSV, TSV, Excel (.xlsx), BibTeX, RIS e CSL-JSON, anche in più formati alla volta; per ogni job si possono scegliere i formati da riscrivere da soli nella sua cartella a ogni aggiornamento.
- **Job modificabili, duplicabili e rieseguibili**: si cambiano nome, query, vista, anni, cartella e formati (cambiare la definizione ricomincia l'estrazione; i documenti restano nell'archivio), si copiano in un nuovo job e si rieseguono dall'inizio senza duplicare i documenti già trovati.
- **Procedura guidata** per creare, duplicare e modificare i job in TUI e GUI: query con conteggio, estrazione, costo, cartella e formati, riepilogo.
- **Selettore di cartelle** in TUI e GUI; con un server remoto sfoglia le cartelle del server sotto la sua radice.
- **Elenchi ordinabili per colonna** in TUI e GUI; nella GUI le colonne si ridimensionano trascinando il bordo dell'intestazione, e larghezze e ordinamento restano tra una sessione e l'altra.
- **Quattro interfacce** sullo stesso nucleo: CLI, TUI, GUI e API REST con eventi SSE e specifica OpenAPI.
- **Locale o remoto**: TUI e GUI possono lavorare su un server scopuseye in rete.
- Supporto per il **token istituzionale** (`insttoken`) per l'uso fuori dalla rete dell'ente.

## Compilare

Richiede Go 1.26 o successivo; il modulo indica la toolchain 1.26.12 (con le correzioni di sicurezza della libreria standard), che `go` scarica da solo se serve. Il nucleo non usa CGO.

```
git clone https://github.com/guidocauli/scopuseye
cd scopuseye
go build -o scopuseye ./cmd/scopuseye
```

La GUI è un modulo separato (`gui/`) per non imporre CGO al resto:

```
cd gui
go build -o scopuseye-gui ./cmd/scopuseye-gui                # X11, Windows, macOS
go build -tags wayland -o scopuseye-gui ./cmd/scopuseye-gui  # Wayland nativo
```

La GUI richiede un compilatore C e le librerie di sviluppo di OpenGL e X11:

| Distribuzione | Pacchetti |
|---|---|
| Debian / Ubuntu | `gcc libgl1-mesa-dev xorg-dev` (Wayland: anche `libwayland-dev libxkbcommon-dev`) |
| Fedora / RHEL | `gcc mesa-libGL-devel libXrandr-devel libXcursor-devel libXinerama-devel libXi-devel libXxf86vm-devel` (Wayland: anche `wayland-devel libxkbcommon-devel`) |
| Arch | `gcc mesa libxrandr libxcursor libxinerama libxi libxxf86vm` (Wayland: anche `wayland libxkbcommon`) |

### Binari per tutte le piattaforme

```
./build.sh                                   # CLI + GUI, archivi in ./dist
./build.sh --formats tar,zip,deb,rpm,arch    # anche pacchetti Linux
./build.sh --targets linux/amd64 --no-gui    # solo alcune piattaforme
```

La CLI si compila per Linux (amd64, arm64, armv7), Windows (amd64, arm64), macOS (amd64, arm64) e FreeBSD da qualunque sistema. La GUI dove c'è un compilatore C per la piattaforma (mingw-w64 per Windows, aarch64-linux-gnu-gcc più le librerie arm64 per Linux arm64; macOS da un Mac). In `dist/` anche `SHA256SUMS`. `./build.sh --help` per i dettagli.

## Configurazione

```
scopuseye config init     # crea ~/.config/scopuseye/config.toml (permessi 0600)
scopuseye config path     # mostra il percorso del file
scopuseye config show     # mostra la configurazione (segreti mascherati)
```

Nel profilo si indicano `apikey` (dal portale sviluppatori Elsevier), l'eventuale `insttoken`, `rps` (richieste al secondo, massimo 9 per Elsevier) e `unpaywall_email` (contatto richiesto da Unpaywall per il ripiego open access). Dalla rete di un ente abbonato di norma basta la API key, perché l'accesso è riconosciuto dall'indirizzo IP; fuori rete serve `insttoken` (o una VPN).

Variabili d'ambiente (hanno la precedenza sul file): `SCOPUSEYE_APIKEY`, `SCOPUSEYE_INSTTOKEN`, `SCOPUSEYE_BASEURL`, `SCOPUSEYE_UNPAYWALL_EMAIL`, `SCOPUSEYE_CONFIG`, `SCOPUSEYE_DATA`. I dati (database e file) stanno in `~/.local/share/scopuseye` salvo diversa indicazione.

## Avvio rapido

```
scopuseye search 'TITLE-ABS-KEY(pangenome)' --count-only      # quanti risultati
scopuseye estimate 'TITLE-ABS-KEY(pangenome)'                 # costo in chiamate e settimane di quota
scopuseye job new 'TITLE-ABS-KEY(pangenome)' --name pan \
        --split year --years 2015-2025 --view COMPLETE --run --wait
scopuseye enrich --job 1 --min-cited 20 --limit 2000 --wait   # abstract e riferimenti
scopuseye fetch  --job 1 --dry-run                            # anteprima del full text
scopuseye fetch  --job 1 --min-cited 10 --limit 500 --wait
scopuseye export --job 1 -f bibtex,ris,xlsx -o esportazioni/
```

Prima prova consigliata sulle API reali: `scopuseye selftest` (circa quattro chiamate: ricerca, lettura dei record, abstract con riferimenti, accesso al full text Elsevier, Unpaywall; con `--save DIR` conserva le risposte grezze per la diagnosi). Poi `enrich --limit 5`, `fetch --dry-run` e `fetch --limit 20`.

Elenco dei comandi: `scopuseye` senza argomenti. Tra i principali: `search`, `estimate`, `job new|list|status|run|edit|dup|rerun|dir|formats|rm`, `enrich`, `fetch`, `show <eid|doi>`, `export`, `stats`, `quota [--refresh|--forget]`, `selftest`, `tui`, `serve`, `token add|list|rm`.

## Interfacce

Il nucleo (`internal/service`) espone un'unica interfaccia, `Backend`, implementata in locale e da un client HTTP: CLI, TUI, GUI e API la usano allo stesso modo.

**TUI** — `scopuseye tui`. Schede Job, Documenti, Cerca, Stato. Dalla TUI si fa tutto ciò che serve al lavoro quotidiano: nuovo job con procedura guidata, modifica (`m`), copia (`c`) e riesecuzione (`R`), arricchimento e full text con le loro opzioni, cartella di output, esportazione, filtri e ordinamenti sui documenti (anche per job), dettaglio con abstract e riferimenti, salvataggio del full text, stima e scelta della vista nella ricerca, quote e task con il log. Ogni elenco si ordina per colonna: `s` passa alla colonna successiva, `S` inverte il verso, oppure clic sull'intestazione. Nei campi cartella `Ctrl+O` apre il selettore. `?` mostra tutti i comandi; il mouse scorre le liste e cambia scheda. Uscendo con task in corso chiede conferma (in locale vengono interrotti, riprendibili). Contro un server remoto: `SCOPUSEYE_TOKEN=... scopuseye tui --remote https://host:8480` (esportazioni e file si salvano sul computer locale).

**GUI** — `scopuseye-gui`. Raggiunge tutte le funzioni della CLI tranne l'avvio del server: ricerca, stima, job, arricchimento, full text, dettaglio, esportazione, quote, impostazioni e token API. I job si creano, duplicano e modificano con una procedura guidata in cinque passi e si rieseguono dall'inizio; le cartelle si scelgono con «Sfoglia…». Un clic sull'intestazione di una tabella ordina per quella colonna (un secondo clic inverte il verso); trascinando il bordo destro dell'intestazione si cambia la larghezza. I dialoghi sono finestre vere e spostabili; il resto dell'interfaccia non viene sfocato né scurito. Il layout si adatta ai gestori di finestre a tassellatura. Le impostazioni si applicano subito, senza riavvio; dal menu Aiuto si può lanciare la verifica delle API. Opzioni: `--profile`, `--remote`, `--token`.

**API** — REST/JSON con eventi SSE per l'avanzamento dei task e specifica OpenAPI incorporata in `/api/v1/openapi.yaml`:

```
scopuseye token add --name web --scope ro    # il token è mostrato una sola volta
scopuseye serve                              # 127.0.0.1:8480
scopuseye serve --listen 0.0.0.0:8480 --tls-cert c.pem --tls-key k.pem --allow-origin https://frontend.example.org
```

I token hanno permessi `ro` (sola lettura) o `rw`; nel file restano solo gli hash SHA-256. Fuori da loopback il server richiede TLS, oppure `--allow-plain-http` se un reverse proxy fornisce TLS.

## Cartella di output per job

Ogni job può avere una sua cartella (o un albero di cartelle):

```
scopuseye job new 'TITLE-ABS-KEY(pangenome)' --name pan --out ~/progetti/pangenoma --run
scopuseye job dir 1 /dati/elixir/pangenoma     # cambia la cartella (senza percorso: torna alla predefinita)
```

- `fetch --job N` salva il full text in `<cartella>/<anno>/<doi>.pdf` invece che in `<data_dir>/files`; `fetch --dir` resta disponibile come destinazione esplicita.
- `export --job N` senza `-o` scrive `<cartella>/job-N.<estensione>`; `-o -` forza lo standard output. Con più formati (`-f csv,bibtex,ris`) scrive un file per formato.
- `--formats csv,xlsx,ris` (o `job formats N csv,xlsx,ris`) sceglie i formati da riscrivere da soli nella cartella del job a fine estrazione, arricchimento e download; senza cartella di output vanno in `<data_dir>/exports/job-N`.

| Formato | Uso |
|---|---|
| `jsonl` | un documento per riga, completo (abstract, riferimenti) |
| `json` | un unico array JSON |
| `csv`, `tsv` | fogli di calcolo, R, pandas |
| `xlsx` | Excel, con un foglio per i riferimenti |
| `bibtex` | LaTeX |
| `ris` | Zotero, Mendeley, EndNote |
| `csljson` | Zotero, pandoc, citeproc |
- I file già scaricati non vengono spostati quando si cambia cartella.
- GUI: passo «Output» della procedura guidata e pulsante «Cartella di output…» nella scheda Job, entrambi con «Sfoglia…». TUI: passo «Output» della procedura guidata e tasto `o`, con `Ctrl+O` per sfogliare.

Modificare, copiare e rieseguire un job:

```
scopuseye job edit 1 --name pan-2 --formats csv,ris        # solo i campi indicati
scopuseye job edit 1 --years 2010-2025                      # nuova definizione: l'estrazione ricomincia
scopuseye job dup 1 --name pan-copia                        # stessa query, cartella e formati
scopuseye job rerun 1 --wait                                # di nuovo dall'inizio; i documenti già trovati restano
```
- Con il server API le cartelle sono relative a una radice (`serve --output-root`, o `output_root` nella sezione `[server]`, default `<data_dir>/output`): un client remoto non può far scrivere il server fuori da lì, e le risposte non mostrano percorsi assoluti del server.

## Full text (PDF/XML)

Per ogni DOI:

1. **Elsevier** (Article Retrieval di ScienceDirect), solo dove l'abbonamento dell'istituzione dà diritto all'accesso (DOI con prefisso 10.1016);
2. se non autorizzato o se l'editore è un altro, **versioni open access** indicate da Unpaywall (richiede `unpaywall_email`).

I file vengono scritti in streaming (memoria costante anche per PDF molto grandi; una connessione interrotta viene ripresa), controllati (firma `%PDF`) e salvati in `<data_dir>/files/<anno>/<doi>.pdf` con SHA-256 nel database. Stato per file: `ok`, `no_entitlement`, `not_oa`, `not_available`, `error`; `--retry` ritenta gli stati indicati. `--dry-run` mostra in anticipo quanti file e quanti DOI Elsevier sono coinvolti.

## Come funziona

- **Stadi**: la ricerca elenca i documenti (vista STANDARD fino a 200 per pagina, COMPLETE fino a 25); `enrich` aggiunge abstract e riferimenti con priorità ai più citati; `fetch` scarica i file. Ogni stadio ha la sua quota.
- **Job**: partizionati per anno, con cursore persistito; se il cursore scade la parte riparte da capo senza duplicati.
- **Quote**: una quota esaurita sospende il job (codice di uscita 75 nella CLI) senza contarla come errore; una limitazione momentanea viene riprovata con attesa crescente.
- **Database**: SQLite in modalità WAL (driver puro Go), un solo scrittore; i documenti già arricchiti non vengono mai degradati da una nuova ricerca.

## Sicurezza

- Percorsi dei file letti dal database sempre confinati nella directory dei dati (anche con link simbolici); i percorsi del server non compaiono nelle risposte dell'API.
- Decodifica JSON rigorosa, limite di 1 MiB sul corpo delle richieste, confronto dei token a tempo costante, CORS per origine esatta, intestazioni di sicurezza e nessun dettaglio interno negli errori.
- File di configurazione e dei token con permessi 0600, scritti in modo atomico.
- L'API key non compare mai nei log né nelle risposte, e viene tolta dalle richieste quando Elsevier rimanda (redirect) a un altro host.
- I PDF open access (URL forniti da Unpaywall, quindi da terzi) non vengono scaricati da indirizzi privati, loopback o link-local, neanche tramite redirect.
- Un job viene eseguito da un solo processo alla volta (lease nel database): server e CLI possono condividere gli stessi dati.

## Provare senza API key

```
go run ./cmd/mockscopus -n 500 &          # server Scopus simulato su 127.0.0.1:8099
SCOPUSEYE_BASEURL=http://127.0.0.1:8099 SCOPUSEYE_APIKEY=x scopuseye search 'TITLE(x)'
```

Per scaricare i PDF dal simulatore (che gira su 127.0.0.1) serve `SCOPUSEYE_OA_ALLOW_PRIVATE=1`. Il simulatore riproduce paginazione a cursore, quote, errori transitori, articoli ScienceDirect e un host di file open access, e serve anche per i test.

## Architettura e sviluppo

```
cmd/scopuseye        CLI (+ serve, token, tui)
cmd/mockscopus       server Scopus simulato
internal/scopus      client Elsevier (quote, retry, parser)
internal/engine      job, arricchimento, full text
internal/store       SQLite
internal/service     Backend condiviso (locale) e gestione dei task
internal/remote      Backend via HTTP
internal/api         server REST/SSE, token, OpenAPI
internal/selftest    verifica delle API reali
internal/tui         interfaccia testuale (Bubble Tea)
gui/                 interfaccia grafica (Fyne), modulo separato
```

```
go vet ./... && go test -race ./...         # nucleo, API, TUI
cd gui && go test -race ./...               # GUI (driver di test di Fyne)
```

I test coprono, tra l'altro, riprese dopo interruzione, quote, autenticazione e permessi dell'API, confinamento dei file, SSE, CORS e coerenza tra rotte e specifica OpenAPI.

## Limiti noti

- Parser e flussi sono verificati contro il simulatore, non ancora contro le API reali di Elsevier: `scopuseye selftest` li controlla sulla propria chiave con pochissime chiamate e, con `--save`, conserva le risposte per correggere eventuali differenze.
- Con la vista STANDARD la ricerca restituisce solo l'autore principale (`dc:creator`): l'elenco completo arriva con `enrich` o con la vista COMPLETE (8 volte più chiamate). Il dettaglio del documento lo segnala.
- Finché Elsevier non ha restituito gli header di quota, le stime usano valori tipici e lo dicono.
- Salvare le impostazioni dalla GUI riscrive il file di configurazione con i suoi commenti esplicativi; i commenti scritti a mano non si conservano.

## Note d'uso dei dati Elsevier

L'uso delle API e dei contenuti Elsevier è regolato dai termini di Elsevier e dall'abbonamento dell'ente. In particolare il text mining del full text è ammesso per fini non commerciali a istituzioni abbonate: conviene verificare le condizioni con la propria biblioteca. Questo progetto non è affiliato a Elsevier né a Scopus.

## Crediti

scopuseye — Guido Cauli.

---

<a id="english"></a>

# scopuseye (English)

[Italiano](#scopuseye) · **English**

A client for the Scopus and Elsevier APIs built for **massive, resumable bibliographic extraction**: searches in native Scopus query syntax, abstracts, reference lists and PDF/XML full text where your access allows it. One Go core, four interfaces: command line, terminal UI (TUI), graphical UI (GUI) and a REST API.

> **Status: 0.6.0-dev, in development; latest release 0.5.0 ([download](https://github.com/guidocauli/scopuseye/releases)).** Parsers and flows are verified against a simulated Scopus server shipped in this repo (`internal/mockscopus`); they have not yet been exercised against the real Elsevier APIs. See [Known limitations](#known-limitations).

## Why

Pulling tens of thousands of records out of Scopus with ad hoc scripts means fighting weekly quotas, expiring cursors, network drops and PDFs that are only partly accessible. scopuseye treats these as the normal case: every extraction is a **job** that can stop and resume without losing work, respects the quotas reported by the server's headers, and stores everything in a local, queryable database.

## Features

- **Search** with native Scopus syntax (`TITLE-ABS-KEY(...)`, `AFFILCOUNTRY(...)`, `PUBYEAR > ...`), with an upfront estimate of calls and weeks of quota.
- **Resumable jobs**: cursor and documents are saved in one SQLite transaction, so Ctrl-C, restarts, network errors or an exhausted quota lose nothing. Cursor pagination (no 5,000-result cap as with offset paging) and an optional split by year into smaller parts that resume faster. A job runs in one process at a time, even when a server and the CLI share the same data.
- **Prioritised enrichment**: abstracts, keywords, full affiliations and reference lists, starting with the most cited documents.
- **Full text**: PDF and XML from Elsevier (ScienceDirect) for resources your institution is entitled to, falling back to the open-access versions reported by Unpaywall. PDFs are validated and stored with a SHA-256.
- **Quotas** read from `X-RateLimit-*` headers and persisted: when exhausted the job pauses (or waits for the reset with `--wait`).
- **Export** to JSONL, JSON, CSV, TSV, Excel (.xlsx), BibTeX, RIS and CSL-JSON, several formats at once; each job can list formats that are rewritten automatically into its folder on every update.
- **Editable, duplicable, re-runnable jobs**: change name, query, view, years, folder and formats (changing the definition restarts the extraction; documents stay in the archive), copy a job into a new one, and run it again from the start without duplicating documents already found.
- **Job wizard** in TUI and GUI to create, duplicate and edit jobs: query with a result count, extraction, cost, folder and formats, summary.
- **Folder picker** in TUI and GUI; against a remote server it browses the server folders under its data root.
- **Lists sortable by column** in TUI and GUI; in the GUI columns are resized by dragging the header edge, and widths and sort order persist across sessions.
- **Four interfaces** on one core: CLI, TUI, GUI and a REST API with SSE events and an OpenAPI spec.
- **Local or remote**: the TUI and GUI can work against a scopuseye server over the network.
- **Institutional token** (`insttoken`) support for use outside your institution's network.

## Build

Requires Go 1.26 or later; the module pins toolchain 1.26.12 (with the standard-library security fixes), which `go` fetches automatically if needed. The core does not use CGO.

```
git clone https://github.com/guidocauli/scopuseye
cd scopuseye
go build -o scopuseye ./cmd/scopuseye
```

The GUI is a separate module (`gui/`) so the rest stays CGO-free:

```
cd gui
go build -o scopuseye-gui ./cmd/scopuseye-gui                # X11, Windows, macOS
go build -tags wayland -o scopuseye-gui ./cmd/scopuseye-gui  # native Wayland
```

The GUI needs a C compiler and the OpenGL and X11 development libraries:

| Distribution | Packages |
|---|---|
| Debian / Ubuntu | `gcc libgl1-mesa-dev xorg-dev` (Wayland: also `libwayland-dev libxkbcommon-dev`) |
| Fedora / RHEL | `gcc mesa-libGL-devel libXrandr-devel libXcursor-devel libXinerama-devel libXi-devel libXxf86vm-devel` (Wayland: also `wayland-devel libxkbcommon-devel`) |
| Arch | `gcc mesa libxrandr libxcursor libxinerama libxi libxxf86vm` (Wayland: also `wayland libxkbcommon`) |

### Binaries for every platform

```
./build.sh                                   # CLI + GUI, archives in ./dist
./build.sh --formats tar,zip,deb,rpm,arch    # Linux packages too
./build.sh --targets linux/amd64 --no-gui    # selected platforms only
```

The CLI builds for Linux (amd64, arm64, armv7), Windows (amd64, arm64), macOS (amd64, arm64) and FreeBSD from any system. The GUI builds where a C compiler for the platform is available (mingw-w64 for Windows, aarch64-linux-gnu-gcc plus arm64 libraries for Linux arm64; macOS from a Mac). `dist/` also holds `SHA256SUMS`. See `./build.sh --help`.

## Configuration

```
scopuseye config init     # creates ~/.config/scopuseye/config.toml (mode 0600)
scopuseye config path     # prints the file path
scopuseye config show     # prints the configuration (secrets masked)
```

A profile holds `apikey` (from the Elsevier developer portal), an optional `insttoken`, `rps` (requests per second, Elsevier's limit is 9) and `unpaywall_email` (contact required by Unpaywall for the open-access fallback). From a subscribing institution's network the API key alone is normally enough, since access is recognised by IP address; off-network you need `insttoken` (or a VPN).

Environment variables (they override the file): `SCOPUSEYE_APIKEY`, `SCOPUSEYE_INSTTOKEN`, `SCOPUSEYE_BASEURL`, `SCOPUSEYE_UNPAYWALL_EMAIL`, `SCOPUSEYE_CONFIG`, `SCOPUSEYE_DATA`. Data (database and files) lives in `~/.local/share/scopuseye` unless configured otherwise.

## Quick start

A complete step-by-step manual (Italian) is in [docs/MANUALE.md](docs/MANUALE.md) and as [PDF](docs/scopuseye-manuale.pdf).

```
scopuseye search 'TITLE-ABS-KEY(pangenome)' --count-only      # how many results
scopuseye estimate 'TITLE-ABS-KEY(pangenome)'                 # cost in calls and weeks of quota
scopuseye job new 'TITLE-ABS-KEY(pangenome)' --name pan \
        --split year --years 2015-2025 --view COMPLETE --run --wait
scopuseye enrich --job 1 --min-cited 20 --limit 2000 --wait   # abstracts and references
scopuseye fetch  --job 1 --dry-run                            # preview the full-text download
scopuseye fetch  --job 1 --min-cited 10 --limit 500 --wait
scopuseye export --job 1 -f bibtex -o pan.bib
```

Suggested first run against the real APIs: `scopuseye selftest` (about four calls: search, record parsing, abstract with references, Elsevier full-text access, Unpaywall; `--save DIR` keeps the raw responses for diagnosis). Then `enrich --limit 5`, `fetch --dry-run` and `fetch --limit 20`.

Run `scopuseye` with no arguments for the command list. Main ones: `search`, `estimate`, `job new|list|status|run|edit|dup|rerun|dir|formats|rm`, `enrich`, `fetch`, `show <eid|doi>`, `export`, `stats`, `quota [--refresh|--forget]`, `selftest`, `tui`, `serve`, `token add|list|rm`. (Command output and messages are in Italian.)

## Interfaces

The core (`internal/service`) exposes a single `Backend` interface, implemented locally and by an HTTP client: the CLI, TUI, GUI and API all use it the same way.

**TUI** — `scopuseye tui`. Tabs for Jobs, Documents, Search and Status. It covers day-to-day work: new jobs through a wizard, editing (`m`), copying (`c`) and re-running (`R`), enrichment and full text with their options, output folder, export, document filters and sorting (also per job), detail view with abstract and references, saving full text, estimates and view choice in search, quotas and tasks with their log. Every list sorts by column: `s` moves to the next column, `S` reverses the order, or click the header. In folder fields `Ctrl+O` opens the folder picker. `?` lists every key; the mouse scrolls lists and switches tabs. Quitting with tasks running asks for confirmation (locally they are interrupted, resumably). Against a remote server: `SCOPUSEYE_TOKEN=... scopuseye tui --remote https://host:8480` (exports and files are saved on the local computer).

**GUI** — `scopuseye-gui`. Reaches every CLI function except starting the server: search, estimate, jobs, enrichment, full text, document detail, export, quotas, settings and API tokens. Jobs are created, duplicated and edited with a five-step wizard and can be re-run from the start; folders are chosen with "Sfoglia…" (Browse). Clicking a table header sorts by that column (a second click reverses it); dragging the right edge of a header resizes the column. Dialogs are real, movable windows; the rest of the interface is never blurred or dimmed. The layout adapts to tiling window managers. Settings apply immediately, without a restart; the Help menu can run the API check. Options: `--profile`, `--remote`, `--token`. The interface language is Italian.

**API** — REST/JSON with SSE events for task progress and an embedded OpenAPI spec at `/api/v1/openapi.yaml`:

```
scopuseye token add --name web --scope ro    # the token is shown only once
scopuseye serve                              # 127.0.0.1:8480
scopuseye serve --listen 0.0.0.0:8480 --tls-cert c.pem --tls-key k.pem --allow-origin https://frontend.example.org
```

Tokens are `ro` (read-only) or `rw`; only SHA-256 hashes are stored. Off loopback the server requires TLS, or `--allow-plain-http` when a reverse proxy terminates TLS.

## Per-job output folder

Each job can have its own folder (or folder tree):

```
scopuseye job new 'TITLE-ABS-KEY(pangenome)' --name pan --out ~/projects/pangenome --run
scopuseye job dir 1 /data/elixir/pangenome     # change it (no path: back to the default)
```

- `fetch --job N` stores full text at `<folder>/<year>/<doi>.pdf` instead of `<data_dir>/files`; `fetch --dir` is still available as an explicit destination.
- `export --job N` without `-o` writes `<folder>/job-N.<extension>`; `-o -` forces standard output. With several formats (`-f csv,bibtex,ris`) it writes one file per format.
- `--formats csv,xlsx,ris` (or `job formats N csv,xlsx,ris`) picks the formats rewritten automatically into the job folder after extraction, enrichment and downloads; without an output folder they go to `<data_dir>/exports/job-N`.

| Format | Use |
|---|---|
| `jsonl` | one complete document per line (abstract, references) |
| `json` | a single JSON array |
| `csv`, `tsv` | spreadsheets, R, pandas |
| `xlsx` | Excel, with a sheet for references |
| `bibtex` | LaTeX |
| `ris` | Zotero, Mendeley, EndNote |
| `csljson` | Zotero, pandoc, citeproc |
- Files already downloaded are not moved when the folder changes.
- GUI: the "Output" step of the job wizard and the output-folder button in the Jobs tab, both with "Sfoglia…" (Browse). TUI: the "Output" step of the wizard and the `o` key, with `Ctrl+O` to browse.

Editing, copying and re-running a job:

```
scopuseye job edit 1 --name pan-2 --formats csv,ris        # only the given fields
scopuseye job edit 1 --years 2010-2025                      # new definition: the extraction restarts
scopuseye job dup 1 --name pan-copy                         # same query, folder and formats
scopuseye job rerun 1 --wait                                # from the start again; documents already found stay
```
- With the API server, folders are relative to a root (`serve --output-root`, or `output_root` in the `[server]` section, default `<data_dir>/output`): a remote client cannot make the server write outside it, and responses never show absolute server paths.

## Full text (PDF/XML)

For each DOI:

1. **Elsevier** (ScienceDirect Article Retrieval), only where your institution's subscription entitles you (DOIs with prefix 10.1016);
2. if not authorised, or if the publisher is another one, the **open-access versions** reported by Unpaywall (needs `unpaywall_email`).

Files are written in streaming (constant memory even for very large PDFs; an interrupted connection is retried), checked (`%PDF` signature) and stored at `<data_dir>/files/<year>/<doi>.pdf` with a SHA-256 in the database. Per-file status: `ok`, `no_entitlement`, `not_oa`, `not_available`, `error`; `--retry` retries the statuses you name. `--dry-run` shows beforehand how many files and Elsevier DOIs are involved.

## How it works

- **Stages**: search lists documents (STANDARD view up to 200 per page, COMPLETE up to 25); `enrich` adds abstracts and references, most cited first; `fetch` downloads files. Each stage has its own quota.
- **Jobs**: partitioned by year with a persisted cursor; if a cursor expires that part restarts from the beginning without creating duplicates.
- **Quotas**: an exhausted quota pauses the job (exit code 75 in the CLI) and is not counted as a failure; transient throttling is retried with growing back-off.
- **Database**: SQLite in WAL mode (pure-Go driver), single writer; already-enriched documents are never degraded by a later search.

## Security

- File paths read from the database are always confined to the data directory (symlinks included); server-side paths never appear in API responses.
- Strict JSON decoding, a 1 MiB request body limit, constant-time token comparison, exact-origin CORS, security headers and no internal details in errors.
- Configuration and token files are mode 0600 and written atomically.
- The API key never appears in logs or responses, and is stripped from requests when Elsevier redirects to another host.
- Open-access PDFs (URLs supplied by Unpaywall, i.e. third-party data) are never downloaded from private, loopback or link-local addresses, redirects included.
- A job is run by one process at a time (a lease in the database), so a server and the CLI can share the same data.

## Try it without an API key

```
go run ./cmd/mockscopus -n 500 &          # simulated Scopus server on 127.0.0.1:8099
SCOPUSEYE_BASEURL=http://127.0.0.1:8099 SCOPUSEYE_APIKEY=x scopuseye search 'TITLE(x)'
```

To download PDFs from the simulator (which runs on 127.0.0.1) set `SCOPUSEYE_OA_ALLOW_PRIVATE=1`. The simulator reproduces cursor pagination, quotas, transient errors, ScienceDirect articles and an open-access file host, and is also what the tests run against.

## Architecture and development

```
cmd/scopuseye        CLI (+ serve, token, tui)
cmd/mockscopus       simulated Scopus server
internal/scopus      Elsevier client (quotas, retry, parsers)
internal/engine      jobs, enrichment, full text
internal/store       SQLite
internal/service     shared local Backend and task management
internal/remote      HTTP Backend
internal/api         REST/SSE server, tokens, OpenAPI
internal/selftest    real-API check
internal/tui         terminal UI (Bubble Tea)
gui/                 graphical UI (Fyne), separate module
```

```
go vet ./... && go test -race ./...         # core, API, TUI
cd gui && go test -race ./...               # GUI (Fyne test driver)
```

Tests cover, among other things, resuming after interruption, quotas, API authentication and scopes, file confinement, SSE, CORS, and consistency between routes and the OpenAPI spec.

## Known limitations

- Parsers and flows are verified against the simulator, not yet against the real Elsevier APIs: `scopuseye selftest` checks them on your own key with very few calls and, with `--save`, keeps the responses so any difference can be fixed.
- With the STANDARD view, search returns only the first author (`dc:creator`): the full list comes with `enrich` or the COMPLETE view (8 times more calls). The document detail says so.
- Until Elsevier has returned quota headers, estimates use typical values and say so.
- Saving settings from the GUI rewrites the configuration file with its explanatory comments; hand-written comments are not kept.

## Elsevier data terms

Use of the Elsevier APIs and content is governed by Elsevier's terms and your institution's subscription. In particular, text mining of full text is permitted for non-commercial purposes to subscribing institutions: check the conditions with your library. This project is not affiliated with Elsevier or Scopus.

## Credits

scopuseye — Guido Cauli.
