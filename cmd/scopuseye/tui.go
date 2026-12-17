package main

import (
	"context"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/guidocauli/scopuseye/internal/boot"
	"github.com/guidocauli/scopuseye/internal/tui"
)

func cmdTUI(_ context.Context, args []string) error {
	fs, prof := newFlags("tui")
	rem := fs.String("remote", "", "URL del server scopuseye (es. https://host:8480)")
	tok := fs.String("token", "", "token API (meglio la variabile SCOPUSEYE_TOKEN)")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	o, err := boot.Open(*prof, *rem, *tok)
	if err != nil {
		return err
	}
	defer o.Close()
	if o.Warning != "" {
		logf("avviso: %s\n  modalità sola consultazione: ricerche e download non disponibili", o.Warning)
	}
	m := tui.New(o.Backend)
	m.Remote = o.Remote != ""
	// mouse: rotella e clic sulle schede (per selezionare testo nel terminale
	// di solito basta tenere premuto Maiusc)
	_, err = tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion()).Run()
	return err
}
