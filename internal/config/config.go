package config

import (
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// Config contains the shared service configuration.
type Config struct {
	HTTPAddr string `yaml:"http_addr"`
	Gateway  struct {
		GRPCAddr      string `yaml:"grpc_addr"`
		AdvertiseAddr string `yaml:"advertise_addr"`
	} `yaml:"gateway"`
	Message struct {
		GRPCAddr string `yaml:"grpc_addr"`
	} `yaml:"message"`
}

// Load reads and validates configuration from path.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config: %w", err)
	}

	var c Config
	if err := yaml.Unmarshal(data, &c); err != nil {
		return Config{}, fmt.Errorf("parse config: %w", err)
	}
	if strings.TrimSpace(c.Gateway.GRPCAddr) == "" {
		return Config{}, fmt.Errorf("gateway.grpc_addr is required")
	}
	if strings.TrimSpace(c.Gateway.AdvertiseAddr) == "" {
		return Config{}, fmt.Errorf("gateway.advertise_addr is required")
	}
	if strings.TrimSpace(c.Message.GRPCAddr) == "" {
		return Config{}, fmt.Errorf("message.grpc_addr is required")
	}
	if strings.TrimSpace(c.HTTPAddr) == "" {
		return Config{}, fmt.Errorf("http_addr is required")
	}
	return c, nil
}
