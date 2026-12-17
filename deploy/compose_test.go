package deploy

import (
	"gopkg.in/yaml.v3"
	"os"
	"strings"
	"testing"
)

func TestIntegrationComposePortsAndKafkaListeners(t *testing.T) {
	data, err := os.ReadFile("docker-compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Services map[string]struct {
			Ports       []string
			Environment map[string]string
		}
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	ports := map[string]string{}
	for service, entry := range cfg.Services {
		for _, port := range entry.Ports {
			host := strings.Split(port, ":")[0]
			if previous := ports[host]; previous != "" {
				t.Errorf("host port %s shared by %s and %s", host, previous, service)
			}
			ports[host] = service
		}
	}
	advertised := cfg.Services["kafka"].Environment["KAFKA_ADVERTISED_LISTENERS"]
	for _, service := range []string{"push", "outbox"} {
		broker := cfg.Services[service].Environment["GOIM_KAFKA_BROKERS"]
		if !strings.Contains(advertised, "INTERNAL://"+broker) {
			t.Errorf("%s bootstrap %q missing internal advertisement %q", service, broker, advertised)
		}
	}
}

func TestRPCTransportIsPrivateAndConfigured(t *testing.T) {
	data, err := os.ReadFile("docker-compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Services map[string]struct {
			Ports       []string
			Environment map[string]string
			Volumes     []string
		}
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"message", "gateway-1", "gateway-2", "push"} {
		svc := cfg.Services[name]
		for _, variable := range []string{"GOIM_RPC_CA_FILE", "GOIM_RPC_CERT_FILE", "GOIM_RPC_KEY_FILE"} {
			if svc.Environment[variable] == "" {
				t.Errorf("%s missing %s", name, variable)
			}
		}
		for _, port := range svc.Ports {
			parts := strings.Split(port, ":")
			target := parts[len(parts)-1]
			if target == "9090" || target == "9091" {
				t.Errorf("%s exposes internal RPC %s", name, port)
			}
		}
		if !strings.Contains(strings.Join(svc.Volumes, " "), "GOIM_RPC_CERT_DIR") {
			t.Errorf("%s missing RPC certificate mount", name)
		}
	}
}
