package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInitLoadResolve(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SCOPUSEYE_CONFIG", filepath.Join(dir, "sub", "c.toml"))
	t.Setenv("SCOPUSEYE_DATA", filepath.Join(dir, "data"))
	t.Setenv("SCOPUSEYE_APIKEY", "")
	t.Setenv("SCOPUSEYE_INSTTOKEN", "")
	t.Setenv("SCOPUSEYE_BASEURL", "")
	p, err := Init()
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != 0o600 {
		t.Fatalf("permessi %v, attesi 0600", st.Mode().Perm())
	}
	if _, err := Init(); err == nil {
		t.Fatal("Init ha sovrascritto un file esistente")
	}
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Resolve(""); err == nil {
		t.Fatal("API key vuota accettata")
	}
	t.Setenv("SCOPUSEYE_APIKEY", "K")
	t.Setenv("SCOPUSEYE_INSTTOKEN", "T")
	pr, name, err := c.Resolve("")
	if err != nil || name != "cnr" || pr.APIKey != "K" || pr.InstToken != "T" || pr.BaseURL != DefaultBaseURL || pr.RPS != 8 {
		t.Fatalf("%+v %q %v", pr, name, err)
	}
	if c.DBPath() != filepath.Join(dir, "data", "scopuseye.db") {
		t.Fatalf("db path: %s", c.DBPath())
	}
}
