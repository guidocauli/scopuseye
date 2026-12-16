package store

import (
	"strings"
	"time"
)

// Stati di un file full text.
const (
	FileOK            = "ok"
	FileNoEntitlement = "no_entitlement" // Elsevier: non autorizzato e nessuna alternativa OA
	FileNotOA         = "not_oa"         // nessuna versione open access
	FileNotAvailable  = "not_available"  // formato non ottenibile per questo documento
	FileError         = "error"          // errore transitorio: ritentabile
)

type FileRec struct {
	EID    string `json:"eid"`
	Fmt    string `json:"fmt"`
	Status string `json:"status"`
	Source string `json:"source,omitempty"`
	Detail string `json:"detail,omitempty"`
	Path   string `json:"path,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	Size   int64  `json:"size,omitempty"`
}

func (s *Store) PutFile(f FileRec) error {
	_, err := s.db.Exec(`INSERT INTO files(eid,fmt,status,source,detail,path,sha256,size,updated) VALUES(?,?,?,?,?,?,?,?,?)
	ON CONFLICT(eid,fmt) DO UPDATE SET status=excluded.status,source=excluded.source,detail=excluded.detail,
	  path=excluded.path,sha256=excluded.sha256,size=excluded.size,updated=excluded.updated`,
		f.EID, f.Fmt, f.Status, f.Source, f.Detail, f.Path, f.SHA256, f.Size, time.Now().Unix())
	return err
}

func (s *Store) FilesOf(eid string) ([]FileRec, error) {
	rows, err := s.db.Query(`SELECT eid,fmt,status,source,detail,path,sha256,size FROM files WHERE eid=? ORDER BY fmt`, eid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FileRec
	for rows.Next() {
		var f FileRec
		if err := rows.Scan(&f.EID, &f.Fmt, &f.Status, &f.Source, &f.Detail, &f.Path, &f.SHA256, &f.Size); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

type FetchTarget struct {
	EID, DOI string
	Year     int
}

// PendingFetch elenca i documenti con DOI per cui il formato fmt manca o è in
// uno degli stati da ritentare (retry; "all" = tutto tranne ok). noDOI conta
// i documenti esclusi perché senza DOI.
func (s *Store) PendingFetch(jobID int64, minCited, yearFrom, yearTo, limit int, fmtName string, retry []string) (targets []FetchTarget, noDOI int, err error) {
	where := ` WHERE d.cited_by>=?`
	args := []any{minCited}
	if yearFrom > 0 {
		where += ` AND d.year>=?`
		args = append(args, yearFrom)
	}
	if yearTo > 0 {
		where += ` AND d.year<=?`
		args = append(args, yearTo)
	}
	if jobID > 0 {
		where += ` AND d.eid IN (SELECT eid FROM job_docs WHERE job_id=?)`
		args = append(args, jobID)
	}
	if err = s.db.QueryRow(`SELECT COUNT(*) FROM documents d`+where+` AND d.doi=''`, args...).Scan(&noDOI); err != nil {
		return
	}
	cond := `f.eid IS NULL`
	var rargs []any
	for _, r := range retry {
		if r == "all" {
			cond = `(f.eid IS NULL OR f.status<>'ok')`
			rargs = nil
			break
		}
	}
	if cond == `f.eid IS NULL` && len(retry) > 0 {
		ph := make([]string, len(retry))
		for i, r := range retry {
			ph[i] = "?"
			rargs = append(rargs, r)
		}
		cond = `(f.eid IS NULL OR f.status IN (` + strings.Join(ph, ",") + `))`
	}
	q := `SELECT d.eid,d.doi,d.year FROM documents d LEFT JOIN files f ON f.eid=d.eid AND f.fmt=?` +
		where + ` AND d.doi<>'' AND ` + cond + ` ORDER BY d.cited_by DESC, d.eid`
	qargs := append([]any{fmtName}, args...)
	qargs = append(qargs, rargs...)
	if limit > 0 {
		q += ` LIMIT ?`
		qargs = append(qargs, limit)
	}
	rows, err := s.db.Query(q, qargs...)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var t FetchTarget
		if err = rows.Scan(&t.EID, &t.DOI, &t.Year); err != nil {
			return
		}
		targets = append(targets, t)
	}
	err = rows.Err()
	return
}

// FileStats restituisce formato -> stato -> conteggio (jobID 0 = tutti).
func (s *Store) FileStats(jobID int64) (map[string]map[string]int, error) {
	q := `SELECT fmt,status,COUNT(*) FROM files`
	var args []any
	if jobID > 0 {
		q += ` WHERE eid IN (SELECT eid FROM job_docs WHERE job_id=?)`
		args = append(args, jobID)
	}
	q += ` GROUP BY fmt,status`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]int{}
	for rows.Next() {
		var f, st string
		var n int
		if err := rows.Scan(&f, &st, &n); err != nil {
			return nil, err
		}
		if out[f] == nil {
			out[f] = map[string]int{}
		}
		out[f][st] = n
	}
	return out, rows.Err()
}
