package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/guidocauli/scopuseye/internal/selftest"
)

func cmdSelftest(ctx context.Context, args []string) error {
	fs, prof := newFlags("selftest")
	query := fs.String("query", "", "query di prova (default: "+selftest.DefaultQuery+")")
	doi := fs.String("doi", "", "DOI Elsevier per la prova del full text (es. di una rivista in abbonamento)")
	save := fs.String("save", "", "cartella in cui salvare le risposte grezze (per diagnosi)")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	a, err := openApp(*prof, true)
	if err != nil {
		return err
	}
	defer a.close()
	fmt.Printf("profilo %s, %s\n", a.prof, a.client.BaseURL)
	labels := map[string]string{selftest.OK: "OK", selftest.Warn: "ATTENZIONE", selftest.Fail: "ERRORE", selftest.Skip: "SALTATO"}
	steps := selftest.Run(ctx, a.client, a.oa, selftest.Opts{Query: *query, DOI: *doi, SaveDir: *save}, func(s selftest.Step) {
		fmt.Printf("[%-10s] %-24s %s\n", labels[s.Status], s.Name, s.Detail)
	})
	if *save != "" {
		fmt.Println("risposte grezze in", *save)
	}
	if selftest.Failed(steps) {
		return errors.New("verifica non superata")
	}
	return nil
}
