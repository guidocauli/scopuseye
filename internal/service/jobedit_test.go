package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/guidocauli/scopuseye/internal/store"
)

func newSvc(t *testing.T) *Service {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return New(st, nil, nil, filepath.Join(t.TempDir(), "files"))
}

func ptr[T any](v T) *T { return &v }

func TestEditJob(t *testing.T) {
	s, ctx := newSvc(t), context.Background()
	out := t.TempDir()
	id, err := s.NewJob(ctx, NewJobReq{Name: "a", Query: "TITLE(x)", Split: "year", YearFrom: 2020, YearTo: 2022, OutputDir: out, ExportFormats: []string{"csv"}})
	if err != nil {
		t.Fatal(err)
	}
	// nome e formati: nessuna ripartenza
	r, err := s.EditJob(ctx, id, EditJobReq{Name: ptr(" b "), ExportFormats: ptr([]string{"ris", "bib"})})
	if err != nil || r.Restarted || r.Job.Name != "b" || strings.Join(r.Job.ExportFormats, ",") != "ris,bibtex" {
		t.Fatalf("%+v %v", r, err)
	}
	// stessa definizione riscritta: nessuna ripartenza
	r, err = s.EditJob(ctx, id, EditJobReq{Query: ptr(" TITLE(x) "), View: ptr("standard"), YearFrom: ptr(2020)})
	if err != nil || r.Restarted {
		t.Fatalf("definizione invariata trattata come cambiata: %+v %v", r, err)
	}
	// anni cambiati: ripartenza e nuove parti
	r, err = s.EditJob(ctx, id, EditJobReq{YearTo: ptr(2024)})
	if err != nil || !r.Restarted || r.Job.Parts != 5 || r.Job.YearTo != 2024 {
		t.Fatalf("%+v %v", r, err)
	}
	// via la divisione
	r, err = s.EditJob(ctx, id, EditJobReq{Split: ptr("none")})
	if err != nil || !r.Restarted || r.Job.Parts != 1 || r.Job.YearFrom != 0 {
		t.Fatalf("%+v %v", r, err)
	}
	// valori non validi: nulla cambia
	var inv *InvalidError
	if _, err := s.EditJob(ctx, id, EditJobReq{Query: ptr("  ")}); !errors.As(err, &inv) {
		t.Fatalf("query vuota: %v", err)
	}
	if _, err := s.EditJob(ctx, id, EditJobReq{ExportFormats: ptr([]string{"doc"}), Name: ptr("non deve cambiare")}); !errors.As(err, &inv) {
		t.Fatalf("formato non valido: %v", err)
	}
	if _, err := s.EditJob(ctx, id, EditJobReq{OutputDir: ptr("relativa")}); !errors.As(err, &inv) {
		t.Fatalf("cartella relativa in locale: %v", err)
	}
	j, _ := s.Store.GetJob(id)
	if j.Name != "b" {
		t.Fatalf("modifica parziale applicata nonostante l'errore: %q", j.Name)
	}
	// cartella predefinita
	r, err = s.EditJob(ctx, id, EditJobReq{OutputDir: ptr("")})
	if err != nil || r.Job.OutputDir != "" {
		t.Fatalf("%+v %v", r, err)
	}
	// in esecuzione in un altro processo: definizione rifiutata
	s.Store.ForceLease(id, "altro", time.Minute)
	if _, err := s.EditJob(ctx, id, EditJobReq{Query: ptr("TITLE(y)")}); !errors.Is(err, ErrConflict) {
		t.Fatalf("atteso conflitto: %v", err)
	}
	if _, err := s.EditJob(ctx, 999, EditJobReq{Name: ptr("x")}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("job inesistente: %v", err)
	}
}

