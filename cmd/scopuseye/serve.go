package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/guidocauli/scopuseye/internal/api"
	"github.com/guidocauli/scopuseye/internal/boot"
	"github.com/guidocauli/scopuseye/internal/config"
	"github.com/guidocauli/scopuseye/internal/service"
	"github.com/guidocauli/scopuseye/internal/version"
)

func isLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// openService costruisce il service locale; senza API key restano
// disponibili le sole funzioni sui dati locali (con un avviso).
func openService(profile string) (*service.Service, *config.Config, error) {
	o, err := boot.OpenLocal(profile)
	if err != nil {
		return nil, nil, err
	}
	if o.Warning != "" {
		logf("avviso: %s\n  modalità sola consultazione: ricerche e download non disponibili", o.Warning)
	}
	// la chiusura è a carico del chiamante (store e service)
	return o.Local, o.Cfg, nil
}

func cmdServe(ctx context.Context, args []string) error {
	fs, prof := newFlags("serve")
	listen := fs.String("listen", "", "indirizzo (default 127.0.0.1:8480 o config)")
	cert := fs.String("tls-cert", "", "certificato TLS")
	key := fs.String("tls-key", "", "chiave TLS")
	origins := fs.String("allow-origin", "", "origini CORS ammesse, separate da virgola")
	noAuth := fs.Bool("no-auth", false, "nessuna autenticazione (solo sviluppo, solo loopback)")
	outRoot := fs.String("output-root", "", "radice delle cartelle di output dei job create via API (default <data_dir>/output)")
	plain := fs.Bool("allow-plain-http", false, "consente HTTP in chiaro fuori da loopback (es. dietro reverse proxy TLS)")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	svc, cfg, err := openService(*prof)
	if err != nil {
		return err
	}
	defer svc.Store.Close()
	defer svc.Close()

	svc.OutputRoot = expandPath(firstNonEmpty(*outRoot, cfg.Server.OutputRoot, filepath.Join(cfg.DataDir, "output")))
	if err := os.MkdirAll(svc.OutputRoot, 0o750); err != nil {
		return fmt.Errorf("radice delle cartelle di output: %w", err)
	}
	addr := firstNonEmpty(*listen, cfg.Server.Listen, "127.0.0.1:8480")
	certF, keyF := firstNonEmpty(*cert, cfg.Server.TLSCert), firstNonEmpty(*key, cfg.Server.TLSKey)
	if (certF == "") != (keyF == "") {
		return errors.New("--tls-cert e --tls-key vanno indicati insieme")
	}
	tls := certF != ""
	if !isLoopback(addr) && !tls && !*plain {
		return fmt.Errorf("%s non è loopback e manca TLS: usa --tls-cert/--tls-key, oppure --allow-plain-http se un reverse proxy fornisce TLS", addr)
	}
	if *noAuth && !isLoopback(addr) {
		return errors.New("--no-auth è consentito solo su loopback")
	}
	var origs []string
	for _, o := range strings.Split(*origins, ",") {
		if o = strings.TrimSpace(o); o != "" {
			origs = append(origs, o)
		}
	}
	origs = append(origs, cfg.Server.AllowOrigins...)

	ts := &api.TokenStore{Path: cfg.TokensPath()}
	if !*noAuth && ts.Count() == 0 {
		return fmt.Errorf("nessun token API: creane uno con `scopuseye token add --name <nome> --scope rw` (file %s)", cfg.TokensPath())
	}
	lg := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	srv := api.New(svc, api.Options{Tokens: ts, NoAuth: *noAuth, AllowOrigins: origs, Logger: lg})
	hs := &http.Server{
		Addr: addr, Handler: srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 60 * time.Second, IdleTimeout: 120 * time.Second,
		// niente WriteTimeout: export e SSE sono stream di lunga durata
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	scheme := "http"
	if tls {
		scheme = "https"
	}
	logf("%s: API su %s://%s/api/v1 (specifica: /api/v1/openapi.yaml)", version.Banner(), scheme, ln.Addr())
	if *noAuth {
		logf("ATTENZIONE: autenticazione disabilitata (solo loopback)")
	}
	errc := make(chan error, 1)
	go func() {
		if tls {
			errc <- hs.ServeTLS(ln, certF, keyF)
		} else {
			errc <- hs.Serve(ln)
		}
	}()
	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		logf("arresto in corso (i task in esecuzione vengono fermati e salvati)…")
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = hs.Shutdown(sctx)
	}
	return nil
}

func expandPath(p string) string {
	if strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, p[2:])
		}
	}
	if a, err := filepath.Abs(p); err == nil {
		return a
	}
	return p
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

func cmdToken(args []string) error {
	if len(args) == 0 {
		return errors.New("token: sottocomando richiesto (add|list|rm)")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ts := &api.TokenStore{Path: cfg.TokensPath()}
	sub, rest := args[0], args[1:]
	switch sub {
	case "add":
		fs := flag.NewFlagSet("token add", flag.ContinueOnError)
		name := fs.String("name", "", "nome del token")
		scope := fs.String("scope", "ro", "ro|rw")
		if _, err := parse(fs, rest); err != nil {
			return err
		}
		tok, err := ts.Add(*name, *scope)
		if err != nil {
			return err
		}
		fmt.Println(tok)
		logf("token %q (%s) creato: salvalo ora, non sarà più mostrato (nel file c'è solo l'hash)", *name, *scope)
	case "list":
		recs, err := ts.List()
		if err != nil {
			return err
		}
		tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "NOME\tSCOPE\tCREATO")
		for _, r := range recs {
			fmt.Fprintf(tw, "%s\t%s\t%s\n", r.Name, r.Scope, r.Created.Local().Format("2006-01-02 15:04"))
		}
		return tw.Flush()
	case "rm":
		if len(rest) != 1 {
			return errors.New("token rm <nome>")
		}
		if err := ts.Remove(rest[0]); err != nil {
			return err
		}
		fmt.Println("token", rest[0], "revocato")
	default:
		return fmt.Errorf("token: sottocomando %q sconosciuto", sub)
	}
	return nil
}
