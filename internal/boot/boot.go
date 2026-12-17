// Package boot costruisce il Backend usato da CLI, TUI e GUI: locale
// (database e client Elsevier) oppure remoto (server scopuseye).
package boot

import (
	"errors"
	"fmt"
	"os"

	"github.com/guidocauli/scopuseye/internal/config"
	"github.com/guidocauli/scopuseye/internal/oa"
	"github.com/guidocauli/scopuseye/internal/remote"
	"github.com/guidocauli/scopuseye/internal/scopus"
	"github.com/guidocauli/scopuseye/internal/service"
	"github.com/guidocauli/scopuseye/internal/store"
)

// Opened è il risultato di Open.
type Opened struct {
	Backend service.Backend
	Local   *service.Service // nil in modalità remota
	Cfg     *config.Config   // nil in modalità remota
	Remote  string           // URL del server, se remoto
	// Warning: avviso non bloccante (es. API key mancante: solo consultazione).
	Warning string
	Close   func()
}

// OpenLocal apre database e client Elsevier. Senza API key il servizio
// funziona in sola consultazione dei dati locali.
func OpenLocal(profile string) (*Opened, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		return nil, err
	}
	var client *scopus.Client
	var o *oa.Client
	warn := ""
	pr, _, rerr := cfg.Resolve(profile)
	if rerr == nil {
		client = scopus.New(pr.BaseURL, pr.APIKey, pr.InstToken, pr.RPS)
		client.Quotas = st
		o = oa.New(os.Getenv("SCOPUSEYE_UNPAYWALL_URL"), pr.UnpaywallEmail)
		o.AllowPrivate = os.Getenv("SCOPUSEYE_OA_ALLOW_PRIVATE") == "1"
	} else {
		warn = rerr.Error()
	}
	svc := service.New(st, client, o, cfg.FilesDir())
	return &Opened{Backend: svc, Local: svc, Cfg: cfg, Warning: warn,
		Close: func() { svc.Close(); st.Close() }}, nil
}

// Open sceglie locale o remoto: se remoteURL (o SCOPUSEYE_REMOTE) è
// valorizzato usa il server; il token viene da token o SCOPUSEYE_TOKEN.
func Open(profile, remoteURL, token string) (*Opened, error) {
	if remoteURL == "" {
		remoteURL = os.Getenv("SCOPUSEYE_REMOTE")
	}
	if token == "" {
		token = os.Getenv("SCOPUSEYE_TOKEN")
	}
	if remoteURL == "" {
		return OpenLocal(profile)
	}
	if token == "" {
		return nil, errors.New("server remoto: serve un token (SCOPUSEYE_TOKEN o --token)")
	}
	return &Opened{Backend: remote.New(remoteURL, token), Remote: remoteURL, Close: func() {}}, nil
}

// Describe è una riga per titoli e log.
func (o *Opened) Describe() string {
	if o.Remote != "" {
		return fmt.Sprintf("server %s", o.Remote)
	}
	return "locale"
}
