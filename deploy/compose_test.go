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
