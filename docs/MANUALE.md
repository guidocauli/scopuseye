---
title: "scopuseye — Manuale d'uso"
subtitle: "Estrazioni bibliografiche massive da Scopus, passo passo"
author: "Guido Cauli"
lang: it
---

# scopuseye — Manuale d'uso

Versione del programma: 0.6.0-dev. Questo manuale accompagna il lettore dall'installazione al primo job completo, poi descrive ogni funzione in dettaglio. Il [capitolo 17](#17-riferimento-rapido) riassume tutti i comandi.

## Indice

1. [Che cos'è scopuseye](#1-che-cosè-scopuseye)
2. [Prima di iniziare](#2-prima-di-iniziare)
3. [Installazione](#3-installazione)
4. [Configurazione](#4-configurazione)
5. [Primo utilizzo guidato](#5-primo-utilizzo-guidato)
6. [Scrivere le query Scopus](#6-scrivere-le-query-scopus)
7. [I job in dettaglio](#7-i-job-in-dettaglio)
8. [Arricchimento: abstract e riferimenti](#8-arricchimento-abstract-e-riferimenti)
9. [Full text: PDF e XML](#9-full-text-pdf-e-xml)
10. [Consultare ed esportare i risultati](#10-consultare-ed-esportare-i-risultati)
11. [Quote e limiti di Elsevier](#11-quote-e-limiti-di-elsevier)
12. [L'interfaccia testuale (TUI)](#12-linterfaccia-testuale-tui)
13. [L'interfaccia grafica (GUI)](#13-linterfaccia-grafica-gui)
14. [Il server API](#14-il-server-api)
15. [File, cartelle e copie di sicurezza](#15-file-cartelle-e-copie-di-sicurezza)
16. [Risoluzione dei problemi](#16-risoluzione-dei-problemi)
17. [Riferimento rapido](#17-riferimento-rapido)

---

## 1. Che cos'è scopuseye

scopuseye interroga le API di Scopus ed Elsevier per raccogliere grandi insiemi di pubblicazioni e conservarle in un archivio locale. È pensato per estrazioni che durano giorni o settimane: ogni lavoro si interrompe e riprende senza perdere nulla, rispettando le quote settimanali di Elsevier.

Si usa in quattro modi, tutti sugli stessi dati:

- **riga di comando** (`scopuseye`): per script, server e automazioni;
- **interfaccia testuale** (`scopuseye tui`): in un terminale, anche via SSH;
- **interfaccia grafica** (`scopuseye-gui`): finestre, tabelle e dialoghi;
- **server API** (`scopuseye serve`): per frontend web e altri programmi, e per usare TUI e GUI da un altro computer.

### I concetti

| Termine | Significato |
|---|---|
| **Query** | Una ricerca nella sintassi di Scopus, ad esempio `TITLE-ABS-KEY(pangenome) AND PUBYEAR > 2018`. |
| **Documento** | Un record Scopus, identificato dall'**EID** (es. `2-s2.0-85012345678`) e spesso da un **DOI**. |
| **Job** | Un'estrazione completa dei risultati di una query, salvata nell'archivio. Può essere divisa in **parti** (una per anno). |
| **Arricchimento** | Seconda fase: per ogni documento si scaricano abstract, elenco completo degli autori, affiliazioni, parole chiave e riferimenti bibliografici. |
| **Full text** | Terza fase, facoltativa: il PDF (o l'XML) dell'articolo, se l'ente ha i diritti o se esiste una versione open access. |
| **Quota** | Il numero di chiamate settimanali concesse da Elsevier per ciascuna API. |
| **Cartella di output** | La cartella di un job in cui finiscono il suo full text e le sue esportazioni. |
| **Formati di esportazione** | I formati (CSV, Excel, BibTeX, RIS…) in cui i risultati di un job vengono scritti, anche automaticamente. |

### Il flusso tipico

```
query ─► stima ─► job (elenco documenti)
      ─► arricchimento ─► full text ─► esportazione
```

Ogni fase usa una quota diversa ed è indipendente: si può arricchire solo una parte dei documenti (ad esempio i più citati) e scaricare il full text solo di alcuni.

---

## 2. Prima di iniziare

### 2.1 La API key di Elsevier

Serve una chiave personale:

1. Andare su **https://dev.elsevier.com** e scegliere *I want an API Key*.
2. Accedere con un account Elsevier (lo stesso di ScienceDirect o Scopus; se non c'è, si crea).
3. Creare una chiave indicando un'etichetta e un sito (va bene quello dell'ente) e accettare le condizioni d'uso.
4. Copiare la chiave: è una stringa esadecimale di 32 caratteri.

La chiave da sola dà accesso alle API, ma i **contenuti** dipendono dall'abbonamento dell'ente: Elsevier riconosce l'ente dall'indirizzo IP da cui arriva la richiesta.

### 2.2 Dentro o fuori dalla rete dell'ente

- **Dalla rete dell'ente** (o con la sua VPN): di norma basta la API key.
- **Da fuori**: serve anche un **insttoken**, un token istituzionale che si chiede a Elsevier tramite la biblioteca dell'ente. Va conservato come una password.

### 2.3 L'email per Unpaywall

Per scaricare il full text open access degli articoli non Elsevier, scopuseye interroga **Unpaywall**, che chiede solo un indirizzo email di contatto (nessuna registrazione). Si indica nel profilo (`unpaywall_email`).

### 2.4 Requisiti di sistema

- **CLI e TUI**: qualunque Linux, Windows, macOS o FreeBSD a 64 bit (Linux anche ARM a 32 bit). Nessuna libreria esterna.
- **GUI**: Linux con X11 o Wayland, Windows, macOS. Su Linux servono le librerie OpenGL e X11 (installate da quasi tutti i desktop).
- **Spazio su disco**: l'archivio occupa pochi KiB per documento (di più con abstract e riferimenti); il full text dipende dal numero di PDF.

---

## 3. Installazione

### 3.1 Da pacchetto (consigliato)

I pacchetti si scaricano dalla pagina delle release (https://github.com/guidocauli/scopuseye/releases) oppure si producono con `build.sh` (vedi 3.3). Gli archivi seguono lo schema `scopuseye-<versione>-<sistema>-<architettura>`; tutti contengono anche il README e questo manuale. Per ARM: `arm64`/`aarch64` per i processori a 64 bit, `armhf`/`armv7` per quelli a 32 bit.

**Debian, Ubuntu e derivate**

```
sudo apt install ./scopuseye_0.5.0_amd64.deb
```

**Fedora, RHEL, AlmaLinux, Rocky**

```
sudo dnf install ./scopuseye-0.5.0-1.x86_64.rpm
```

**Arch Linux e derivate**

```
sudo pacman -U scopuseye-0.5.0-1-x86_64.pkg.tar.zst
```

I pacchetti installano `scopuseye`, `scopuseye-gui`, `scopuseye-gui-wayland` in `/usr/bin`, la voce di menu della GUI, il README e questo manuale (Markdown e PDF) in `/usr/share/doc/scopuseye`. Le librerie grafiche richieste dalla GUI vengono installate come dipendenze.

**Archivio `.tar.gz` (Linux, FreeBSD)**

```
tar xzf scopuseye-0.5.0-linux-amd64.tar.gz
cd scopuseye-0.5.0-linux-amd64
./scopuseye version
```

Per averlo sempre disponibile, copiare gli eseguibili in una cartella del `PATH`, ad esempio `~/.local/bin`.

**Windows**

1. Estrarre `scopuseye-0.5.0-windows-amd64.zip` in una cartella, ad esempio `C:\Programmi\scopuseye`.
2. Avviare `scopuseye-gui.exe` con un doppio clic, oppure usare `scopuseye.exe` da *Prompt dei comandi* o *PowerShell*.
3. Facoltativo: aggiungere la cartella al `PATH` (*Impostazioni → Sistema → Informazioni → Impostazioni di sistema avanzate → Variabili d'ambiente*).

Al primo avvio Windows può mostrare l'avviso di SmartScreen perché l'eseguibile non è firmato: *Ulteriori informazioni → Esegui comunque*.

**macOS**

1. Estrarre lo `.zip` (`darwin-arm64` per i Mac con processore Apple, `darwin-amd64` per quelli Intel).
2. Al primo avvio dal Terminale macOS blocca i programmi scaricati non firmati. Si sblocca con:

```
xattr -d com.apple.quarantine ./scopuseye
```

La GUI per macOS va compilata su un Mac (vedi 3.3): i pacchetti prodotti da Linux contengono solo la CLI.

### 3.2 Dai sorgenti

Serve Go 1.26 o successivo (https://go.dev/dl/). Il file `go.mod` indica la toolchain 1.26.12, che `go` scarica da solo se manca.

```
git clone https://github.com/guidocauli/scopuseye
cd scopuseye
go build -o scopuseye ./cmd/scopuseye
```

La GUI è un modulo separato e richiede un compilatore C e le librerie di sviluppo:

| Sistema | Pacchetti |
|---|---|
| Debian / Ubuntu | `gcc libgl1-mesa-dev xorg-dev libwayland-dev libxkbcommon-dev` |
| Fedora / RHEL | `gcc mesa-libGL-devel libXrandr-devel libXcursor-devel libXinerama-devel libXi-devel libXxf86vm-devel wayland-devel libxkbcommon-devel` |
| Arch | `gcc mesa libxrandr libxcursor libxinerama libxi libxxf86vm wayland libxkbcommon` |
| macOS | Xcode Command Line Tools (`xcode-select --install`) |
| Windows | MSYS2 con `mingw-w64-x86_64-gcc` |

```
cd gui
go build -o scopuseye-gui ./cmd/scopuseye-gui                   # X11, Windows, macOS
go build -tags wayland -o scopuseye-gui-wayland ./cmd/scopuseye-gui   # Wayland nativo
```

### 3.3 Compilare per tutte le piattaforme: `build.sh`

Dalla cartella del progetto:

```
./build.sh                                   # CLI + GUI, archivi in ./dist
./build.sh --formats tar,zip,deb,rpm,arch    # anche i pacchetti Linux
./build.sh --targets linux/amd64,windows/amd64
./build.sh --no-gui                          # solo la CLI
./build.sh --clean                           # svuota ./dist
./build.sh --help
```

| Formato | Risultato |
|---|---|
| `tar` | `.tar.gz` per Linux e FreeBSD |
| `zip` | `.zip` per Windows e macOS |
| `bin` | cartelle con i soli eseguibili, in `dist/bin/` |
| `deb`, `rpm`, `arch` | pacchetti Linux (creati con nfpm, installato da solo se manca) |

In `dist/` c'è anche `SHA256SUMS` per verificare i file (`sha256sum -c SHA256SUMS`).

La CLI si compila per Linux (amd64, arm64, armv7), Windows (amd64, arm64), macOS (amd64, arm64) e FreeBSD (amd64) da qualunque sistema. La GUI richiede un compilatore C per la piattaforma di destinazione:

| GUI per | Cosa serve sul computer che compila |
|---|---|
| Linux amd64 | `gcc` e le librerie del 3.2 |
| Linux arm64 | `aarch64-linux-gnu-gcc` e le stesse librerie per arm64 (multiarch) |
| Windows amd64 | `x86_64-w64-mingw32-gcc` (pacchetto `gcc-mingw-w64-x86-64` o `mingw-w64-gcc`) |
| macOS | un Mac con Xcode, oppure osxcross |

Le piattaforme per cui manca il compilatore vengono **saltate** e segnalate nel riepilogo finale; lo script termina con errore solo se qualcosa fallisce davvero.

### 3.4 Verificare l'installazione

```
scopuseye version
```

Deve stampare `scopuseye Guido Cauli v0.5.0` (o la versione installata).

---

## 4. Configurazione

### 4.1 Creare il file di configurazione

```
scopuseye config init
```

Crea `~/.config/scopuseye/config.toml` (su Windows `%AppData%\scopuseye\config.toml`, su macOS `~/Library/Application Support/scopuseye/config.toml`) con permessi 0600: il file contiene segreti e solo l'utente può leggerlo. `scopuseye config path` mostra dov'è.

### 4.2 Compilare il profilo

Aprire il file con un editor. La parte da compilare è il profilo:

```toml
default_profile = "cnr"

[profiles.cnr]
apikey          = "0123456789abcdef0123456789abcdef"
insttoken       = ""                 # solo fuori dalla rete dell'ente
unpaywall_email = "nome.cognome@ente.it"
# rps           = 8                  # richieste al secondo (limite Elsevier: 9)
```

Si possono avere più profili (ad esempio uno per chiave) e sceglierli con `-p nome` su qualunque comando.

Dalla GUI lo stesso si fa da *File → Impostazioni…* (vedi 13.6).

### 4.3 Variabili d'ambiente

Prevalgono sul file e sono comode per script e server:

| Variabile | Uso |
|---|---|
| `SCOPUSEYE_APIKEY` | API key |
| `SCOPUSEYE_INSTTOKEN` | insttoken |
| `SCOPUSEYE_UNPAYWALL_EMAIL` | email per Unpaywall |
| `SCOPUSEYE_BASEURL` | indirizzo delle API (solo per test) |
| `SCOPUSEYE_CONFIG` | percorso del file di configurazione |
| `SCOPUSEYE_DATA` | cartella dei dati (database, full text, esportazioni) |
| `SCOPUSEYE_REMOTE`, `SCOPUSEYE_TOKEN` | server e token per TUI e GUI in modalità remota |

### 4.4 Controllare la configurazione

```
scopuseye config show
```

Mostra file, cartella dei dati, database e profili, con le chiavi mascherate.

### 4.5 Verificare le API: `selftest`

Prima di qualunque estrazione conviene eseguire:

```
scopuseye selftest
```

Con circa quattro chiamate verifica, in ordine:

1. **Scopus Search**: la chiave funziona, la query di prova ha risultati, le quote sono leggibili;
2. **Lettura dei record**: i record arrivano con EID, titolo, anno e DOI;
3. **Abstract Retrieval**: abstract, autori e riferimenti di un documento;
4. **Full text Elsevier**: se l'ente ha diritto al PDF di un articolo Elsevier del campione;
5. **Unpaywall**: se il servizio risponde (solo con `unpaywall_email` impostata).

Ogni riga è marcata **OK**, **ATTENZIONE**, **ERRORE** o **SALTATO** con una spiegazione. Le attenzioni più comuni:

- *nessun diritto di accesso* al full text: normale se la rivista del campione non è in abbonamento. Si riprova con una rivista sicuramente sottoscritta dall'ente: `scopuseye selftest --doi 10.1016/...`;
- *nessun riferimento*: la vista completa dell'Abstract Retrieval non è abilitata per la chiave.

Opzioni: `--query` (un'altra query di prova), `--doi` (un DOI Elsevier per il full text), `--save DIR` (salva le risposte grezze di Elsevier, utili per segnalare un problema). Dalla GUI: *Aiuto → Verifica le API Elsevier…*.

---

## 5. Primo utilizzo guidato

Obiettivo dell'esempio: raccogliere le pubblicazioni sul pangenoma dal 2015 al 2025, arricchirle, scaricare i PDF disponibili ed esportarle per Zotero ed Excel.

### Passo 1 — Quanti risultati?

```
scopuseye search 'TITLE-ABS-KEY(pangenome)' --count-only
```

Una sola chiamata: stampa il numero totale di risultati.

### Passo 2 — Un'occhiata ai risultati

```
scopuseye search 'TITLE-ABS-KEY(pangenome)' --limit 10
```

Mostra EID, anno, citazioni, primo autore, titolo e fonte dei primi dieci. Utile per capire se la query è quella giusta prima di estrarre tutto. Con `-f csv` o `-f jsonl` l'uscita è in formato macchina; `--sort -citedby-count` ordina per citazioni.

### Passo 3 — Quanto costerà?

```
scopuseye estimate 'TITLE-ABS-KEY(pangenome)'
```

Stima le chiamate e le settimane di quota per l'elenco completo (con la vista STANDARD e con COMPLETE) e per l'arricchimento. Una nota avverte se le quote usate nel calcolo sono valori tipici anziché quelli letti da Elsevier.

### Passo 4 — Creare il job

```
scopuseye job new 'TITLE-ABS-KEY(pangenome)' --name pangenoma \
    --split year --years 2015-2025 \
    --out ~/progetti/pangenoma --formats ris,xlsx
```

- `--split year --years 2015-2025`: una parte per anno, più piccola e veloce da riprendere;
- `--out`: la cartella del job (full text ed esportazioni);
- `--formats ris,xlsx`: a ogni aggiornamento i risultati vengono scritti in `job-1.ris` e `job-1.xlsx` nella cartella del job.

Il comando stampa il numero del job (qui `1`).

Dalla TUI (tasto **n**) o dalla GUI (*Nuovo job…*) lo stesso si fa con la **procedura guidata**, che porta passo per passo da query, conteggio e stima del costo fino alla scelta della cartella con il selettore (capitoli 12 e 13).

### Passo 5 — Eseguire il job

```
scopuseye job run 1
```

Scarica l'elenco dei documenti, parte per parte, mostrando l'avanzamento. Si può interrompere in qualunque momento con **Ctrl+C**: rilanciando lo stesso comando riprende da dove era rimasto. Se la quota settimanale finisce il job si sospende; con `--wait` attende il rinnovo e prosegue da solo.

A fine estrazione nella cartella del job compaiono `job-1.ris` e `job-1.xlsx`.

### Passo 6 — Controllare lo stato

```
scopuseye job status 1
```

Mostra stato, cartella, formati, numero di documenti e l'avanzamento di ogni parte.

### Passo 7 — Arricchire

```
scopuseye enrich --job 1 --min-cited 10 --limit 2000
```

Scarica abstract e riferimenti dei documenti del job con almeno 10 citazioni, al massimo 2000 in questa esecuzione, partendo dai più citati. Rilanciato, prosegue con i successivi. Al termine i file di esportazione del job vengono aggiornati.

### Passo 8 — Vedere cosa si può scaricare

```
scopuseye fetch --job 1 --dry-run
```

Dice quanti full text verrebbero tentati e quanti DOI sono Elsevier, senza scaricare nulla.

### Passo 9 — Scaricare il full text

```
scopuseye fetch --job 1 --limit 200
```

I PDF finiscono in `~/progetti/pangenoma/<anno>/<doi>.pdf`. Il riepilogo finale distingue scaricati, non autorizzati, non open access, non disponibili ed errori (vedi 9.4).

### Passo 10 — Esportare in altri formati

```
scopuseye export --job 1 -f bibtex,csljson
```

Scrive `job-1.bib` e `job-1.csl.json` nella cartella del job.

### Passo 11 — Consultare

```
scopuseye stats --job 1
scopuseye tui
```

La TUI (capitolo 12) permette di sfogliare, filtrare e leggere i documenti.

---

## 6. Scrivere le query Scopus

scopuseye passa la query a Scopus così com'è: vale la sintassi della *ricerca avanzata* di Scopus.

### 6.1 Campi più usati

| Campo | Cerca in | Esempio |
|---|---|---|
| `TITLE-ABS-KEY()` | titolo, abstract, parole chiave | `TITLE-ABS-KEY("machine learning")` |
| `TITLE()` | solo titolo | `TITLE(genome)` |
| `ABS()` | solo abstract | `ABS(metagenomics)` |
| `KEY()` | parole chiave | `KEY(CRISPR)` |
| `AUTHOR-NAME()` | nome dell'autore | `AUTHOR-NAME(rossi, m)` |
| `AU-ID()` | identificativo Scopus dell'autore | `AU-ID(12345678900)` |
| `AFFIL()` | affiliazione (testo) | `AFFIL("Consiglio Nazionale delle Ricerche")` |
| `AF-ID()` | identificativo Scopus dell'ente | `AF-ID(60021199)` |
| `AFFILCOUNTRY()` | paese dell'affiliazione | `AFFILCOUNTRY(Italy)` |
| `AFFILCITY()` | città dell'affiliazione | `AFFILCITY(Bari)` |
| `SRCTITLE()` | rivista o atti | `SRCTITLE("Nucleic Acids Research")` |
| `ISSN()` | ISSN della rivista | `ISSN(0305-1048)` |
| `DOI()` | DOI | `DOI(10.1093/nar/gkab1024)` |
| `PUBYEAR` | anno | `PUBYEAR > 2018`, `PUBYEAR IS 2020`, `PUBYEAR < 2010` |
| `DOCTYPE()` | tipo di documento | `DOCTYPE(ar)` articolo, `re` review, `cp` atti, `ch` capitolo |
| `LANGUAGE()` | lingua | `LANGUAGE(english)` |
| `OPENACCESS()` | solo open access | `OPENACCESS(1)` |
| `SUBJAREA()` | area disciplinare | `SUBJAREA(MEDI)`, `SUBJAREA(BIOC)` |

### 6.2 Operatori

- `AND`, `OR`, `AND NOT`: combinano le condizioni. Senza parentesi Scopus applica prima `OR`, poi `AND`, poi `AND NOT`: conviene usare sempre le parentesi.
- `"frase"`: frase con variazioni minime (plurali, punteggiatura); `{frase}`: frase esatta.
- `*` e `?`: caratteri jolly (`genom*` trova genome, genomes, genomic…).
- `W/n`: entro *n* parole in qualunque ordine; `PRE/n`: la prima precede la seconda entro *n* parole. Es. `TITLE-ABS-KEY(pan W/2 genome)`.

### 6.3 Esempi

```
TITLE-ABS-KEY(pangenome OR "pan-genome") AND PUBYEAR > 2014 AND DOCTYPE(ar)
AF-ID(60021199) AND PUBYEAR IS 2024
TITLE-ABS-KEY("long read*" W/3 sequencing) AND AFFILCOUNTRY(Italy) AND NOT DOCTYPE(cp)
```

### 6.4 Provare prima di estrarre

Una query sbagliata viene rifiutata da Elsevier con un messaggio (ad esempio *Error translating query*), che scopuseye mostra. Conviene sempre partire da `search --count-only` e `search --limit 10`, oppure dalla scheda **Cerca** della TUI o della GUI.

La divisione per anno aggiunge da sola `AND PUBYEAR IS <anno>` alla query: non serve scriverla.

---

## 7. I job in dettaglio

### 7.1 Creare un job

```
scopuseye job new '<query>' [opzioni]
```

| Opzione | Effetto |
|---|---|
| `--name NOME` | nome leggibile |
| `--view STANDARD\|COMPLETE` | vista della ricerca (vedi 7.2) |
| `--split year --years A-B` | una parte per ogni anno dell'intervallo |
| `--out DIR` | cartella di output del job |
| `--formats F1,F2` | formati di esportazione automatica |
| `--run` | esegue subito |
| `--wait` | con `--run`: a quota esaurita attende il rinnovo |

### 7.2 Vista STANDARD o COMPLETE

| | STANDARD | COMPLETE |
|---|---|---|
| Documenti per chiamata | 200 | 25 |
| Autori | solo il primo | tutti, con affiliazioni |
| Abstract | no | sì (se disponibile) |
| Costo in quota | 1× | 8× |

Di solito conviene **STANDARD** e poi l'arricchimento solo sui documenti che interessano: a parità di quota si coprono molti più documenti. COMPLETE è utile per estrazioni piccole in cui servono subito tutti gli autori.

Alcune chiavi non hanno accesso alla vista COMPLETE: in quel caso Elsevier risponde con un errore di autorizzazione.

### 7.3 Divisione per anno

Con la paginazione a cursore usata da scopuseye non c'è il limite di 5000 risultati della paginazione classica, quindi la divisione per anno non è obbligatoria. È comunque consigliata per estrazioni grandi:

- ogni parte è più piccola e, se un cursore scade, si ricomincia solo quella parte;
- l'avanzamento è più leggibile;
- i PDF finiscono già divisi per anno.

### 7.4 Eseguire, interrompere, riprendere

```
scopuseye job run 1          # esegue o riprende
scopuseye job run 1 --wait   # e attende il rinnovo della quota se serve
```

- **Ctrl+C**: si ferma subito; codice di uscita 130. Lo stato è salvato.
- **Quota esaurita**: il job passa a *pausa (quota)*; codice di uscita 75 (utile negli script). Rilanciare dopo il rinnovo, oppure usare `--wait`.
- **Cursore scaduto**: se una parte resta ferma troppo a lungo il cursore di Scopus scade; scopuseye ricomincia quella parte dall'inizio senza creare duplicati.
- **Un solo esecutore**: un job viene eseguito da un solo processo alla volta, anche se server, CLI e GUI usano gli stessi dati. Un secondo tentativo viene rifiutato con *il job è in esecuzione*. Se un processo termina in modo anomalo, dopo un paio di minuti il job risulta *in pausa* e si può riprendere.

### 7.5 Stati di un job

| Stato | Significato |
|---|---|
| in attesa (`pending`) | creato, mai eseguito |
| in esecuzione (`running`) | un processo lo sta eseguendo |
| in pausa (`paused`) | interrotto (Ctrl+C, chiusura, processo terminato) |
| pausa quota (`paused_quota`) | quota esaurita; indica quando si rinnova |
| completato (`done`) | tutte le parti scaricate |
| errore (`error`) | errore non recuperabile (es. query non valida); il messaggio è in `job status` |

### 7.6 Elenco, stato, eliminazione

```
scopuseye job list
scopuseye job status 1
scopuseye job rm 1
```

Eliminare un job **non** elimina i documenti né i file: restano nell'archivio, possono appartenere anche ad altri job e restano consultabili.

### 7.7 Cartella di output

```
scopuseye job dir 1 /dati/progetti/pangenoma   # imposta
scopuseye job dir 1                            # torna alla predefinita
```

Nella cartella del job finiscono:

- il full text: `<cartella>/<anno>/<doi>.pdf` (o `.xml`); `nd/` per i documenti senza anno;
- le esportazioni senza `-o`: `<cartella>/job-N.<estensione>`.

Senza cartella il full text va in `<data_dir>/files` e le esportazioni automatiche in `<data_dir>/exports/job-N`. Cambiando cartella i file già scaricati non vengono spostati. Nella TUI e nella GUI la cartella si sceglie con il selettore (12.5 e 13.2).

### 7.8 Formati di esportazione automatica

```
scopuseye job formats 1 csv,xlsx,ris   # imposta
scopuseye job formats 1                # disattiva
```

I formati scelti vengono riscritti nella cartella del job a fine estrazione, arricchimento e download che riguardano il job (anche se l'operazione si è fermata per la quota), così i file sono sempre allineati con l'archivio. I formati disponibili sono nel capitolo 10.

### 7.9 Modificare un job

```
scopuseye job edit 1 --name pangenoma-2             # solo il nome
scopuseye job edit 1 --out /dati/pan --formats ris  # cartella e formati
scopuseye job edit 1 --years 2010-2025              # nuova divisione per anno
scopuseye job edit 1 --query 'TITLE(pangenome)' --view COMPLETE
```

Cambiano solo i campi indicati (`--out ""` torna alla cartella predefinita, `--formats ""` toglie l'esportazione automatica). Due tipi di modifica:

- **nome, cartella, formati**: il job resta com'è, con i suoi documenti e il suo stato;
- **query, vista, divisione o anni** (la *definizione*): l'estrazione **ricomincia da zero**. Le parti vengono ricreate e i documenti già scaricati escono dal job; restano però nell'archivio, con abstract, riferimenti e full text, e rientrano nel job quando vengono ritrovati, senza costare di nuovo l'arricchimento o il download.

La definizione non si può cambiare mentre il job è in esecuzione: prima lo si ferma.

### 7.10 Duplicare un job

```
scopuseye job dup 1                         # nome: "<nome> (copia)"
scopuseye job dup 1 --name variante --run   # e lo esegue subito
```

La copia ha la stessa query, vista, divisione, cartella di output e formati, e parte da zero. È il modo più rapido per provare una variante (un'altra vista, altri anni) senza toccare l'originale: nella procedura guidata della TUI e della GUI la copia si può modificare prima di crearla.

### 7.11 Rieseguire un job

```
scopuseye job rerun 1          # ricomincia dall'inizio ed esegue
scopuseye job rerun 1 --wait   # e attende il rinnovo della quota se serve
```

Serve ad aggiornare un job già completato, ad esempio per raccogliere le pubblicazioni uscite nel frattempo. Cursori e contatori ripartono da zero; i documenti già nel job restano e quelli ritrovati non vengono duplicati. Il costo è quello di una nuova estrazione (quota Search); arricchimenti e full text già fatti non si ripetono.

---

## 8. Arricchimento: abstract e riferimenti

### 8.1 Cosa aggiunge

Per ogni documento: abstract, elenco completo degli autori con affiliazioni, parole chiave, riferimenti bibliografici (titolo, autori, fonte, anno). Costa **una chiamata per documento** sulla quota Abstract Retrieval.

### 8.2 Comando

```
scopuseye enrich [--job N] [--min-cited N] [--years A-B]
                 [--limit N] [--workers N] [--wait]
```

| Opzione | Effetto |
|---|---|
| `--job N` | solo i documenti del job (senza: tutto l'archivio) |
| `--min-cited N` | solo i documenti con almeno N citazioni |
| `--years A-B` | solo gli anni indicati |
| `--limit N` | al massimo N documenti in questa esecuzione |
| `--workers N` | richieste in parallelo (default 4, massimo 16) |
| `--wait` | a quota esaurita attende il rinnovo |

I documenti vengono elaborati **dal più citato al meno citato**: se la quota finisce, quelli già arricchiti sono i più importanti.

### 8.3 Esiti

- **arricchiti**: dati completi salvati;
- **non disponibili**: Scopus non ha il dettaglio (si prova anche per DOI); il documento non viene più ritentato;
- **errori**: un problema con quel documento; resta da arricchire e verrà ritentato al giro successivo. Dopo 10 errori di fila l'arricchimento si ferma, perché il problema è generale (rete, servizio);
- **rimasti**: non elaborati in questa esecuzione (limite, quota, interruzione).

Un errore di autorizzazione (401/403) ferma subito tutto: riguarda la chiave, non i documenti.

---

## 9. Full text: PDF e XML

### 9.1 Da dove arriva

Per ogni documento con DOI:

1. **Elsevier** (ScienceDirect, DOI che iniziano con `10.1016/`): il PDF arriva solo se l'abbonamento dell'ente dà diritto all'articolo.
2. **Unpaywall**: se Elsevier non lo concede o l'editore è un altro, si cercano versioni open access dichiarate (archivi istituzionali, PubMed Central, editori OA). Al massimo tre tentativi per documento.

I documenti senza DOI vengono esclusi e contati a parte.

### 9.2 Comando

```
scopuseye fetch [--job N] [--min-cited N] [--years A-B] [--limit N]
                [--workers N] [--pdf] [--xml] [--source elsevier,oa]
                [--retry STATI] [--dir DIR] [--dry-run] [--wait]
```

| Opzione | Effetto |
|---|---|
| `--xml` | scarica anche l'XML full text (solo Elsevier); `--pdf=false` per solo XML |
| `--source elsevier` / `--source oa` | usa una sola fonte |
| `--retry error,not_oa` | ritenta i documenti già provati con questi esiti (`all` = tutto tranne quelli riusciti) |
| `--dir DIR` | destinazione esplicita (prevale sulla cartella del job) |
| `--dry-run` | mostra cosa verrebbe scaricato, senza scaricare |
| `--workers N` | download in parallelo (default 3, massimo 16) |

### 9.3 Dove finiscono i file

- con `--job N` e una cartella di output: `<cartella del job>/<anno>/<doi>.pdf`;
- altrimenti: `<data_dir>/files/<anno>/<doi>.pdf`;
- con `--dir`: `<dir>/<anno>/<doi>.pdf`.

Il nome deriva dal DOI (la prima `/` diventa `_`); se il DOI contiene caratteri che andrebbero persi si aggiunge un breve codice, così due DOI diversi non finiscono mai sullo stesso file. Ogni file è verificato (deve essere davvero un PDF) e il suo SHA-256 è registrato. I download avvengono in streaming: la memoria usata non dipende dalla dimensione del PDF, e una connessione interrotta viene ripresa.

### 9.4 Esiti per file

| Esito | Significato | Si ritenta con |
|---|---|---|
| ok | scaricato | — |
| no_entitlement | Elsevier: l'ente non ha diritto e non c'è una versione open access | `--retry no_entitlement` |
| not_oa | nessuna versione open access con PDF diretto | `--retry not_oa` |
| not_available | formato non ottenibile (es. XML di un articolo non Elsevier) | `--retry not_available` |
| error | problema temporaneo (rete, server) | ritentato da solo (`--retry error` è il default) |

### 9.5 Sicurezza dei download

Gli indirizzi dei PDF open access arrivano da Unpaywall, cioè da terzi: scopuseye rifiuta di scaricare da indirizzi privati, loopback o link-local, anche tramite redirect, così un server scopuseye non può essere usato per raggiungere la rete interna. Quando Elsevier rimanda (redirect) a un altro host, API key e insttoken vengono tolti dalla richiesta.

### 9.6 Condizioni d'uso

L'uso del full text Elsevier, e in particolare il text mining, è ammesso per fini non commerciali alle istituzioni abbonate, secondo i termini di Elsevier e del contratto dell'ente: verificare con la propria biblioteca prima di scaricare grandi quantità di articoli.

---

## 10. Consultare ed esportare i risultati

### 10.1 Statistiche

```
scopuseye stats            # tutto l'archivio
scopuseye stats --job 1
```

Documenti, arricchiti, non disponibili, riferimenti e stato dei full text per formato.

### 10.2 Un singolo documento

```
scopuseye show 2-s2.0-85012345678
scopuseye show 10.1016/j.cell.2020.01.001
scopuseye show 10.1016/j.cell.2020.01.001 --json
```

Se il documento non è ancora arricchito, `show` lo arricchisce al volo (una chiamata); `--local` evita ogni chiamata e mostra solo ciò che c'è nell'archivio.

### 10.3 Formati di esportazione

| Formato | Estensione | Uso |
|---|---|---|
| `jsonl` | `.jsonl` | un documento per riga, completo; ideale per elaborazioni con script |
| `json` | `.json` | un unico array JSON |
| `csv` | `.csv` | fogli di calcolo, R, pandas |
| `tsv` | `.tsv` | come CSV, separato da tabulazioni |
| `xlsx` | `.xlsx` | Excel / LibreOffice: foglio *Documenti* e, se ci sono, foglio *Riferimenti* |
| `bibtex` | `.bib` | LaTeX |
| `ris` | `.ris` | Zotero, Mendeley, EndNote |
| `csljson` | `.csl.json` | Zotero, pandoc, citeproc |

Note:

- nei CSV e TSV le celle di testo che iniziano con `=`, `+`, `-` o `@` sono precedute da un apostrofo, perché Excel non le esegua come formule (i testi vengono da terzi); in Excel (`xlsx`) il testo resta testo senza modifiche;
- in Excel un abstract oltre 32.767 caratteri (limite di Excel) viene troncato; oltre 1.048.576 righe conviene CSV o JSONL;
- in BibTeX il DOI è scritto senza modifiche (è un campo verbatim) e le chiavi non si ripetono mai (`Rossi2020`, `Rossi2020a`… `Rossi2020aa`);
- per i documenti non arricchiti c'è solo il primo autore.

### 10.4 Comando

```
scopuseye export [--job N] -f FORMATI [-o FILE|CARTELLA|-] [--refs]
```

Esempi:

```
# tutto l'archivio in un file
scopuseye export -f csv -o tutto.csv
# nella cartella del job: job-1.bib
scopuseye export --job 1 -f bibtex
# un file per formato nella cartella del job
scopuseye export --job 1 -f csv,xlsx,ris
# un file per formato in /tmp/uscita
scopuseye export --job 1 -f json,ris -o /tmp/uscita/
# sullo standard output
scopuseye export --job 1 -f jsonl --refs -o -
```

`--refs` include i riferimenti bibliografici in JSONL, JSON ed Excel. Le esportazioni con più formati e quelle automatiche li includono sempre dove il formato li prevede.

Il file viene scritto in modo atomico: se il formato è sbagliato o qualcosa va storto, un file esistente non viene toccato e non restano file a metà.

---

## 11. Quote e limiti di Elsevier

### 11.1 Quote tipiche

Le quote dipendono dalla chiave e dall'ente; queste sono le impostazioni predefinite indicate da Elsevier:

| API | Usata per | Quota settimanale | Richieste al secondo |
|---|---|---|---|
| Scopus Search | ricerca, job | 20.000 | 9 |
| Abstract Retrieval | arricchimento | 10.000 | 9 |
| Article Retrieval | full text Elsevier | 50.000 (illimitata per le chiavi da text mining) | 10 |

Le quote si rinnovano ogni sette giorni. scopuseye legge i valori reali dagli header di ogni risposta e li conserva.

### 11.2 Vedere le quote

```
scopuseye quota            # ultimo stato noto
scopuseye quota --refresh  # con una chiamata di prova (1 unità di Search)
scopuseye quota --forget   # dimentica lo stato noto (quota già rinnovata)
```

### 11.3 Comportamento a quota esaurita

- il lavoro si ferma senza perdere nulla; con `--wait` attende il rinnovo e riprende da solo;
- finché la quota risulta esaurita scopuseye non fa chiamate inutili; se Elsevier l'ha rinnovata in anticipo, `quota --forget` sblocca subito;
- le limitazioni momentanee (troppe richieste al secondo) vengono ritentate da sole con attese crescenti.

### 11.4 Stime

`estimate` usa le quote reali se le conosce, altrimenti quelle tipiche e lo segnala. Una stima su 100.000 documenti: elenco con STANDARD 500 chiamate (2,5% della quota settimanale di Search), arricchimento 100.000 chiamate, cioè circa 10 settimane di quota Abstract: per questo conviene arricchire per priorità (`--min-cited`, `--limit`).

---

## 12. L'interfaccia testuale (TUI)

### 12.1 Avvio

```
scopuseye tui
scopuseye tui -p altroprofilo
```

Funziona in qualunque terminale, anche via SSH. Il mouse scorre le liste e cambia scheda; per selezionare testo nel terminale di solito basta tenere premuto **Maiusc**. **?** mostra l'elenco completo dei tasti in ogni momento.

### 12.2 Le schede

Si passa da una all'altra con **1**, **2**, **3**, **4**, con **Tab** o con un clic.

**1 Job** — elenco dei job con stato, avanzamento e parti.

| Tasto | Azione |
|---|---|
| ↑ ↓ (o j k), g G | muovi, inizio, fine |
| Invio | dettaglio del job (parti, statistiche, cartella, formati) |
| n | nuovo job (procedura guidata) |
| m | modifica il job (procedura guidata) |
| c | duplica il job (procedura guidata) |
| x | avvia o riprendi |
| R | riesegui dall'inizio (con conferma) |
| e | arricchimento (modulo con le opzioni) |
| f | full text (modulo con formati, fonti, ritenta) |
| o | cartella di output |
| F | formati di esportazione automatica (ed esportazione immediata) |
| w | esporta su un file |
| d | elimina (con conferma) |

Gli stessi tasti funzionano nel dettaglio del job; lì **s** e **S** ordinano la tabella delle parti.

**2 Documenti** — l'archivio, 200 documenti per pagina.

| Tasto | Azione |
|---|---|
| / | cerca nel testo (titolo, autore, fonte, DOI, abstract) |
| c | citazioni minime (10, 100, 1000) |
| a | solo arricchiti / non arricchiti / tutti |
| p | con PDF / senza / tutti |
| J | filtra per job (scorre i job) |
| x | azzera i filtri |
| ← → | pagina precedente / successiva |
| Invio | dettaglio del documento |
| w | esporta |

Nel **dettaglio del documento**: ↑ ↓ PgSu PgGiù scorrono, **s** salva il full text su un file, **Esc** torna indietro.

**Ordinare gli elenchi.** Tutti gli elenchi (job, parti, documenti, risultati della ricerca, task) si ordinano per colonna. **s** passa alla colonna successiva, **S** inverte il verso; con il mouse basta un clic sull'intestazione della colonna (un secondo clic inverte il verso). La colonna ordinata è evidenziata con ▲ (crescente) o ▼ (decrescente). I documenti sono ordinati dall'archivio, quindi l'ordine vale per tutte le pagine; negli altri elenchi la selezione resta sull'elemento scelto anche quando l'ordine cambia.

**3 Cerca** — ricerche al volo, senza salvare.

| Tasto | Azione |
|---|---|
| (scrivere) | la query; **Invio** cerca; **Esc** termina la modifica |
| / | modifica di nuovo la query |
| v | vista STANDARD / COMPLETE |
| l | quanti risultati mostrare (25, 100, 200) |
| e | stima del costo dell'estrazione |
| Invio | dettaglio del risultato selezionato |
| n | crea un job con questa query |

**4 Stato** — quote, statistiche dell'archivio, task in corso o conclusi.

| Tasto | Azione |
|---|---|
| ↑ ↓ | scegli il task e leggi il suo log |
| c | annulla il task selezionato (il lavoro fatto resta) |
| u | azzera lo stato noto delle quote |
| r | aggiorna |

### 12.3 I moduli

Arricchimento, full text, esportazione e cartella si compilano in moduli:

- **Tab** / ↑ ↓: campo successivo / precedente;
- ← → o **spazio**: cambia una scelta; **spazio**: attiva una casella; nelle scelte multiple ← → scelgono l'opzione e **spazio** la attiva;
- **Invio**: campo successivo, sull'ultimo conferma; **Ctrl+S**: conferma da qualunque campo;
- **Ctrl+O** nei campi cartella o file: apre il selettore di cartelle (12.5);
- **Esc**: annulla.

Un valore non valido (ad esempio un anno non numerico) viene segnalato nel modulo, che resta aperto.

### 12.4 La procedura guidata dei job

Nuovo job (**n**, anche da **Cerca** con **n**), modifica (**m**) e copia (**c**) usano la stessa procedura in cinque passi, indicati in alto:

1. **Query**: query e nome. **Ctrl+T** conta i risultati con una sola chiamata.
2. **Estrazione**: vista STANDARD o COMPLETE, divisione per anno con anno iniziale e finale.
3. **Costo**: stima automatica di chiamate e settimane di quota per estrazione e arricchimento.
4. **Output**: cartella di output (**Ctrl+O** per sfogliare) e formati di esportazione automatica.
5. **Riepilogo**: tutto ciò che si è scelto; per un job nuovo la casella *Avvia subito*, per una modifica *Esegui di nuovo dall'inizio dopo il salvataggio*.

**Invio** (sull'ultimo campo) o **PgGiù** vanno al passo successivo, **Esc** o **PgSu** al precedente (al primo passo Esc annulla); all'ultimo passo **Invio** o **Ctrl+S** confermano. Ogni passo controlla i suoi valori prima di proseguire. Tornando indietro i valori già inseriti restano.

In modifica, se cambiano query, vista o divisione, il riepilogo avvisa che l'estrazione ricomincerà da zero (7.9). In modifica vengono salvati solo i campi cambiati.

### 12.5 Il selettore di cartelle

Si apre con **Ctrl+O** da un campo cartella o file. In alto c'è la cartella corrente, sotto le sue sottocartelle:

- ↑ ↓ scelgono la riga; **Invio** (o →) apre la cartella evidenziata;
- la prima riga, `✓ usa questa cartella`, con **Invio**: sceglie la cartella corrente;
- la riga `↑ cartella superiore`, oppure ← o Backspace: sale di un livello;
- **n**: nuova sottocartella; si scrive il nome e la si sceglie (viene creata quando la si usa);
- **Esc**: annulla.

Per i file (esportazione, salvataggio del full text) si sceglie la cartella e il nome del file viene aggiunto da solo. Con un server remoto le cartelle di output dei job sono quelle del server, sotto la sua radice dei dati; i file esportati invece si salvano sul computer locale e il selettore mostra le cartelle locali.

### 12.6 Uscire

**q** (o Ctrl+C). Se ci sono task in corso la TUI chiede conferma: uscendo vengono interrotti, ma lo stato è salvato e si riprendono.

### 12.7 Su un server remoto

```
export SCOPUSEYE_TOKEN=se_...
scopuseye tui --remote https://server:8480
```

I task girano sul server e continuano anche chiudendo la TUI. Esportazioni e file salvati dalla TUI finiscono sul computer locale; le cartelle di output dei job sono relative alla radice dei dati del server.

---

## 13. L'interfaccia grafica (GUI)

### 13.1 Avvio

- **Linux**: `scopuseye-gui` (o dal menu delle applicazioni, se installata da pacchetto). Su Wayland nativo: `scopuseye-gui-wayland`; la versione normale funziona comunque tramite XWayland.
- **Windows**: doppio clic su `scopuseye-gui.exe`.
- **macOS**: `scopuseye-gui`.

Opzioni: `--profile NOME`, `--remote URL` (con `SCOPUSEYE_TOKEN`), `--token`.

Se manca la API key la GUI si apre in **sola consultazione**: si possono sfogliare ed esportare i dati, non fare ricerche né download. La barra in basso lo segnala; si rimedia da *File → Impostazioni…*.

### 13.2 La finestra

Quattro schede (**Job**, **Documenti**, **Cerca**, **Stato**) e una barra di stato in basso. I dialoghi sono finestre vere: si spostano e ridimensionano, e la finestra principale resta nitida. Invio chiude i messaggi d'errore; le azioni che cancellano o sovrascrivono richiedono un clic sul pulsante (Invio non basta).

**Tabelle.** Un clic sull'intestazione di una colonna ordina la tabella per quella colonna; un secondo clic inverte il verso. La colonna ordinata ha ▲ o ▼ accanto al titolo. Per cambiare la larghezza di una colonna si trascina il bordo destro della sua intestazione (la linea sottile; il puntatore diventa una doppia freccia). Ordinamento e larghezze di ogni tabella restano alla riapertura del programma. Nella scheda Documenti l'ordinamento è fatto dall'archivio e vale per tutte le pagine.

**Scegliere una cartella.** Accanto ai campi cartella e file c'è *Sfoglia…*, che apre il selettore: in alto la cartella corrente (si può anche scrivere un percorso e premere Invio), *Su* e *Home* (con un server remoto *Radice*), sotto le sottocartelle (un clic ne apre una). *Usa questa cartella* sceglie la cartella corrente; *Nuova cartella…* ne chiede il nome e la sceglie (viene creata quando la si usa). Con un server remoto le cartelle di output dei job sono quelle del server, sotto la sua radice dei dati.

### 13.3 Scheda Job

Pulsanti: *Nuovo job…*, *Modifica…*, *Duplica…*, *Avvia / riprendi*, *Riesegui…*, *Arricchisci…*, *Full text…*, *Cartella di output…*, *Esportazione…*, *Elimina…*, *Aggiorna*.

**Creare un job**: *Nuovo job…* apre la procedura guidata, con i passi in alto e i pulsanti *Indietro* e *Avanti* in basso:

1. **Query**: query e nome; *Conta i risultati* li conta con una chiamata.
2. **Estrazione**: vista STANDARD o COMPLETE (con la spiegazione) e divisione per anno.
3. **Costo**: la stima compare da sola; *Ricalcola* la ripete.
4. **Output**: cartella di output con *Sfoglia…* e formati di esportazione automatica.
5. **Riepilogo**: le scelte fatte e la casella *Avvia subito l'estrazione* → *Crea*.

Invio, quando il cursore non è in un campo di testo, passa al passo successivo. Un valore mancante o non valido viene segnalato prima di proseguire.

**Modifica…** apre la stessa procedura con i valori del job selezionato; all'ultimo passo *Salva*. Se cambiano query, vista o divisione, il riepilogo avvisa che l'estrazione ricomincia da zero (7.9) e Invio non basta per confermare: serve il clic su *Salva*. La casella *Esegui di nuovo dall'inizio dopo il salvataggio* riesegue il job subito.

**Duplica…** apre la procedura con i valori del job e il nome «(copia)»: si può cambiare qualunque cosa prima di *Crea la copia*.

**Riesegui…** chiede conferma e riesegue il job dall'inizio (7.11).

Selezionando un job, sotto compaiono il dettaglio (stato, query, statistiche, cartella, formati, eventuali errori o la data di ripresa dopo la quota) e la tabella delle parti.

**Esportazione…** apre la scelta dei formati automatici del job, con *Salva formati* e *Salva ed esporta ora*.

### 13.4 Scheda Documenti

Filtri in alto (testo, job, anni, citazioni minime, arricchiti, PDF) → *Applica*; l'ordine si sceglie con un clic sulle intestazioni. In basso la paginazione, *Dettagli…* ed *Esporta…*. Il dettaglio mostra il testo completo (selezionabile e copiabile) e i pulsanti per salvare PDF o XML scaricati.

### 13.5 Schede Cerca e Stato

**Cerca**: query, vista, numero di risultati; *Cerca*, *Solo conteggio*, *Stima*, *Crea job da questa query…*; un clic su un risultato apre il dettaglio.

**Stato**: quote, statistiche, tabella dei task con il log del task selezionato; *Annulla task* e *Azzera stato quote*.

### 13.6 Menu

- **File → Impostazioni…**: profilo, API key, insttoken, URL, richieste al secondo, email Unpaywall. Le modifiche valgono subito; i task già in corso terminano con quelle precedenti.
- **File → Token API…**: crea e revoca i token del server API (vedi 14.2).
- **Aiuto → Guida rapida**, **Verifica le API Elsevier…** (il `selftest`), **Informazioni**.

---

## 14. Il server API

Il server rende disponibili i dati e le operazioni a frontend web, script e a TUI e GUI su altri computer.

### 14.1 Avvio rapido (solo locale)

```
scopuseye token add --name personale --scope rw
scopuseye serve
```

Il token viene mostrato **una sola volta**: va copiato subito. Il server ascolta su `127.0.0.1:8480`.

### 14.2 Token

```
scopuseye token add --name frontend --scope ro   # sola lettura
scopuseye token add --name script --scope rw     # lettura e modifica
scopuseye token list
scopuseye token rm frontend
```

Nel file `tokens.json` (nella cartella dei dati) resta solo l'hash SHA-256 del token. Aggiunte e revoche valgono senza riavviare il server. I token `ro` possono solo leggere.

### 14.3 Esporre il server in rete

Fuori da loopback il server richiede TLS:

```
scopuseye serve --listen 0.0.0.0:8480 \
    --tls-cert /etc/ssl/scopuseye.pem --tls-key /etc/ssl/scopuseye.key
```

Dietro un reverse proxy che gestisce TLS (nginx, Apache, Caddy):

```
scopuseye serve --listen 127.0.0.1:8480
# oppure, se il proxy è su un'altra macchina:
scopuseye serve --listen 10.0.0.5:8480 --allow-plain-http
```

Altre opzioni: `--allow-origin https://frontend.example.org` (CORS per un frontend web), `--output-root DIR` (radice delle cartelle di output dei job creati via API; default `<data_dir>/output`). Le stesse impostazioni si possono scrivere nella sezione `[server]` del file di configurazione.

Via API le cartelle di output sono **relative alla radice**: un client non può far scrivere il server altrove, e le risposte non mostrano percorsi assoluti del server.

### 14.4 Esempi con curl

```
T=se_...                       # il token
S=http://127.0.0.1:8480/api/v1

curl -H "Authorization: Bearer $T" $S/jobs
curl -H "Authorization: Bearer $T" -H 'Content-Type: application/json' \
     -d '{"query":"TITLE(pangenome)","name":"pan",
          "export_formats":["csv","ris"]}' $S/jobs
curl -H "Authorization: Bearer $T" -H 'Content-Type: application/json' \
     -d '{"kind":"job_run","job_id":1}' $S/tasks
# avanzamento in diretta (SSE)
curl -N -H "Authorization: Bearer $T" $S/tasks/t1/events
curl -H "Authorization: Bearer $T" "$S/export?job=1&format=xlsx" -o job-1.xlsx
# modifica (solo i campi indicati), copia, riesecuzione
curl -X PATCH -H "Authorization: Bearer $T" -H 'Content-Type: application/json' \
     -d '{"name":"pan-2","year_from":2010,"year_to":2025}' $S/jobs/1
curl -X POST -H "Authorization: Bearer $T" $S/jobs/1/duplicate
# reset, poi POST /tasks con job_run
curl -X POST -H "Authorization: Bearer $T" $S/jobs/1/reset
# sottocartelle sotto la radice
curl -H "Authorization: Bearer $T" "$S/dirs?path=gruppo"
```

La specifica completa (OpenAPI) è in `/api/v1/openapi.yaml`. Rotte principali: `/search`, `/estimate`, `/jobs`, `/jobs/{id}` (GET, PATCH, DELETE), `/jobs/{id}/duplicate`, `/jobs/{id}/reset`, `/jobs/{id}/output_dir`, `/jobs/{id}/export_formats`, `/jobs/{id}/export`, `/tasks`, `/tasks/{id}/cancel`, `/tasks/{id}/events`, `/documents`, `/documents/{eid o doi}`, `/stats`, `/export`, `/files/{eid}/{pdf|xml}`, `/quota`, `/dirs`. In `/documents` il parametro `sort` accetta `year`, `cited`, `creator`, `title`, `source`, `doi`, `eid`, `enriched`, `pdf`, con `-` davanti per il verso decrescente.

### 14.5 Come servizio di sistema (Linux)

`/etc/systemd/system/scopuseye.service`:

```ini
[Unit]
Description=scopuseye API
After=network-online.target

[Service]
User=scopuseye
Environment=SCOPUSEYE_CONFIG=/etc/scopuseye/config.toml
Environment=SCOPUSEYE_DATA=/srv/scopuseye
ExecStart=/usr/bin/scopuseye serve --listen 127.0.0.1:8480
Restart=on-failure
NoNewPrivileges=true
ProtectSystem=strict
ReadWritePaths=/srv/scopuseye

[Install]
WantedBy=multi-user.target
```

```
sudo useradd --system --home /srv/scopuseye scopuseye
sudo systemctl enable --now scopuseye
```

Alla chiusura il server interrompe i task in corso salvandone lo stato: al riavvio si riprendono.

---

## 15. File, cartelle e copie di sicurezza

| Cosa | Dove (Linux) |
|---|---|
| Configurazione | `~/.config/scopuseye/config.toml` |
| Cartella dei dati | `~/.local/share/scopuseye` (o `data_dir`, o `SCOPUSEYE_DATA`) |
| Database | `<data_dir>/scopuseye.db` (SQLite) |
| Full text predefinito | `<data_dir>/files/<anno>/` |
| Esportazioni automatiche predefinite | `<data_dir>/exports/job-N/` |
| Token API | `<data_dir>/tokens.json` |
| Cartelle dei job via API | `<data_dir>/output/` (o `--output-root`) |

**Copia di sicurezza**: con scopuseye fermo basta copiare la cartella dei dati. Mentre è in esecuzione, per il database usare la copia di SQLite, che è coerente:

```
sqlite3 ~/.local/share/scopuseye/scopuseye.db ".backup /backup/scopuseye.db"
```

Le cartelle di output dei job vanno copiate a parte se sono fuori dalla cartella dei dati.

---

## 16. Risoluzione dei problemi

**`HTTP 401` o `403` su tutte le richieste.** La chiave non è valida, l'API non è inclusa nella chiave, oppure si è fuori dalla rete dell'ente senza insttoken. Verificare con `scopuseye selftest` e, se si è fuori sede, attivare la VPN o configurare l'insttoken.

**`quota esaurita`.** Normale per estrazioni grandi: il lavoro è salvato. Rilanciare dopo la data indicata, oppure usare `--wait`. Se la quota è stata rinnovata prima, `scopuseye quota --forget`.

**`Error translating query` / query non valida.** La sintassi della query non è accettata da Scopus (parentesi, virgolette, nomi dei campi). Vedi capitolo 6.

**`il job è in esecuzione (in questo o in un altro processo)`.** Lo stesso job sta girando in un altro processo (server, GUI, un altro terminale). Se quel processo è stato chiuso in modo anomalo, attendere un paio di minuti: il job torna disponibile da solo.

**Molti `no_entitlement` nel full text.** L'ente non ha diritto a quelle riviste. È normale per le riviste non sottoscritte; si può ritentare in seguito con `--retry no_entitlement` se l'abbonamento cambia.

**Molti `not_oa`.** Non esistono versioni open access con un PDF diretto. Verificare che `unpaywall_email` sia impostata.

**Solo il primo autore nei risultati.** È la vista STANDARD: arricchire i documenti (`enrich`) o usare la vista COMPLETE.

**La GUI non parte su Linux.** Mancano le librerie grafiche: installare quelle del capitolo 3.2 (versioni runtime, senza `-dev`, se non si compila). Su Wayland provare `scopuseye-gui-wayland`.

**La GUI parte in sola consultazione.** Manca la API key: *File → Impostazioni…*.

**Excel segnala troppe righe.** Oltre 1.048.576 documenti Excel non basta: usare CSV o JSONL.

**`selftest` dà ATTENZIONE su Unpaywall o full text.** Non è un errore: indica cosa non è disponibile con la configurazione attuale (email mancante, articolo non in abbonamento).

**Segnalare un problema.** Eseguire `scopuseye selftest --save /tmp/diagnosi` e allegare i file salvati (contengono solo risposte di Elsevier, non la chiave).

---

## 17. Riferimento rapido

### 17.1 Comandi

| Comando | Funzione |
|---|---|
| `search <query>` | ricerca al volo (`--limit`, `-f table\|jsonl\|csv`, `--count-only`, `--view`, `--sort`) |
| `estimate <query>` | stima di chiamate e settimane di quota (`--view`) |
| `job new <query>` | crea un job (`--name`, `--view`, `--split year --years A-B`, `--out`, `--formats`, `--run`, `--wait`) |
| `job list` | elenco dei job |
| `job status <id>` | stato e parti |
| `job run <id>` | esegue o riprende (`--wait`) |
| `job dir <id> [DIR]` | cartella di output |
| `job formats <id> [F]` | formati di esportazione automatica |
| `job edit <id>` | modifica (`--name`, `--query`, `--view`, `--split`, `--years`, `--out`, `--formats`) |
| `job dup <id>` | copia il job (`--name`, `--run`, `--wait`) |
| `job rerun <id>` | ricomincia dall'inizio ed esegue (`--wait`) |
| `job rm <id>` | elimina il job (i documenti restano) |
| `enrich` | abstract e riferimenti (`--job`, `--min-cited`, `--years`, `--limit`, `--workers`, `--wait`) |
| `fetch` | full text (`--job`, `--min-cited`, `--years`, `--limit`, `--workers`, `--pdf`, `--xml`, `--source`, `--retry`, `--dir`, `--dry-run`, `--wait`) |
| `show <eid\|doi>` | dettaglio di un documento (`--json`, `--local`) |
| `export` | esportazione (`--job`, `-f`, `-o`, `--refs`) |
| `stats` | statistiche (`--job`) |
| `quota` | quote (`--refresh`, `--forget`) |
| `selftest` | verifica delle API (`--query`, `--doi`, `--save`) |
| `tui` | interfaccia testuale (`--remote`, `--token`) |
| `serve` | server API (`--listen`, `--tls-cert`, `--tls-key`, `--allow-origin`, `--allow-plain-http`, `--output-root`, `--no-auth`) |
| `token add\|list\|rm` | token del server (`--name`, `--scope ro\|rw`) |
| `config init\|path\|show` | configurazione |
| `version` | versione |

Su ogni comando: `-p PROFILO` sceglie il profilo; `-h` mostra le opzioni.

### 17.2 Codici di uscita

| Codice | Significato |
|---|---|
| 0 | completato |
| 1 | errore (anche opzioni non valide) |
| 2 | comando mancante o sconosciuto |
| 75 | sospeso per quota esaurita: rilanciare dopo il rinnovo |
| 130 | interrotto (Ctrl+C): lo stato è salvato |

### 17.3 Esempio di script settimanale

```bash
#!/bin/sh
# Prosegue estrazione, arricchimento e download finché la quota lo consente.
scopuseye job run 1
scopuseye enrich --job 1 --min-cited 5
scopuseye fetch --job 1
# con "job formats 1 csv,ris,xlsx" i file nella cartella del job sono già aggiornati
```

Da pianificare con cron o un timer di systemd, ad esempio una volta al giorno: ogni esecuzione prosegue da dove era rimasta e si ferma da sola a quota esaurita (codice 75).
