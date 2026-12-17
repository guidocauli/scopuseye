package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/guidocauli/scopuseye/internal/oa"
	"github.com/guidocauli/scopuseye/internal/scopus"
	"github.com/guidocauli/scopuseye/internal/store"
)

// FetchOpts configura il download del full text.
type FetchOpts struct {
	JobID    int64
	MinCited int
	YearFrom int
	YearTo   int
	Limit    int // massimo di documenti in questa esecuzione (0 = tutti)
	Workers  int
	Formats  []string // pdf, xml
	Elsevier bool     // via Article Retrieval (richiede entitlement)
	OA       bool     // via Unpaywall (solo versioni open access)
	Retry    []string // stati da ritentare oltre ai documenti mai provati; "all"
	DryRun   bool
	// Dir: cartella di destinazione esplicita. Se vuota si usa la cartella di
	// output del job (se impostata), altrimenti Engine.FilesDir.
	Dir string
}

type FetchResult struct {
	OK, NoEntitlement, NotOA, NotAvailable, Errors int
	Remaining                                      int
	NoDOI                                          int
	Pending                                        int            // solo dry-run
	Prefixes                                       map[string]int // solo dry-run: prefisso DOI -> n
	Dir                                            string         // cartella di destinazione usata
}

// elsevierDOI: i DOI Elsevier (ScienceDirect) iniziano con 10.1016.
func elsevierDOI(doi string) bool { return strings.HasPrefix(strings.ToLower(doi), "10.1016/") }

// SafeName ricava un nome di file sicuro da un DOI.
func SafeName(doi string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(doi) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	s := strings.TrimLeft(b.String(), ".")
	if s == "" {
		s = "doc"
	}
	if len(s) > 150 {
		s = s[:150]
	}
	return s
}

// FileName è il nome (senza estensione) del file di un DOI. Coincide con
// SafeName quando la conversione è reversibile (solo la prima "/" diventa
// "_"); altrimenti si aggiunge un hash del DOI, così due DOI diversi non
// finiscono mai sullo stesso file.
func FileName(doi string) string {
	s := SafeName(doi)
	lower := strings.ToLower(doi)
	if s == strings.Replace(lower, "/", "_", 1) {
		return s
	}
	h := sha256.Sum256([]byte(lower))
	if len(s) > 130 {
		s = s[:130]
	}
	return s + "-" + hex.EncodeToString(h[:5])
}

func validFormat(f string) bool { return f == "pdf" || f == "xml" }

func acceptFor(f string) string {
	if f == "xml" {
		return "text/xml"
	}
	return "application/pdf"
}

func validBody(f string, b []byte) bool {
	if f == "pdf" {
		return oa.IsPDF(b)
	}
	t := strings.TrimSpace(string(b[:min(len(b), 256)]))
	return strings.HasPrefix(t, "<")
}

// diskError: errore di scrittura locale (disco pieno, permessi): riguarda
// tutto il download, non il singolo documento.
type diskError struct{ err error }

func (d *diskError) Error() string { return "scrittura su disco: " + d.err.Error() }
func (d *diskError) Unwrap() error { return d.err }

// fileSink riceve un download in streaming: scrive un file temporaneo nella
// cartella di destinazione, calcola lo SHA-256 e tiene i primi byte per il
// controllo del formato. La memoria usata non dipende dalla dimensione.
type fileSink struct {
	dir  string
	f    *os.File
	h    hash.Hash
	n    int64
	head []byte
}

const headLen = 1024

func newFileSink(base string, year int) *fileSink {
	sub := "nd"
	if year > 0 {
		sub = strconv.Itoa(year)
	}
	return &fileSink{dir: filepath.Join(base, sub), h: sha256.New()}
}

type headWriter struct{ s *fileSink }

func (w headWriter) Write(p []byte) (int, error) {
	if room := headLen - len(w.s.head); room > 0 {
		w.s.head = append(w.s.head, p[:min(room, len(p))]...)
	}
	return len(p), nil
}

// write è il sink: ogni chiamata (un tentativo) riparte da un file vuoto.
func (s *fileSink) write(r io.Reader) error {
	if s.f == nil {
		if err := os.MkdirAll(s.dir, 0o750); err != nil {
			return &diskError{err}
		}
		f, err := os.CreateTemp(s.dir, ".part-*")
		if err != nil {
			return &diskError{err}
		}
		s.f = f
	} else {
		if err := s.f.Truncate(0); err != nil {
			return &diskError{err}
		}
		if _, err := s.f.Seek(0, io.SeekStart); err != nil {
			return &diskError{err}
		}
	}
	s.h.Reset()
	s.head, s.n = s.head[:0], 0
	n, err := io.Copy(io.MultiWriter(writerOnly{s.f}, s.h, headWriter{s}), r)
	s.n = n
	return err
}

