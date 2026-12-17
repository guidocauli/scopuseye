// Package store: persistenza SQLite (pure Go) di documenti, job, quote e cache.
package store

import (
	"bytes"
	"compress/gzip"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/guidocauli/scopuseye/internal/model"
	"github.com/guidocauli/scopuseye/internal/scopus"
)

type Store struct {
	db   *sql.DB
	path string
}

// Path è il file del database.
func (s *Store) Path() string { return s.path }

const schemaV1 = `
CREATE TABLE IF NOT EXISTS jobs(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL DEFAULT '',
  query TEXT NOT NULL,
  view TEXT NOT NULL DEFAULT 'STANDARD',
  split TEXT NOT NULL DEFAULT 'none',
  status TEXT NOT NULL DEFAULT 'pending',
  error TEXT NOT NULL DEFAULT '',
  resume_at INTEGER NOT NULL DEFAULT 0,
  created INTEGER NOT NULL,
  updated INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS job_parts(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  job_id INTEGER NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
  label TEXT NOT NULL,
  query TEXT NOT NULL,
  cursor TEXT NOT NULL DEFAULT '',
  total INTEGER NOT NULL DEFAULT -1,
  fetched INTEGER NOT NULL DEFAULT 0,
  done INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS idx_parts_job ON job_parts(job_id);
CREATE TABLE IF NOT EXISTS documents(
  eid TEXT PRIMARY KEY,
  scopus_id TEXT NOT NULL DEFAULT '', doi TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL DEFAULT '', creator TEXT NOT NULL DEFAULT '',
  source TEXT NOT NULL DEFAULT '', issn TEXT NOT NULL DEFAULT '',
  cover_date TEXT NOT NULL DEFAULT '', year INTEGER NOT NULL DEFAULT 0,
  cited_by INTEGER NOT NULL DEFAULT 0,
  subtype TEXT NOT NULL DEFAULT '', agg_type TEXT NOT NULL DEFAULT '',
  open_access INTEGER NOT NULL DEFAULT 0,
  abstract TEXT NOT NULL DEFAULT '', keywords TEXT NOT NULL DEFAULT '[]',
  authors TEXT NOT NULL DEFAULT '[]', affils TEXT NOT NULL DEFAULT '[]',
  enriched INTEGER NOT NULL DEFAULT 0, enriched_at INTEGER NOT NULL DEFAULT 0,
  updated INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS idx_docs_doi ON documents(doi);
CREATE INDEX IF NOT EXISTS idx_docs_year ON documents(year);
CREATE TABLE IF NOT EXISTS job_docs(
  job_id INTEGER NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
  eid TEXT NOT NULL,
  PRIMARY KEY(job_id, eid));
CREATE TABLE IF NOT EXISTS refs(
  eid TEXT NOT NULL, idx INTEGER NOT NULL,
  sgr TEXT NOT NULL DEFAULT '', title TEXT NOT NULL DEFAULT '',
  year TEXT NOT NULL DEFAULT '', source TEXT NOT NULL DEFAULT '',
  authors TEXT NOT NULL DEFAULT '', fulltext TEXT NOT NULL DEFAULT '',
  PRIMARY KEY(eid, idx));
CREATE TABLE IF NOT EXISTS raw_cache(
  key TEXT PRIMARY KEY, body BLOB NOT NULL, fetched INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS files(
  eid TEXT NOT NULL, fmt TEXT NOT NULL,
  status TEXT NOT NULL, source TEXT NOT NULL DEFAULT '', detail TEXT NOT NULL DEFAULT '',
  path TEXT NOT NULL DEFAULT '', sha256 TEXT NOT NULL DEFAULT '', size INTEGER NOT NULL DEFAULT 0,
  updated INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY(eid, fmt));
CREATE INDEX IF NOT EXISTS idx_files_status ON files(fmt, status);
CREATE TABLE IF NOT EXISTS quota(
  api TEXT PRIMARY KEY, lim INTEGER, remaining INTEGER, reset INTEGER, updated INTEGER);
`

// Open apre (creando se serve) il database in path.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	dsn := "file:" + path + "?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // scritture serializzate
	if _, err := db.Exec(schemaV1); err != nil {
		db.Close()
		return nil, fmt.Errorf("schema: %w", err)
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("schema: %w", err)
	}
	return &Store{db: db, path: path}, nil
}

func (s *Store) Close() error { return s.db.Close() }

