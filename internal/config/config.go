// Package config gestisce profili (API key, insttoken) e percorsi.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
)

type Profile struct {
	APIKey    string  `toml:"apikey"`
	InstToken string  `toml:"insttoken"`
	BaseURL   string  `toml:"base_url"`
	RPS       float64 `toml:"rps"` // richieste al secondo (default 8)
	// UnpaywallEmail: contatto richiesto da Unpaywall per le ricerche OA.
	UnpaywallEmail string `toml:"unpaywall_email"`
}

// Server configura `scopuseye serve`.
type Server struct {
	Listen       string   `toml:"listen"` // default 127.0.0.1:8480
	TLSCert      string   `toml:"tls_cert"`
	TLSKey       string   `toml:"tls_key"`
	AllowOrigins []string `toml:"allow_origins"` // origini CORS per i frontend web
	// OutputRoot: radice delle cartelle di output dei job create via API
	// (default: <data_dir>/output).
	OutputRoot string `toml:"output_root"`
}

type Config struct {
	DefaultProfile string             `toml:"default_profile"`
	DataDir        string             `toml:"data_dir"`
	Profiles       map[string]Profile `toml:"profiles"`
	Server         Server             `toml:"server"`
}

const DefaultBaseURL = "https://api.elsevier.com"

const template = `# scopuseye - configurazione
# Questo file contiene segreti: permessi 0600.
default_profile = "cnr"
# data_dir = "~/.local/share/scopuseye"

[server]
# listen        = "127.0.0.1:8480"
# tls_cert      = ""
# tls_key       = ""
# allow_origins = ["https://frontend.example.org"]   # CORS: origini esatte
# output_root   = "/srv/scopuseye/output"            # radice delle cartelle di output dei job (default <data_dir>/output)

[profiles.cnr]
apikey    = ""   # API key dal portale sviluppatori Elsevier
insttoken = ""   # opzionale: serve fuori dalla rete istituzionale
# rps     = 8    # richieste/secondo (limite Elsevier: 9)
# unpaywall_email = ""   # contatto richiesto da Unpaywall (fonte open access del comando fetch)
`

func expand(p string) string {
	if strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, p[2:])
		}
	}
	return p
}

// Path restituisce il percorso del file di configurazione.
func Path() string {
	if p := os.Getenv("SCOPUSEYE_CONFIG"); p != "" {
		return expand(p)
	}
	d, err := os.UserConfigDir()
	if err != nil {
		d = "."
	}
	return filepath.Join(d, "scopuseye", "config.toml")
}

// Init crea il file di configurazione di esempio (0600) se non esiste.
func Init() (string, error) {
	p := Path()
	if _, err := os.Stat(p); err == nil {
		return p, fmt.Errorf("esiste già: %s", p)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return p, err
	}
	return p, os.WriteFile(p, []byte(template), 0o600)
}

