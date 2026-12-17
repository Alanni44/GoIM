package rpcsecurity

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	hp "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func fixture(t *testing.T) func(string, string) Config {
	t.Helper()
	dir := t.TempDir()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	caFile := filepath.Join(dir, "ca.pem")
	os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600)
	return func(name, role string) Config {
		k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		identity, _ := url.Parse("spiffe://goim/" + role)
		cert := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), DNSNames: []string{name}, URIs: []*url.URL{identity}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}}
		der, err := x509.CreateCertificate(rand.Reader, cert, ca, &k.PublicKey, key)
		if err != nil {
			t.Fatal(err)
		}
		keyDER, _ := x509.MarshalPKCS8PrivateKey(k)
		cf, kf := filepath.Join(dir, name+role+".pem"), filepath.Join(dir, name+role+".key")
		os.WriteFile(cf, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600)
		os.WriteFile(kf, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0600)
		return Config{CAFile: caFile, CertFile: cf, KeyFile: kf}
	}
}

func TestAuthenticatedRolesAndHostname(t *testing.T) {
	makeConfig := fixture(t)
	serverConfig := makeConfig("localhost", "message")
	opts, err := serverConfig.ServerOptions("gateway")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer(opts...)
	hp.RegisterHealthServer(server, health.NewServer())
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go server.Serve(listener)
	defer server.Stop()
	for _, tc := range []struct {
		name, role, hostname string
		want                 codes.Code
	}{
		{"gateway allowed", "gateway", "localhost", codes.OK},
		{"push denied", "push", "localhost", codes.PermissionDenied},
		{"wrong hostname", "gateway", "wrong.invalid", codes.Unavailable},
		{"plaintext denied", "", "", codes.Unavailable},
		{"untrusted CA", "foreign", "localhost", codes.Unavailable},
		{"no client certificate", "no-cert", "localhost", codes.Unavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var cred credentials.TransportCredentials
			if tc.role == "" {
				cred = insecure.NewCredentials()
			} else if tc.role == "no-cert" {
				pemCA, _ := os.ReadFile(serverConfig.CAFile)
				pool := x509.NewCertPool()
				pool.AppendCertsFromPEM(pemCA)
				cred = credentials.NewTLS(&tls.Config{RootCAs: pool, ServerName: tc.hostname, MinVersion: tls.VersionTLS12})
			} else {
				c := makeConfig("client", tc.role)
				if tc.role == "foreign" {
					c = fixture(t)("client", "gateway")
				}
				cred, err = c.ClientCredentials()
				if err != nil {
					t.Fatal(err)
				}
				if err = cred.OverrideServerName(tc.hostname); err != nil {
					t.Fatal(err)
				}
			}
			conn, err := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(cred))
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_, err = hp.NewHealthClient(conn).Check(ctx, &hp.HealthCheckRequest{})
			if status.Code(err) != tc.want {
				t.Fatalf("code=%v want %v: %v", status.Code(err), tc.want, err)
			}
		})
	}
}

func TestMissingCredentialsFailClosed(t *testing.T) {
	for _, name := range []string{"GOIM_RPC_CA_FILE", "GOIM_RPC_CERT_FILE", "GOIM_RPC_KEY_FILE"} {
		t.Setenv(name, "")
	}
	if _, err := LoadEnvironment().ClientCredentials(); err == nil {
		t.Fatal("missing client credentials accepted")
	}
	if _, err := (Config{}).ServerOptions("gateway"); err == nil {
		t.Fatal("missing server credentials accepted")
	}
}

func TestDeliveryAllowsOnlyPushRole(t *testing.T) {
	makeConfig := fixture(t)
	opts, err := makeConfig("localhost", "gateway").ServerOptions("push")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer(opts...)
	hp.RegisterHealthServer(server, health.NewServer())
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go server.Serve(listener)
	defer server.Stop()
	for _, role := range []string{"push", "gateway", "message"} {
		t.Run(role, func(t *testing.T) {
			cred, err := makeConfig("client", role).ClientCredentials()
			if err != nil {
				t.Fatal(err)
			}
			if err = cred.OverrideServerName("localhost"); err != nil {
				t.Fatal(err)
			}
			conn, err := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(cred))
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_, err = hp.NewHealthClient(conn).Check(ctx, &hp.HealthCheckRequest{})
			want := codes.PermissionDenied
			if role == "push" {
				want = codes.OK
			}
			if status.Code(err) != want {
				t.Fatalf("%s code=%v want=%v: %v", role, status.Code(err), want, err)
			}
		})
	}
}