// migrate aggiunge le colonne introdotte dopo la prima versione dello schema.
func migrate(db *sql.DB) error {
	have := map[string]bool{}
	rows, err := db.Query(`PRAGMA table_info(jobs)`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var def any
		if err := rows.Scan(&cid, &name, &typ, &notnull, &def, &pk); err != nil {
			rows.Close()
			return err
		}
		have[name] = true
	}
	rows.Close()
	for _, c := range []struct{ name, ddl string }{
		{"lease_owner", `ALTER TABLE jobs ADD COLUMN lease_owner TEXT NOT NULL DEFAULT ''`},
		{"lease_until", `ALTER TABLE jobs ADD COLUMN lease_until INTEGER NOT NULL DEFAULT 0`},
		{"output_dir", `ALTER TABLE jobs ADD COLUMN output_dir TEXT NOT NULL DEFAULT ''`},
		{"export_formats", `ALTER TABLE jobs ADD COLUMN export_formats TEXT NOT NULL DEFAULT ''`},
	} {
		if !have[c.name] {
			if _, err := db.Exec(c.ddl); err != nil {
				return err
			}
		}
	}
	return nil
}

// ---- quote (implementa scopus.QuotaStore) ----

func (s *Store) LoadQuota(api string) (scopus.QuotaState, bool) {
	var q scopus.QuotaState
	var reset, upd int64
	err := s.db.QueryRow(`SELECT api,lim,remaining,reset,updated FROM quota WHERE api=?`, api).
		Scan(&q.API, &q.Limit, &q.Remaining, &reset, &upd)
	if err != nil {
		return q, false
	}
	if reset > 0 {
		q.Reset = time.Unix(reset, 0)
	}
	q.Updated = time.Unix(upd, 0)
	return q, true
}

func (s *Store) SaveQuota(q scopus.QuotaState) {
	var reset int64
	if !q.Reset.IsZero() {
		reset = q.Reset.Unix()
	}
	_, _ = s.db.Exec(`INSERT INTO quota(api,lim,remaining,reset,updated) VALUES(?,?,?,?,?)
	  ON CONFLICT(api) DO UPDATE SET lim=excluded.lim,remaining=excluded.remaining,reset=excluded.reset,updated=excluded.updated`,
		q.API, q.Limit, q.Remaining, reset, time.Now().Unix())
}

// ForgetQuota dimentica lo stato noto delle quote: la prossima chiamata
// interroga il server (utile se la quota è stata rinnovata o aumentata).
func (s *Store) ForgetQuota() error {
	_, err := s.db.Exec(`DELETE FROM quota`)
	return err
}

// ---- cache grezza ----

func (s *Store) PutRaw(key string, body []byte) error {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(body); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	_, err := s.db.Exec(`INSERT INTO raw_cache(key,body,fetched) VALUES(?,?,?)
	  ON CONFLICT(key) DO UPDATE SET body=excluded.body,fetched=excluded.fetched`, key, buf.Bytes(), time.Now().Unix())
	return err
}

func (s *Store) GetRaw(key string) ([]byte, bool) {
	var b []byte
	if err := s.db.QueryRow(`SELECT body FROM raw_cache WHERE key=?`, key).Scan(&b); err != nil {
		return nil, false
	}
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, false
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		return nil, false
	}
	return out, true
}

// ---- documenti ----

func jsonStr(v any) string {
	b, _ := json.Marshal(v)
	if string(b) == "null" {
		return "[]"
	}
	return string(b)
}

