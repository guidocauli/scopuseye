package engine

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/guidocauli/scopuseye/internal/scopus"
	"github.com/guidocauli/scopuseye/internal/store"
)

// Due esecutori sullo stesso job (es. server e CLI sullo stesso database):
// il secondo viene rifiutato finché il primo lavora.
func TestJobLeaseAcrossProcesses(t *testing.T) {
	m := newMock(t, 60)
	e1, st := setup(t, m)
	// secondo "processo": altra connessione allo stesso database
	st2, err := store.Open(st.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	c2 := scopus.New(m.URL, "KEY", "", 1000)
	e2 := &Engine{Client: c2, Store: st2}

	id, _ := NewJob(st, "t", "TITLE(x)", "COMPLETE", "none", 0, 0)
	gate := make(chan struct{})
	started := make(chan struct{}, 1)
	m.OnSearch = func(n int) {
		if n == 1 {
			started <- struct{}{}
			<-gate
		}
	}
	done := make(chan error, 1)
	go func() { done <- e1.RunJob(context.Background(), id) }()
	<-started
	if err := e2.RunJob(context.Background(), id); !errors.Is(err, store.ErrJobBusy) {
		t.Fatalf("secondo esecutore: atteso ErrJobBusy, ottenuto %v", err)
	}
	if err := st2.DeleteJob(id); !errors.Is(err, store.ErrJobBusy) {
		t.Fatalf("eliminazione durante l'esecuzione: %v", err)
	}
	if j, _ := st2.GetJob(id); j.Status != "running" {
		t.Fatalf("stato visto dall'altro processo: %q", j.Status)
	}
	close(gate)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	// rilasciato: ora l'altro può eseguirlo (già completo) ed eliminarlo
	if err := e2.RunJob(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if err := st2.DeleteJob(id); err != nil {
		t.Fatal(err)
	}
}

// Un processo terminato senza rilasciare il lease: lo stato non resta
// "running" e il job si riprende dopo la scadenza.
func TestStaleRunningJob(t *testing.T) {
	m := newMock(t, 10)
	e, st := setup(t, m)
	id, _ := NewJob(st, "t", "TITLE(x)", "STANDARD", "none", 0, 0)
	if err := st.AcquireJob(id, "morto", time.Second); err != nil {
		t.Fatal(err)
	}
	st.SetJobStatus(id, "running", "", time.Time{})
	if j, _ := st.GetJob(id); j.Status != "running" {
		t.Fatalf("lease valido: %q", j.Status)
	}
	if err := e.RunJob(context.Background(), id); !errors.Is(err, store.ErrJobBusy) {
		t.Fatalf("lease altrui valido: %v", err)
	}
	time.Sleep(2100 * time.Millisecond)
	if j, _ := st.GetJob(id); j.Status != "paused" || j.Error == "" {
		t.Fatalf("lease scaduto: stato %q %q", j.Status, j.Error)
	}
	if err := e.RunJob(context.Background(), id); err != nil {
		t.Fatalf("ripresa dopo la scadenza: %v", err)
	}
	if j, _ := st.GetJob(id); j.Status != "done" {
		t.Fatalf("stato finale %q", j.Status)
	}
}

// Il lease si rinnova durante esecuzioni lunghe e, se viene perso, il job si ferma.
func TestLeaseRenewAndLoss(t *testing.T) {
	old := leaseTTL
	leaseTTL = 400 * time.Millisecond
	defer func() { leaseTTL = old }()
	m := newMock(t, 50)
	e, st := setup(t, m)
	id, _ := NewJob(st, "t", "TITLE(x)", "COMPLETE", "none", 0, 0)
	m.OnSearch = func(n int) { time.Sleep(150 * time.Millisecond) } // 2 pagine = 300ms+: oltre metà TTL
	if err := e.RunJob(context.Background(), id); err != nil {
		t.Fatalf("esecuzione oltre il TTL senza rinnovo: %v", err)
	}
	// perdita del lease: un altro owner subentra (simulato) e l'esecuzione si interrompe
	id2, _ := NewJob(st, "t2", "TITLE(x)", "COMPLETE", "none", 0, 0)
	m.OnSearch = func(n int) {
		st.ReleaseJob(id2, "") // nessun effetto
		st.ForceLease(id2, "intruso", time.Minute)
		time.Sleep(200 * time.Millisecond)
	}
	err := e.RunJob(context.Background(), id2)
	if !errors.Is(err, errLeaseLost) {
		t.Fatalf("atteso errLeaseLost, ottenuto %v", err)
	}
}
