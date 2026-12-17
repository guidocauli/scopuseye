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
	client, o, warn := Clients(cfg, profile, st)
	svc := service.New(st, client, o, cfg.FilesDir())
	return &Opened{Backend: svc, Local: svc, Cfg: cfg, Warning: warn,
		Close: func() { svc.Close(); st.Close() }}, nil
}

// Clients costruisce i client Elsevier e Unpaywall del profilo; senza API
// key restituisce nil e il motivo (warn).
func Clients(cfg *config.Config, profile string, st *store.Store) (*scopus.Client, *oa.Client, string) {
	pr, _, err := cfg.Resolve(profile)
	if err != nil {
		return nil, nil, err.Error()
	}
	c := scopus.New(pr.BaseURL, pr.APIKey, pr.InstToken, pr.RPS)
	c.Quotas = st
	o := oa.New(os.Getenv("SCOPUSEYE_UNPAYWALL_URL"), pr.UnpaywallEmail)
	o.AllowPrivate = os.Getenv("SCOPUSEYE_OA_ALLOW_PRIVATE") == "1"
	return c, o, ""
}

// Reload rilegge la configurazione e sostituisce i client del servizio
// locale senza riavvio. Restituisce l'eventuale avviso (es. API key mancante).
func (o *Opened) Reload(profile string) (string, error) {
	if o.Local == nil {
		return "", errors.New("modalità remota: le impostazioni sono sul server")
	}
	cfg, err := config.Load()
	if err != nil {
		return "", err
	}
	c, oac, warn := Clients(cfg, profile, o.Local.Store)
	o.Local.SetClients(c, oac)
	o.Cfg, o.Warning = cfg, warn
	return warn, nil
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
