// Generate disposable development certificates outside the source tree.
package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"flag"
	"fmt"
	"log"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

func main() {
	out := flag.String("out", "", "new output directory (outside the repository)")
	flag.Parse()
	if *out == "" {
		log.Fatal("-out is required; use a directory outside the repository")
	}
	if err := generate(*out); err != nil {
		log.Fatal(err)
	}
	fmt.Println("Development RPC certificates written to", *out)
}
func generate(dir string) error {
	if err := os.Mkdir(dir, 0700); err != nil {
		return fmt.Errorf("create new certificate directory: %w", err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	now := time.Now()
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "GoIM development RPC CA"}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(30 * 24 * time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, &key.PublicKey, key)
	if err != nil {
		return err
	}
	if err = writePEM(filepath.Join(dir, "ca.pem"), "CERTIFICATE", der); err != nil {
		return err
	}
	for index, name := range []string{"message", "gateway-1", "gateway-2", "push"} {
		role := name
		if name == "gateway-1" || name == "gateway-2" {
			role = "gateway"
		}
		identity, _ := url.Parse("spiffe://goim/" + role)
		serviceKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return err
		}
		cert := &x509.Certificate{SerialNumber: big.NewInt(int64(index + 2)), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name, "localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}, URIs: []*url.URL{identity}, NotBefore: now.Add(-time.Minute), NotAfter: ca.NotAfter, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}}
		certDER, err := x509.CreateCertificate(rand.Reader, cert, ca, &serviceKey.PublicKey, key)
		if err != nil {
			return err
		}
		if err = writePEM(filepath.Join(dir, name+".pem"), "CERTIFICATE", certDER); err != nil {
			return err
		}
		keyDER, err := x509.MarshalPKCS8PrivateKey(serviceKey)
		if err != nil {
			return err
		}
		if err = writePEM(filepath.Join(dir, name+".key"), "PRIVATE KEY", keyDER); err != nil {
			return err
		}
	}
	return nil
}
func writePEM(path, kind string, data []byte) error {
	return os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: data}), 0600)
}
