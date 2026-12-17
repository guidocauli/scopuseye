package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/guidocauli/scopuseye/internal/model"
)

type Job struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Query     string `json:"query"`
	View      string `json:"view"`
	Split     string `json:"split"`
	YearFrom  int    `json:"year_from,omitempty"`  // con split "year": primo anno
	YearTo    int    `json:"year_to,omitempty"`    // con split "year": ultimo anno
	OutputDir string `json:"output_dir,omitempty"` // cartella del full text e degli export ("" = predefinita)
	// ExportFormats: formati in cui i risultati del job vengono scritti nella
	// sua cartella a ogni aggiornamento (vuoto = nessuna esportazione automatica).
	ExportFormats []string  `json:"export_formats,omitempty"`
	Status        string    `json:"status"` // pending | running | paused_quota | paused | done | error
	Error         string    `json:"error,omitempty"`
	ResumeAt      time.Time `json:"resume_at,omitempty"`
	Created       time.Time `json:"created"`
	Updated       time.Time `json:"updated"`
	Parts         int       `json:"parts"`
	PartsDone     int       `json:"parts_done"`
	Fetched       int       `json:"fetched"`
	Total         int       `json:"total"` // somma dei totali noti (-1 escluso)
}

type Part struct {
	ID      int64  `json:"id"`
	JobID   int64  `json:"job_id"`
	Label   string `json:"label"`
	Query   string `json:"query"`
	Cursor  string `json:"-"` // interno: non esposto dall'API
	Total   int    `json:"total"`
	Fetched int    `json:"fetched"`
	Done    bool   `json:"done"`
}

type PartSpec struct{ Label, Query string }

