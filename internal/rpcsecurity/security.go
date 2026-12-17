// Package rpcsecurity authenticates internal service calls using mutual TLS.
package rpcsecurity

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
)

type Config struct{ CAFile, CertFile, KeyFile string }

func LoadEnvironment() Config {
	return Config{CAFile: os.Getenv("GOIM_RPC_CA_FILE"), CertFile: os.Getenv("GOIM_RPC_CERT_FILE"), KeyFile: os.Getenv("GOIM_RPC_KEY_FILE")}
}

func (c Config) tlsConfig() (*tls.Config, error) {
	if c.CAFile == "" || c.CertFile == "" || c.KeyFile == "" {
		return nil, fmt.Errorf("GOIM_RPC_CA_FILE, GOIM_RPC_CERT_FILE and GOIM_RPC_KEY_FILE are required")
	}
	ca, err := os.ReadFile(c.CAFile)
	if err != nil {
		return nil, fmt.Errorf("read RPC CA: %w", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return nil, fmt.Errorf("RPC CA contains no certificates")
	}
	cert, err := tls.LoadX509KeyPair(c.CertFile, c.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("load RPC identity: %w", err)
	}
	return &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, ClientCAs: roots, Certificates: []tls.Certificate{cert}}, nil
}

// ClientCredentials leaves ServerName unset so gRPC verifies the target hostname.
func (c Config) ClientCredentials() (credentials.TransportCredentials, error) {
	conf, err := c.tlsConfig()
	if err != nil {
		return nil, err
	}
	return credentials.NewTLS(conf), nil
}

// ServerOptions requires a trusted client certificate and its exact service URI.
func (c Config) ServerOptions(role string) ([]grpc.ServerOption, error) {
	if role != "gateway" && role != "push" {
		return nil, fmt.Errorf("unsupported RPC caller role %q", role)
	}
	conf, err := c.tlsConfig()
	if err != nil {
		return nil, err
	}
	conf.ClientAuth = tls.RequireAndVerifyClientCert
	return []grpc.ServerOption{grpc.Creds(credentials.NewTLS(conf)), grpc.UnaryInterceptor(authorize(role)), grpc.StreamInterceptor(func(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		if err := checkRole(stream.Context(), role); err != nil {
			return err
		}
		return handler(srv, stream)
	})}, nil
}

func authorize(role string) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		if err := checkRole(ctx, role); err != nil {
			return nil, err
		}
		return handler(ctx, req)
	}
}
func checkRole(ctx context.Context, role string) error {
	p, ok := peer.FromContext(ctx)
	if !ok {
		return status.Error(codes.Unauthenticated, "authenticated RPC identity required")
	}
	identity, ok := p.AuthInfo.(credentials.TLSInfo)
	if !ok || len(identity.State.VerifiedChains) == 0 || len(identity.State.PeerCertificates) == 0 {
		return status.Error(codes.Unauthenticated, "verified client certificate required")
	}
	for _, uri := range identity.State.PeerCertificates[0].URIs {
		if uri.String() == "spiffe://goim/"+role {
			return nil
		}
	}
	return status.Error(codes.PermissionDenied, "RPC caller role forbidden")
}
