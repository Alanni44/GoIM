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