// CreateJob crea un job con le sue partizioni.
func (s *Store) CreateJob(name, query, view, split string, parts []PartSpec) (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	res, err := tx.Exec(`INSERT INTO jobs(name,query,view,split,status,created,updated) VALUES(?,?,?,?, 'pending',?,?)`,
		name, query, view, split, now, now)
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertId()
	for _, p := range parts {
		if _, err := tx.Exec(`INSERT INTO job_parts(job_id,label,query) VALUES(?,?,?)`, id, p.Label, p.Query); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit()
}

const jobSel = `SELECT j.id,j.name,j.query,j.view,j.split,j.status,j.error,j.resume_at,j.created,j.updated,j.lease_until,j.output_dir,j.export_formats,
 (SELECT COUNT(*) FROM job_parts WHERE job_id=j.id),
 (SELECT COUNT(*) FROM job_parts WHERE job_id=j.id AND done=1),
 (SELECT COALESCE(SUM(fetched),0) FROM job_parts WHERE job_id=j.id),
 (SELECT COALESCE(SUM(CASE WHEN total>0 THEN total ELSE 0 END),0) FROM job_parts WHERE job_id=j.id),
 (SELECT COALESCE(MIN(CAST(label AS INTEGER)),0) FROM job_parts WHERE job_id=j.id AND j.split='year'),
 (SELECT COALESCE(MAX(CAST(label AS INTEGER)),0) FROM job_parts WHERE job_id=j.id AND j.split='year')
 FROM jobs j`

func scanJob(r scanner) (Job, error) {
	var j Job
	var resume, cr, up, lease int64
	var formats string
	err := r.Scan(&j.ID, &j.Name, &j.Query, &j.View, &j.Split, &j.Status, &j.Error, &resume, &cr, &up, &lease, &j.OutputDir, &formats,
		&j.Parts, &j.PartsDone, &j.Fetched, &j.Total, &j.YearFrom, &j.YearTo)
	if formats != "" {
		j.ExportFormats = strings.Split(formats, ",")
	}
	// "running" con il lease scaduto: il processo che lo eseguiva è terminato
	if j.Status == "running" && lease < time.Now().Unix() {
		j.Status, j.Error = "paused", "interrotto (il processo che lo eseguiva è terminato)"
	}
	if resume > 0 {
		j.ResumeAt = time.Unix(resume, 0)
	}
	j.Created, j.Updated = time.Unix(cr, 0), time.Unix(up, 0)
	return j, err
}

func (s *Store) GetJob(id int64) (*Job, error) {
	j, err := scanJob(s.db.QueryRow(jobSel+` WHERE j.id=?`, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &j, nil
}

func (s *Store) ListJobs() ([]Job, error) {
	rows, err := s.db.Query(jobSel + ` ORDER BY j.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Job
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// ErrJobBusy: il job è in esecuzione (in questo o in un altro processo).
var ErrJobBusy = errors.New("il job è in esecuzione")

// DeleteJob elimina un job che non è in esecuzione.
func (s *Store) DeleteJob(id int64) error {
	res, err := s.db.Exec(`DELETE FROM jobs WHERE id=? AND lease_until<?`, id, time.Now().Unix())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var x int
		if s.db.QueryRow(`SELECT 1 FROM jobs WHERE id=?`, id).Scan(&x) == nil {
			return ErrJobBusy
		}
	}
	return nil
}

// AcquireJob prende in esclusiva un job per ttl: fallisce con ErrJobBusy se
// un altro esecutore ne ha un lease valido.
func (s *Store) AcquireJob(id int64, owner string, ttl time.Duration) error {
	now := time.Now()
	res, err := s.db.Exec(`UPDATE jobs SET lease_owner=?,lease_until=? WHERE id=? AND (lease_until<? OR lease_owner=?)`,
		owner, now.Add(ttl).Unix(), id, now.Unix(), owner)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrJobBusy
	}
	return nil
}

// RenewJob prolunga il lease; ErrJobBusy se nel frattempo è passato ad altri.
func (s *Store) RenewJob(id int64, owner string, ttl time.Duration) error {
	res, err := s.db.Exec(`UPDATE jobs SET lease_until=? WHERE id=? AND lease_owner=?`, time.Now().Add(ttl).Unix(), id, owner)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrJobBusy
	}
	return nil
}

// ReleaseJob rilascia il lease (se è ancora di owner).
func (s *Store) ReleaseJob(id int64, owner string) error {
	_, err := s.db.Exec(`UPDATE jobs SET lease_owner='',lease_until=0 WHERE id=? AND lease_owner=?`, id, owner)
	return err
}

func (s *Store) SetJobStatus(id int64, status, errMsg string, resumeAt time.Time) error {
	var r int64
	if !resumeAt.IsZero() {
		r = resumeAt.Unix()
	}
	_, err := s.db.Exec(`UPDATE jobs SET status=?,error=?,resume_at=?,updated=? WHERE id=?`,
		status, errMsg, r, time.Now().Unix(), id)
	return err
}

// JobDef è la definizione di un job: cambiarla ricomincia l'estrazione.
type JobDef struct {
	Query, View, Split string
	Parts              []PartSpec
}

// JobUpdate: modifiche a un job; i campi nil restano invariati.
type JobUpdate struct {
	Name      *string
	OutputDir *string
	Formats   *[]string
	// Def: nuova definizione. Sostituisce le parti, toglie dal job i
	// documenti associati (restano nell'archivio) e lo riporta in attesa.
	Def *JobDef
}

// UpdateJob applica le modifiche in un'unica transazione. Un cambio di
// definizione è rifiutato con ErrJobBusy se il job è in esecuzione.
func (s *Store) UpdateJob(id int64, u JobUpdate) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	var x int
	if err := tx.QueryRow(`SELECT 1 FROM jobs WHERE id=?`, id).Scan(&x); err != nil {
		return err // sql.ErrNoRows se il job non esiste
	}
	if u.Def != nil {
		res, err := tx.Exec(`UPDATE jobs SET query=?,view=?,split=?,status='pending',error='',resume_at=0,updated=? WHERE id=? AND lease_until<?`,
			u.Def.Query, u.Def.View, u.Def.Split, now, id, now)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrJobBusy
		}
		if _, err := tx.Exec(`DELETE FROM job_parts WHERE job_id=?`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM job_docs WHERE job_id=?`, id); err != nil {
			return err
		}
		for _, p := range u.Def.Parts {
			if _, err := tx.Exec(`INSERT INTO job_parts(job_id,label,query) VALUES(?,?,?)`, id, p.Label, p.Query); err != nil {
				return err
			}
		}
	}
	if u.Name != nil {
		if _, err := tx.Exec(`UPDATE jobs SET name=?,updated=? WHERE id=?`, *u.Name, now, id); err != nil {
			return err
		}
	}
	if u.OutputDir != nil {
		if _, err := tx.Exec(`UPDATE jobs SET output_dir=?,updated=? WHERE id=?`, *u.OutputDir, now, id); err != nil {
			return err
		}
	}
	if u.Formats != nil {
		if _, err := tx.Exec(`UPDATE jobs SET export_formats=?,updated=? WHERE id=?`, strings.Join(*u.Formats, ","), now, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ResetJob riporta un job all'inizio per eseguirlo di nuovo: cursori e
// contatori delle parti ripartono da zero, i documenti già associati
// restano (quelli ritrovati non si duplicano). ErrJobBusy se è in esecuzione.
func (s *Store) ResetJob(id int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	res, err := tx.Exec(`UPDATE jobs SET status='pending',error='',resume_at=0,updated=? WHERE id=? AND lease_until<?`, now, id, now)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var x int
		if tx.QueryRow(`SELECT 1 FROM jobs WHERE id=?`, id).Scan(&x) != nil {
			return sql.ErrNoRows
		}
		return ErrJobBusy
	}
	if _, err := tx.Exec(`UPDATE job_parts SET cursor='',total=-1,fetched=0,done=0 WHERE job_id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// SetJobOutputDir imposta la cartella di output del job ("" = predefinita).
func (s *Store) SetJobOutputDir(id int64, dir string) error {
	res, err := s.db.Exec(`UPDATE jobs SET output_dir=?,updated=? WHERE id=?`, dir, time.Now().Unix(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// SetJobExportFormats imposta i formati di esportazione automatica del job.
func (s *Store) SetJobExportFormats(id int64, formats []string) error {
	res, err := s.db.Exec(`UPDATE jobs SET export_formats=?,updated=? WHERE id=?`, strings.Join(formats, ","), time.Now().Unix(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// OutputDirs elenca le cartelle di output impostate nei job.
func (s *Store) OutputDirs() ([]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT output_dir FROM jobs WHERE output_dir<>''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Parts restituisce le partizioni del job in ordine.
func (s *Store) Parts(jobID int64) ([]Part, error) {
	rows, err := s.db.Query(`SELECT id,job_id,label,query,cursor,total,fetched,done FROM job_parts WHERE job_id=? ORDER BY id`, jobID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Part
	for rows.Next() {
		var p Part
		var d int
		if err := rows.Scan(&p.ID, &p.JobID, &p.Label, &p.Query, &p.Cursor, &p.Total, &p.Fetched, &d); err != nil {
			return nil, err
		}
		p.Done = d == 1
		out = append(out, p)
	}
	return out, rows.Err()
}

// SavePage registra in un'unica transazione i documenti di una pagina e
// il nuovo stato della partizione (cursore, contatori): un'interruzione
// non può mai lasciare cursore e dati disallineati.
func (s *Store) SavePage(part Part, docs []model.Document, nextCursor string, total int, done bool) (Part, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return part, err
	}
	defer tx.Rollback()
	for _, d := range docs {
		if err := upsertSearchDoc(tx, d); err != nil {
			return part, err
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO job_docs(job_id,eid) VALUES(?,?)`, part.JobID, d.EID); err != nil {
			return part, err
		}
	}
	part.Fetched += len(docs)
	part.Cursor = nextCursor
	if total >= 0 {
		part.Total = total
	}
	part.Done = done
	if _, err := tx.Exec(`UPDATE job_parts SET cursor=?,total=?,fetched=?,done=? WHERE id=?`,
		part.Cursor, part.Total, part.Fetched, boolInt(done), part.ID); err != nil {
		return part, err
	}
	if _, err := tx.Exec(`UPDATE jobs SET updated=? WHERE id=?`, time.Now().Unix(), part.JobID); err != nil {
		return part, err
	}
	return part, tx.Commit()
}

// ResetPartCursor riparte da "*" (cursore scaduto) azzerando il conteggio.
func (s *Store) ResetPartCursor(partID int64) error {
	_, err := s.db.Exec(`UPDATE job_parts SET cursor='',fetched=0 WHERE id=?`, partID)
	return err
}

// ForceLease assegna il lease a owner senza controlli (solo per i test).
func (s *Store) ForceLease(id int64, owner string, ttl time.Duration) {
	_, _ = s.db.Exec(`UPDATE jobs SET lease_owner=?,lease_until=? WHERE id=?`, owner, time.Now().Add(ttl).Unix(), id)
}
