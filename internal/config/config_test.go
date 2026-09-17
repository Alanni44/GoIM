package config

import (
	"strings"
	"testing"
)

func TestLoadRejectsMissingRequiredAddress(t *testing.T) {
	_, err := Load("testdata/missing-gateway-address.yaml")
	if err == nil || !strings.Contains(err.Error(), "gateway.grpc_addr") {
		t.Fatalf("Load() error = %v, want gateway.grpc_addr validation error", err)
	}
}

func TestLoadRejectsMissingMessageGRPCAddress(t *testing.T) {
	_, err := Load("testdata/missing-message-address.yaml")
	if err == nil || !strings.Contains(err.Error(), "message.grpc_addr") {
		t.Fatalf("Load() error = %v, want message.grpc_addr validation error", err)
	}
}

func TestLoadRejectsMissingGatewayAdvertiseAddress(t *testing.T) {
	_, err := Load("testdata/missing-gateway-advertise-address.yaml")
	if err == nil || !strings.Contains(err.Error(), "gateway.advertise_addr") {
		t.Fatalf("Load() error = %v, want gateway.advertise_addr validation error", err)
	}
}
