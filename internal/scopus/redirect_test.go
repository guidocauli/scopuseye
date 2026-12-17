package scopus

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Le credenziali Elsevier non devono raggiungere un host diverso dopo un redirect.
func TestRedirectDoesNotLeakCredentials(t *testing.T) {
	var got http.Header
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.Write([]byte("%PDF-1.4 ok"))
	}))
	defer other.Close()
	var sameHost http.Header
	els := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/content/article/doi/10.1016/x":
			http.Redirect(w, r, other.URL+"/cdn/x.pdf", http.StatusSeeOther)
		case "/content/article/doi/10.1016/y":
			http.Redirect(w, r, "/interno", http.StatusFound)
		case "/interno":
			sameHost = r.Header.Clone()
			w.Write([]byte("%PDF-1.4 ok"))
		}
	}))
	defer els.Close()
	c := New(els.URL, "SECRETKEY", "SECRETTOK", 100)
	b, err := c.Article(context.Background(), "10.1016/x", "application/pdf")
	if err != nil || string(b) != "%PDF-1.4 ok" {
		t.Fatalf("redirect non seguito: %v %q", err, b)
	}
	if got.Get("X-ELS-APIKey") != "" || got.Get("X-ELS-Insttoken") != "" {
		t.Fatalf("credenziali inviate a un altro host: %v", got)
	}
	// stesso host: le credenziali restano (servono all'API)
	if _, err := c.Article(context.Background(), "10.1016/y", "application/pdf"); err != nil {
		t.Fatal(err)
	}
	if sameHost.Get("X-ELS-APIKey") != "SECRETKEY" {
		t.Fatal("credenziali tolte anche sullo stesso host")
	}
}