// upsertSearchDoc salva i dati di ricerca senza degradare un record già
// arricchito (abstract/autori/parole chiave vuoti non sovrascrivono).
func upsertSearchDoc(tx *sql.Tx, d model.Document) error {
	_, err := tx.Exec(`INSERT INTO documents(eid,scopus_id,doi,title,creator,source,issn,cover_date,year,cited_by,subtype,agg_type,open_access,abstract,keywords,authors,affils,updated)
	VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
	ON CONFLICT(eid) DO UPDATE SET
	  scopus_id=CASE WHEN excluded.scopus_id<>'' THEN excluded.scopus_id ELSE documents.scopus_id END,
	  doi=CASE WHEN excluded.doi<>'' THEN excluded.doi ELSE documents.doi END,
	  title=CASE WHEN excluded.title<>'' THEN excluded.title ELSE documents.title END,
	  creator=CASE WHEN excluded.creator<>'' THEN excluded.creator ELSE documents.creator END,
	  source=CASE WHEN excluded.source<>'' THEN excluded.source ELSE documents.source END,
	  issn=CASE WHEN excluded.issn<>'' THEN excluded.issn ELSE documents.issn END,
	  cover_date=CASE WHEN excluded.cover_date<>'' THEN excluded.cover_date ELSE documents.cover_date END,
	  year=CASE WHEN excluded.year>0 THEN excluded.year ELSE documents.year END,
	  cited_by=excluded.cited_by,
	  subtype=CASE WHEN excluded.subtype<>'' THEN excluded.subtype ELSE documents.subtype END,
	  agg_type=CASE WHEN excluded.agg_type<>'' THEN excluded.agg_type ELSE documents.agg_type END,
	  open_access=excluded.open_access,
	  abstract=CASE WHEN excluded.abstract<>'' THEN excluded.abstract ELSE documents.abstract END,
	  keywords=CASE WHEN excluded.keywords<>'[]' THEN excluded.keywords ELSE documents.keywords END,
	  authors=CASE WHEN excluded.authors<>'[]' THEN excluded.authors ELSE documents.authors END,
	  affils=CASE WHEN excluded.affils<>'[]' THEN excluded.affils ELSE documents.affils END,
	  updated=excluded.updated`,
		d.EID, d.ScopusID, d.DOI, d.Title, d.Creator, d.Source, d.ISSN, d.CoverDate, d.Year, d.CitedBy,
		d.Subtype, d.AggType, boolInt(d.OpenAccess), d.Abstract, jsonStr(d.Keywords), jsonStr(d.Authors), jsonStr(d.Affils),
		time.Now().Unix())
	return err
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// SaveEnrichment registra abstract, autori, parole chiave e riferimenti.
// state: 1 = ok, 2 = non disponibile (d può essere nil).
func (s *Store) SaveEnrichment(eid string, d *model.Document, state int) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	if d == nil || state != 1 {
		if _, err := tx.Exec(`UPDATE documents SET enriched=?,enriched_at=? WHERE eid=?`, state, now, eid); err != nil {
			return err
		}
		return tx.Commit()
	}
	// I campi di ricerca (titolo, citazioni...) si aggiornano solo se non vuoti.
	_, err = tx.Exec(`UPDATE documents SET
	  doi=CASE WHEN ?<>'' THEN ? ELSE doi END,
	  title=CASE WHEN ?<>'' THEN ? ELSE title END,
	  abstract=CASE WHEN ?<>'' THEN ? ELSE abstract END,
	  keywords=CASE WHEN ?<>'[]' THEN ? ELSE keywords END,
	  authors=CASE WHEN ?<>'[]' THEN ? ELSE authors END,
	  affils=CASE WHEN ?<>'[]' THEN ? ELSE affils END,
	  cited_by=CASE WHEN ?>0 THEN ? ELSE cited_by END,
	  enriched=1, enriched_at=?, updated=? WHERE eid=?`,
		d.DOI, d.DOI, d.Title, d.Title, d.Abstract, d.Abstract,
		jsonStr(d.Keywords), jsonStr(d.Keywords), jsonStr(d.Authors), jsonStr(d.Authors),
		jsonStr(d.Affils), jsonStr(d.Affils), d.CitedBy, d.CitedBy, now, now, eid)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM refs WHERE eid=?`, eid); err != nil {
		return err
	}
	for _, r := range d.Refs {
		if _, err := tx.Exec(`INSERT INTO refs(eid,idx,sgr,title,year,source,authors,fulltext) VALUES(?,?,?,?,?,?,?,?)`,
			eid, r.Idx, r.SGR, r.Title, r.Year, r.Source, r.Authors, r.Text); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type scanner interface{ Scan(...any) error }

const docCols = `eid,scopus_id,doi,title,creator,source,issn,cover_date,year,cited_by,subtype,agg_type,open_access,abstract,keywords,authors,affils,enriched`

func scanDoc(r scanner) (model.Document, error) {
	var d model.Document
	var oa int
	var kw, au, af string
	err := r.Scan(&d.EID, &d.ScopusID, &d.DOI, &d.Title, &d.Creator, &d.Source, &d.ISSN, &d.CoverDate, &d.Year,
		&d.CitedBy, &d.Subtype, &d.AggType, &oa, &d.Abstract, &kw, &au, &af, &d.Enriched)
	if err != nil {
		return d, err
	}
	d.OpenAccess = oa == 1
	_ = json.Unmarshal([]byte(kw), &d.Keywords)
	_ = json.Unmarshal([]byte(au), &d.Authors)
	_ = json.Unmarshal([]byte(af), &d.Affils)
	return d, nil
}

// GetDoc legge un documento per EID oppure DOI; withRefs carica i riferimenti.
func (s *Store) GetDoc(id string, withRefs bool) (*model.Document, error) {
	id = strings.TrimSpace(id)
	if id == "" { // un id vuoto corrisponderebbe a ogni documento senza DOI
		return nil, nil
	}
	// i DOI non distinguono maiuscole e minuscole
	row := s.db.QueryRow(`SELECT `+docCols+` FROM documents WHERE eid=? OR (doi<>'' AND lower(doi)=lower(?)) LIMIT 1`, id, id)
	d, err := scanDoc(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if withRefs {
		d.Refs, err = s.refsOf(d.EID)
		if err != nil {
			return nil, err
		}
	}
	return &d, nil
}

func (s *Store) refsOf(eid string) ([]model.Ref, error) {
	rows, err := s.db.Query(`SELECT idx,sgr,title,year,source,authors,fulltext FROM refs WHERE eid=? ORDER BY idx`, eid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Ref
	for rows.Next() {
		var r model.Ref
		if err := rows.Scan(&r.Idx, &r.SGR, &r.Title, &r.Year, &r.Source, &r.Authors, &r.Text); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DocFilter seleziona documenti per l'export.
type DocFilter struct {
	JobID    int64 // 0 = tutti
	WithRefs bool
}

// eachDocBatch: documenti letti per volta da EachDoc.
var eachDocBatch = 500

// EachDoc scorre i documenti (ordinati per EID) chiamando fn. Legge a blocchi
// (paginazione per chiave), così la memoria non cresce con il database; tra
// un blocco e l'altro la connessione è libera per i riferimenti.
func (s *Store) EachDoc(f DocFilter, fn func(model.Document) error) error {
	last := ""
	for {
		q := `SELECT ` + docCols + ` FROM documents WHERE eid>?`
		args := []any{last}
		if f.JobID > 0 {
			q += ` AND eid IN (SELECT eid FROM job_docs WHERE job_id=?)`
			args = append(args, f.JobID)
		}
		q += ` ORDER BY eid LIMIT ?`
		args = append(args, eachDocBatch)
		rows, err := s.db.Query(q, args...)
		if err != nil {
			return err
		}
		docs := make([]model.Document, 0, eachDocBatch)
		for rows.Next() {
			d, err := scanDoc(rows)
			if err != nil {
				rows.Close()
				return err
			}
			docs = append(docs, d)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for i := range docs {
			if f.WithRefs && docs[i].Enriched == 1 {
				r, err := s.refsOf(docs[i].EID)
				if err != nil {
					return err
				}
				docs[i].Refs = r
			}
			if err := fn(docs[i]); err != nil {
				return err
			}
		}
		if len(docs) < eachDocBatch {
			return nil
		}
		last = docs[len(docs)-1].EID
	}
}

// PendingTarget è un documento da arricchire.
type PendingTarget struct{ EID, DOI string }

// PendingEnrich elenca i documenti non ancora arricchiti, in ordine di
// priorità (più citati prima). limit<=0 = nessun limite.
func (s *Store) PendingEnrich(jobID int64, minCited, yearFrom, yearTo, limit int) ([]PendingTarget, error) {
	q := `SELECT eid,doi FROM documents WHERE enriched=0 AND cited_by>=?`
	args := []any{minCited}
	if yearFrom > 0 {
		q += ` AND year>=?`
		args = append(args, yearFrom)
	}
	if yearTo > 0 {
		q += ` AND year<=?`
		args = append(args, yearTo)
	}
	if jobID > 0 {
		q += ` AND eid IN (SELECT eid FROM job_docs WHERE job_id=?)`
		args = append(args, jobID)
	}
	q += ` ORDER BY cited_by DESC, eid`
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PendingTarget
	for rows.Next() {
		var t PendingTarget
		if err := rows.Scan(&t.EID, &t.DOI); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Stats di un job (o globali con jobID 0).
type Stats struct {
	Docs        int `json:"docs"`
	Enriched    int `json:"enriched"`
	Unavailable int `json:"unavailable"`
	Refs        int `json:"refs"`
}

func (s *Store) Stats(jobID int64) (Stats, error) {
	var st Stats
	where, args := "", []any{}
	if jobID > 0 {
		where = ` WHERE eid IN (SELECT eid FROM job_docs WHERE job_id=?)`
		args = append(args, jobID)
	}
	err := s.db.QueryRow(`SELECT COUNT(*),COALESCE(SUM(enriched=1),0),COALESCE(SUM(enriched=2),0) FROM documents`+where, args...).
		Scan(&st.Docs, &st.Enriched, &st.Unavailable)
	if err != nil {
		return st, err
	}
	err = s.db.QueryRow(`SELECT COUNT(*) FROM refs`+where, args...).Scan(&st.Refs)
	return st, err
}
