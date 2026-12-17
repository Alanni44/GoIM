package main

import (
	"crypto/tls"
	"crypto/x509"
	"os"
	"path/filepath"
	"testing"
)

func TestGeneratedCertificates(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "certs")
	if err := generate(dir); err != nil {
		t.Fatal(err)
	}
	ca, err := os.ReadFile(filepath.Join(dir, "ca.pem"))
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		t.Fatal("invalid CA")
	}
	for _, name := range []string{"message", "gateway-1", "gateway-2", "push"} {
		pair, err := tls.LoadX509KeyPair(filepath.Join(dir, name+".pem"), filepath.Join(dir, name+".key"))
		if err != nil {
			t.Fatal(err)
		}
		cert, err := x509.ParseCertificate(pair.Certificate[0])
		if err != nil {
			t.Fatal(err)
		}
		for _, usage := range []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth} {
			if _, err = cert.Verify(x509.VerifyOptions{Roots: pool, DNSName: name, KeyUsages: []x509.ExtKeyUsage{usage}}); err != nil {
				t.Fatal(err)
			}
		}
		role := name
		if name == "gateway-1" || name == "gateway-2" {
			role = "gateway"
		}
		if len(cert.URIs) != 1 || cert.URIs[0].String() != "spiffe://goim/"+role {
			t.Fatalf("wrong identity for %s", name)
		}
	}
	if err := generate(dir); err == nil {
		t.Fatal("must refuse overwriting existing certificates")
	}
	if _, err := os.Stat(filepath.Join(dir, "ca.key")); !os.IsNotExist(err) {
		t.Fatal("development CA key must not be persisted")
	}
}
