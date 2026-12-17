package oa

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestPublicIP(t *testing.T) {
	for _, c := range []struct {
		ip   string
		want bool
	}{{"8.8.8.8", true}, {"2a00:1450::1", true}, {"127.0.0.1", false}, {"10.1.2.3", false}, {"192.168.1.1", false},
		{"172.16.0.1", false}, {"169.254.169.254", false}, {"100.64.0.1", false}, {"::1", false}, {"fe80::1", false},
		{"fd00::1", false}, {"0.0.0.0", false}} {
		if got := publicIP(parseIP(c.ip)); got != c.want {
			t.Errorf("%s: %v, atteso %v", c.ip, got, c.want)
		}
	}
}

// Un URL di PDF (dato di terzi) che punta alla rete interna non va scaricato,
// né direttamente né tramite redirect.
func TestDownloadRefusesPrivateHosts(t *testing.T) {
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("%PDF-1.4 segreto interno"))
	}))
	defer internal.Close()
	c := New("", "x@example.org")
	c.HostGap = time.Millisecond
	ctx := context.Background()
	for _, u := range []string{internal.URL + "/x.pdf", "http://localhost:1/x.pdf", "http://169.254.169.254/latest/meta-data"} {
		if _, err := c.DownloadPDF(ctx, u); !errors.Is(err, ErrPrivateHost) {
			t.Errorf("%s: atteso ErrPrivateHost, ottenuto %v", u, err)
		}
	}
	// con AllowPrivate (solo simulatore) il download funziona
	c2 := New("", "x@example.org")
	c2.AllowPrivate = true
	c2.HostGap = time.Millisecond
	if b, err := c2.DownloadPDF(ctx, internal.URL+"/x.pdf"); err != nil || !IsPDF(b) {
		t.Fatalf("AllowPrivate: %v", err)
	}
}

func TestRedirectToPrivateRefused(t *testing.T) {
	c := New("", "x@example.org")
	cl := c.pdfClient()
	req, _ := http.NewRequest("GET", "http://127.0.0.1/x", nil)
	via := []*http.Request{{}}
	if err := cl.CheckRedirect(req, via); !errors.Is(err, ErrPrivateHost) {
		t.Fatalf("redirect verso loopback: %v", err)
	}
	req2, _ := http.NewRequest("GET", "file:///etc/passwd", nil)
	if err := cl.CheckRedirect(req2, via); err == nil {
		t.Fatal("redirect verso file:// accettato")
	}
}

func parseIP(s string) net.IP { return net.ParseIP(s) }
