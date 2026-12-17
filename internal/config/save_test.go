package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSaveProfile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SCOPUSEYE_CONFIG", filepath.Join(dir, "sub", "c.toml"))
	t.Setenv("SCOPUSEYE_DATA", dir)
	if err := SaveProfile("", Profile{}, false); err == nil {
		t.Fatal("nome vuoto accettato")
	}
	if err := SaveProfile("cnr", Profile{APIKey: "K1", InstToken: "T1", UnpaywallEmail: "a@b.it"}, false); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(Path())
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("permessi %v", st.Mode().Perm())
	}
	if err := SaveProfile("altro", Profile{APIKey: "K2"}, false); err != nil {
		t.Fatal(err)
	}
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.DefaultProfile != "cnr" || c.Profiles["cnr"].APIKey != "K1" || c.Profiles["cnr"].InstToken != "T1" || c.Profiles["altro"].APIKey != "K2" {
		t.Fatalf("%+v", c)
	}
	// aggiornare un profilo non altera gli altri; --default lo rende predefinito
	if err := SaveProfile("altro", Profile{APIKey: "K3"}, true); err != nil {
		t.Fatal(err)
	}
	c, _ = Load()
	if c.DefaultProfile != "altro" || c.Profiles["altro"].APIKey != "K3" || c.Profiles["cnr"].APIKey != "K1" {
		t.Fatalf("%+v", c)
	}
	// nessun file temporaneo residuo
	ents, _ := os.ReadDir(filepath.Dir(Path()))
	if len(ents) != 1 {
		t.Fatalf("file residui: %v", ents)
	}
	// i segreti da ambiente non vengono scritti nel file
	t.Setenv("SCOPUSEYE_APIKEY", "DA-AMBIENTE")
	_ = SaveProfile("altro", Profile{APIKey: "K3"}, false)
	b, _ := os.ReadFile(Path())
	if string(b) == "" || contains(string(b), "DA-AMBIENTE") {
		t.Fatal("segreto d'ambiente scritto su file")
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestEnvDataDirAndUnknownProfile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SCOPUSEYE_CONFIG", filepath.Join(dir, "c.toml"))
	os.WriteFile(filepath.Join(dir, "c.toml"), []byte("data_dir = \"/da/file\"\ndefault_profile = \"cnr\"\n[profiles.cnr]\napikey = \"K\"\n"), 0o600)
	t.Setenv("SCOPUSEYE_DATA", filepath.Join(dir, "da-ambiente"))
	c, err := Load()
	if err != nil || c.DataDir != filepath.Join(dir, "da-ambiente") {
		t.Fatalf("SCOPUSEYE_DATA deve prevalere sul file: %q %v", c.DataDir, err)
	}
	if _, _, err := c.Resolve("cnrr"); err == nil || !contains(err.Error(), "inesistente") {
		t.Fatalf("profilo sbagliato: %v", err)
	}
	if p, _, err := c.Resolve(""); err != nil || p.APIKey != "K" {
		t.Fatalf("profilo predefinito: %v", err)
	}
}