// writerOnly distingue gli errori di scrittura del file da quelli di lettura.
type writerOnly struct{ f *os.File }

func (w writerOnly) Write(p []byte) (int, error) {
	n, err := w.f.Write(p)
	if err != nil {
		return n, &diskError{err}
	}
	return n, nil
}

// commit chiude e rinomina il file temporaneo nel nome definitivo.
func (s *fileSink) commit(doi, f string) (path, sum string, err error) {
	if err = s.f.Close(); err != nil {
		return "", "", &diskError{err}
	}
	if err = os.Chmod(s.f.Name(), 0o640); err != nil {
		return "", "", &diskError{err}
	}
	path = filepath.Join(s.dir, FileName(doi)+"."+f)
	if err = os.Rename(s.f.Name(), path); err != nil {
		return "", "", &diskError{err}
	}
	s.f = nil
	return path, hex.EncodeToString(s.h.Sum(nil)), nil
}

// discard elimina l'eventuale file temporaneo.
func (s *fileSink) discard() {
	if s.f != nil {
		s.f.Close()
		os.Remove(s.f.Name())
		s.f = nil
		os.Remove(s.dir) // solo se è rimasta vuota
	}
}

// fetchFormat prova le fonti in ordine (Elsevier, poi OA) per un formato.
// Gli errori fatali (quota, annullamento) sono restituiti come err; gli
// esiti per documento finiscono nel record.
func (e *Engine) fetchFormat(ctx context.Context, t store.FetchTarget, f string, o FetchOpts) (store.FileRec, error) {
	base := o.Dir
	if base == "" {
		base = e.FilesDir
	}
	rec := store.FileRec{EID: t.EID, Fmt: f}
	denied := false
	var notes []string

	sink := newFileSink(base, t.Year)
	defer sink.discard()
	finish := func(source, detail string) (store.FileRec, error) {
		p, sum, err := sink.commit(t.DOI, f)
		if err != nil {
			return rec, err
		}
		rec.Status, rec.Source, rec.Detail, rec.Path, rec.SHA256, rec.Size = store.FileOK, source, detail, p, sum, sink.n
		return rec, nil
	}
	var de *diskError

	if o.Elsevier && elsevierDOI(t.DOI) {
		err := e.Client.ArticleTo(ctx, t.DOI, acceptFor(f), sink.write)
		var he *scopus.HTTPError
		switch {
		case errors.As(err, &de):
			return rec, err
		case err == nil && validBody(f, sink.head):
			return finish("elsevier", "")
		case err == nil:
			denied = true
			notes = append(notes, "elsevier: risposta non "+f+" (probabile solo abstract)")
		case errors.As(err, &he) && (he.Status == 401 || he.Status == 403):
			denied = true
			notes = append(notes, "elsevier: non autorizzato")
		case errors.Is(err, scopus.ErrNotFound):
			notes = append(notes, "elsevier: non presente su ScienceDirect")
		default:
			var qe *scopus.QuotaError
			if errors.As(err, &qe) || ctx.Err() != nil {
				return rec, err
			}
			rec.Status, rec.Source, rec.Detail = store.FileError, "elsevier", err.Error()
			return rec, nil
		}
	}

	if f == "pdf" && o.OA && e.OA != nil {
		isOA, locs, err := e.OA.Lookup(ctx, t.DOI)
		switch {
		case errors.Is(err, oa.ErrNotFound):
			notes = append(notes, "unpaywall: DOI sconosciuto")
		case err != nil:
			if ctx.Err() != nil {
				return rec, ctx.Err()
			}
			rec.Status, rec.Source, rec.Detail = store.FileError, "unpaywall", err.Error()
			return rec, nil
		case !isOA || len(locs) == 0:
			notes = append(notes, "unpaywall: nessuna versione OA con PDF diretto")
		default:
			var lastErr error
			for i, l := range locs {
				if i >= 3 {
					break
				}
				derr := e.OA.DownloadPDFTo(ctx, l.PDFURL, sink.write)
				if errors.As(derr, &de) {
					return rec, derr
				}
				if derr == nil && !oa.IsPDF(sink.head) {
					derr = oa.ErrNotPDF
				}
				if derr == nil {
					return finish("unpaywall", strings.TrimSpace(l.License+" "+l.Version))
				}
				if ctx.Err() != nil {
					return rec, ctx.Err()
				}
				lastErr = derr
			}
			rec.Status, rec.Source, rec.Detail = store.FileError, "unpaywall", "download fallito: "+lastErr.Error()
			return rec, nil
		}
	}

	rec.Detail = strings.Join(notes, "; ")
	switch {
	case denied:
		rec.Status = store.FileNoEntitlement
	case f == "xml":
		rec.Status = store.FileNotAvailable
	default:
		rec.Status = store.FileNotOA
	}
	return rec, nil
}