func TestDuplicateAndReset(t *testing.T) {
	s, ctx := newSvc(t), context.Background()
	out := t.TempDir()
	id, _ := s.NewJob(ctx, NewJobReq{Name: "orig", Query: "TITLE(x)", View: "COMPLETE", Split: "year", YearFrom: 2019, YearTo: 2020, OutputDir: out, ExportFormats: []string{"xlsx"}})
	nid, err := s.DuplicateJob(ctx, id, DuplicateJobReq{})
	if err != nil {
		t.Fatal(err)
	}
	a, _ := s.Store.GetJob(id)
	b, _ := s.Store.GetJob(nid)
	if b.Name != "orig (copia)" || b.Query != a.Query || b.View != "COMPLETE" || b.Split != "year" || b.YearFrom != 2019 || b.YearTo != 2020 ||
		b.OutputDir != out || strings.Join(b.ExportFormats, ",") != "xlsx" || b.Status != "pending" {
		t.Fatalf("copia: %+v", b)
	}
	if nid2, _ := s.DuplicateJob(ctx, id, DuplicateJobReq{Name: "altro"}); nid2 == 0 {
		t.Fatal("copia con nome")
	}
	if _, err := s.DuplicateJob(ctx, 999, DuplicateJobReq{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("%v", err)
	}
	if err := s.ResetJob(ctx, id); err != nil {
		t.Fatal(err)
	}
	s.Store.ForceLease(id, "altro", time.Minute)
	if err := s.ResetJob(ctx, id); !errors.Is(err, ErrConflict) {
		t.Fatalf("atteso conflitto: %v", err)
	}
	if err := s.ResetJob(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("%v", err)
	}
}

func TestListDirsLocal(t *testing.T) {
	s, ctx := newSvc(t), context.Background()
	d := t.TempDir()
	for _, n := range []string{"b", "A", ".nascosta"} {
		os.Mkdir(filepath.Join(d, n), 0o755)
	}
	os.WriteFile(filepath.Join(d, "file.txt"), nil, 0o644)
	l, err := s.ListDirs(ctx, d)
	if err != nil || strings.Join(l.Dirs, ",") != "A,b" || l.Parent != filepath.Dir(d) || l.Relative {
		t.Fatalf("%+v %v", l, err)
	}
	if _, err := s.ListDirs(ctx, "relativa"); err == nil {
		t.Fatal("percorso relativo accettato in locale")
	}
	if _, err := s.ListDirs(ctx, filepath.Join(d, "manca")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("%v", err)
	}
	if l, err := s.ListDirs(ctx, ""); err != nil || l.Path == "" {
		t.Fatalf("cartella home: %+v %v", l, err)
	}
}

func TestListDirsServerConfined(t *testing.T) {
	s, ctx := newSvc(t), context.Background()
	root := t.TempDir()
	outside := t.TempDir()
	s.OutputRoot = root
	os.MkdirAll(filepath.Join(root, "progetti", "pan"), 0o755)
	os.Symlink(outside, filepath.Join(root, "fuga"))
	os.Symlink(filepath.Join(root, "progetti"), filepath.Join(root, "dentro"))
	l, err := s.ListDirs(ctx, "")
	if err != nil || !l.Top || !l.Relative || strings.Join(l.Dirs, ",") != "dentro,progetti" {
		t.Fatalf("radice: %+v %v", l, err)
	}
	l, err = s.ListDirs(ctx, "progetti/pan")
	if err != nil || l.Path != "progetti/pan" || l.Parent != "progetti" || l.Top {
		t.Fatalf("sottocartella: %+v %v", l, err)
	}
	if l, err := s.ListDirs(ctx, "progetti"); err != nil || l.Parent != "" || l.Top {
		t.Fatalf("primo livello: %+v %v", l, err)
	}
	// le risalite restano nella radice; i link verso l'esterno sono rifiutati
	if l, err := s.ListDirs(ctx, "../../.."); err != nil || l.Path != "" {
		t.Fatalf("risalita: %+v %v", l, err)
	}
	if _, err := s.ListDirs(ctx, outside); err == nil {
		// un percorso assoluto è trattato come relativo alla radice: non esiste lì
	} else if !errors.Is(err, ErrNotFound) {
		t.Fatalf("assoluto: %v", err)
	}
	var inv *InvalidError
	if _, err := s.ListDirs(ctx, "fuga"); !errors.As(err, &inv) {
		t.Fatalf("link verso l'esterno: %v", err)
	}
}