// Load legge la configurazione; le variabili d'ambiente hanno la precedenza.
func Load() (*Config, error) {
	c := &Config{Profiles: map[string]Profile{}}
	p := Path()
	if st, err := os.Stat(p); err == nil {
		if st.Mode().Perm()&0o077 != 0 {
			fmt.Fprintf(os.Stderr, "avviso: %s ha permessi troppo aperti (consigliato 0600)\n", p)
		}
		if _, err := toml.DecodeFile(p, c); err != nil {
			return nil, fmt.Errorf("config %s: %w", p, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if c.Profiles == nil {
		c.Profiles = map[string]Profile{}
	}
	if c.DefaultProfile == "" {
		c.DefaultProfile = "default"
	}
	if d := os.Getenv("SCOPUSEYE_DATA"); d != "" { // l'ambiente prevale sul file
		c.DataDir = d
	}
	if c.DataDir == "" {
		if h, err := os.UserHomeDir(); err == nil {
			c.DataDir = filepath.Join(h, ".local", "share", "scopuseye")
		} else {
			c.DataDir = "."
		}
	}
	c.DataDir = expand(c.DataDir)
	return c, nil
}

// Resolve restituisce il profilo attivo, applicando gli override da ambiente.
func (c *Config) Resolve(name string) (Profile, string, error) {
	explicit := name != ""
	if name == "" {
		name = c.DefaultProfile
	}
	pr, known := c.Profiles[name]
	if explicit && !known && len(c.Profiles) > 0 {
		return pr, name, fmt.Errorf("profilo %q inesistente in %s", name, Path())
	}
	if v := os.Getenv("SCOPUSEYE_APIKEY"); v != "" {
		pr.APIKey = v
	}
	if v := os.Getenv("SCOPUSEYE_INSTTOKEN"); v != "" {
		pr.InstToken = v
	}
	if v := os.Getenv("SCOPUSEYE_BASEURL"); v != "" {
		pr.BaseURL = v
	}
	if v := os.Getenv("SCOPUSEYE_UNPAYWALL_EMAIL"); v != "" {
		pr.UnpaywallEmail = v
	}
	if pr.BaseURL == "" {
		pr.BaseURL = DefaultBaseURL
	}
	if pr.RPS <= 0 {
		pr.RPS = 8
	}
	if pr.APIKey == "" {
		return pr, name, fmt.Errorf("profilo %q senza API key: esegui `scopuseye config init` e compila %s (oppure SCOPUSEYE_APIKEY)", name, Path())
	}
	return pr, name, nil
}

// DBPath e FilesDir derivano da DataDir.
func (c *Config) DBPath() string   { return filepath.Join(c.DataDir, "scopuseye.db") }
func (c *Config) FilesDir() string { return filepath.Join(c.DataDir, "files") }

// TokensPath è il file dei token API (solo hash).
func (c *Config) TokensPath() string { return filepath.Join(c.DataDir, "tokens.json") }

// SaveProfile aggiorna (o crea) un profilo nel file di configurazione senza
// toccare le altre sezioni. Il file viene riscritto: i commenti del modello
// iniziale non sono conservati. Scrittura atomica con permessi 0600.
func SaveProfile(name string, p Profile, makeDefault bool) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("nome del profilo vuoto")
	}
	path := Path()
	raw := &Config{Profiles: map[string]Profile{}}
	if _, err := toml.DecodeFile(path, raw); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("config %s: %w", path, err)
	}
	if raw.Profiles == nil {
		raw.Profiles = map[string]Profile{}
	}
	raw.Profiles[name] = p
	if makeDefault || raw.DefaultProfile == "" {
		raw.DefaultProfile = name
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(Render(raw)); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// tq scrive una stringa TOML (basic string) con gli escape necessari.
func tq(v string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range v {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\r':
			b.WriteString(`\r`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\u%04X`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// opt scrive "chiave = valore" oppure, se vuoto, la riga commentata d'esempio.
func opt(b *strings.Builder, key, val, example, comment string) {
	pad := strings.Repeat(" ", max(1, 14-len(key)))
	c := ""
	if comment != "" {
		c = "   # " + comment
	}
	if val != "" {
		fmt.Fprintf(b, "%s%s= %s%s\n", key, pad, val, c)
	} else {
		fmt.Fprintf(b, "# %s%s= %s%s\n", key, pad, example, c)
	}
}

// Render produce il file di configurazione commentato (come il modello
// iniziale), con i valori di c. I commenti scritti a mano non si conservano.
func Render(c *Config) string {
	var b strings.Builder
	b.WriteString("# scopuseye - configurazione\n# Questo file contiene segreti: permessi 0600.\n")
	b.WriteString("# Le variabili SCOPUSEYE_APIKEY, SCOPUSEYE_INSTTOKEN, SCOPUSEYE_BASEURL,\n# SCOPUSEYE_UNPAYWALL_EMAIL e SCOPUSEYE_DATA prevalgono su questo file.\n\n")
	opt(&b, "default_profile", qOr(c.DefaultProfile), `"cnr"`, "profilo usato senza -p")
	opt(&b, "data_dir", qOr(c.DataDir), `"~/.local/share/scopuseye"`, "database e full text")
	b.WriteString("\n[server]   # scopuseye serve\n")
	opt(&b, "listen", qOr(c.Server.Listen), `"127.0.0.1:8480"`, "")
	opt(&b, "tls_cert", qOr(c.Server.TLSCert), `"/etc/ssl/scopuseye.pem"`, "obbligatorio fuori da loopback (o --allow-plain-http)")
	opt(&b, "tls_key", qOr(c.Server.TLSKey), `"/etc/ssl/scopuseye.key"`, "")
	if len(c.Server.AllowOrigins) > 0 {
		var q []string
		for _, o := range c.Server.AllowOrigins {
			q = append(q, tq(o))
		}
		opt(&b, "allow_origins", "["+strings.Join(q, ", ")+"]", "", "CORS: origini esatte")
	} else {
		opt(&b, "allow_origins", "", `["https://frontend.example.org"]`, "CORS: origini esatte")
	}
	opt(&b, "output_root", qOr(c.Server.OutputRoot), `"/srv/scopuseye/output"`, "radice delle cartelle di output (default <data_dir>/output)")
	names := make([]string, 0, len(c.Profiles))
	for n := range c.Profiles {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		p := c.Profiles[n]
		key := n
		if !bareKey(n) {
			key = tq(n)
		}
		fmt.Fprintf(&b, "\n[profiles.%s]\n", key)
		fmt.Fprintf(&b, "apikey          = %s   # API key dal portale sviluppatori Elsevier\n", tq(p.APIKey))
		fmt.Fprintf(&b, "insttoken       = %s   # opzionale: fuori dalla rete istituzionale\n", tq(p.InstToken))
		opt(&b, "base_url", qOr(p.BaseURL), tq(DefaultBaseURL), "")
		rps := ""
		if p.RPS > 0 {
			rps = strconv.FormatFloat(p.RPS, 'f', -1, 64)
		}
		opt(&b, "rps", rps, "8", "richieste/secondo (limite Elsevier: 9)")
		opt(&b, "unpaywall_email", qOr(p.UnpaywallEmail), `"nome@ente.it"`, "contatto richiesto da Unpaywall (full text open access)")
	}
	return b.String()
}

func qOr(v string) string {
	if v == "" {
		return ""
	}
	return tq(v)
}

func bareKey(k string) bool {
	for _, r := range k {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return false
		}
	}
	return k != ""
}