// Fetch scarica full text (PDF/XML) in ordine di priorità (più citati prima).
// Elsevier solo dove l'abbonamento lo consente; per il resto solo versioni
// open access dichiarate. Si ferma, riprendibile, a quota esaurita.
func (e *Engine) Fetch(ctx context.Context, o FetchOpts) (FetchResult, error) {
	var res FetchResult
	if len(o.Formats) == 0 {
		o.Formats = []string{"pdf"}
	}
	for _, f := range o.Formats {
		if !validFormat(f) {
			return res, fmt.Errorf("formato %q non valido (pdf|xml)", f)
		}
	}
	if !o.Elsevier && !o.OA {
		return res, errors.New("nessuna fonte abilitata (elsevier|oa)")
	}
	if o.Elsevier && e.Client == nil {
		return res, errNoClient
	}
	if o.OA && (e.OA == nil || e.OA.Email == "") {
		return res, errors.New("la fonte OA richiede unpaywall_email nel profilo (o SCOPUSEYE_UNPAYWALL_EMAIL); in alternativa --source elsevier")
	}
	if o.Workers <= 0 {
		o.Workers = 3
	}
	if o.Dir == "" && o.JobID > 0 {
		j, err := e.Store.GetJob(o.JobID)
		if err != nil {
			return res, err
		}
		if j != nil && j.OutputDir != "" {
			o.Dir = j.OutputDir
		}
	}
	if o.Dir == "" && e.FilesDir == "" {
		return res, errors.New("directory dei file non impostata")
	}
	res.Dir = o.Dir
	if res.Dir == "" {
		res.Dir = e.FilesDir
	}

	type job struct {
		t store.FetchTarget
		f string
	}
	var jobs []job
	seen := map[string]bool{}
	res.Prefixes = map[string]int{}
	for _, f := range o.Formats {
		ts, noDOI, err := e.Store.PendingFetch(o.JobID, o.MinCited, o.YearFrom, o.YearTo, o.Limit, f, o.Retry)
		if err != nil {
			return res, err
		}
		res.NoDOI = noDOI
		for _, t := range ts {
			jobs = append(jobs, job{t, f})
			if !seen[t.EID] {
				seen[t.EID] = true
				pre, _, _ := strings.Cut(t.DOI, "/")
				res.Prefixes[pre]++
			}
		}
	}
	res.Pending = len(jobs)
	if o.DryRun {
		return res, nil
	}
	e.logf("da scaricare: %d file in %s (%d documenti senza DOI esclusi)", len(jobs), res.Dir, res.NoDOI)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ch := make(chan job)
	var mu sync.Mutex
	var firstErr error
	var wg sync.WaitGroup
	fail := func(err error) {
		mu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		mu.Unlock()
		cancel()
	}
	count := func(st string) {
		switch st {
		case store.FileOK:
			res.OK++
		case store.FileNoEntitlement:
			res.NoEntitlement++
		case store.FileNotOA:
			res.NotOA++
		case store.FileNotAvailable:
			res.NotAvailable++
		default:
			res.Errors++
		}
	}
	for i := 0; i < o.Workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range ch {
				for ctx.Err() == nil {
					rec, err := e.fetchFormat(ctx, j.t, j.f, o)
					if err == nil {
						if perr := e.Store.PutFile(rec); perr != nil {
							fail(perr)
							break
						}
						mu.Lock()
						count(rec.Status)
						n := res.OK + res.NoEntitlement + res.NotOA + res.NotAvailable + res.Errors
						mu.Unlock()
						if n%50 == 0 {
							e.logf("elaborati %d", n)
						}
						break
					}
					var qe *scopus.QuotaError
					if errors.As(err, &qe) && e.Wait {
						if werr := e.waitUntil(ctx, qe); werr != nil {
							fail(werr)
						}
						continue
					}
					fail(err)
					break
				}
			}
		}()
	}
feed:
	for _, j := range jobs {
		select {
		case ch <- j:
		case <-ctx.Done():
			break feed
		}
	}
	close(ch)
	wg.Wait()
	res.Remaining = len(jobs) - (res.OK + res.NoEntitlement + res.NotOA + res.NotAvailable + res.Errors)
	if firstErr != nil {
		var qe *scopus.QuotaError
		if errors.As(firstErr, &qe) {
			return res, &ErrPaused{QuotaErr: qe}
		}
		return res, firstErr
	}
	return res, ctx.Err()
}
