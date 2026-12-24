package tlscert

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestClientTrustsOnlyItsServer(t *testing.T) {
	dir, other := t.TempDir(), t.TempDir()
	for _, d := range []string{dir, other} {
		if _, err := Create(d, []string{"127.0.0.1"}); err != nil {
			t.Fatal(err)
		}
	}
	if fi, err := os.Stat(filepath.Join(dir, "server.key")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("key: %v, %v", fi, err)
	}
	cert, err := tls.LoadX509KeyPair(filepath.Join(dir, "server.crt"), filepath.Join(dir, "server.key"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.NotFoundHandler())
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	srv.StartTLS()
	defer srv.Close()

	get := func(ca string) error {
		cfg, err := Client(ca)
		if err != nil {
			t.Fatal(err)
		}
		res, err := (&http.Client{Transport: &http.Transport{TLSClientConfig: cfg}}).Get(srv.URL)
		if err == nil {
			res.Body.Close()
		}
		return err
	}
	if err := get(filepath.Join(dir, "server.crt")); err != nil {
		t.Errorf("own certificate refused: %v", err)
	}
	if get(filepath.Join(other, "server.crt")) == nil {
		t.Error("another server's certificate was accepted")
	}
	if _, err := Client(filepath.Join(dir, "server.key")); err == nil {
		t.Error("a file without a certificate was accepted")
	}
}
