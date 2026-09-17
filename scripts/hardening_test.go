package main

import (
	"os/exec"
	"strings"
	"testing"
)

func TestLoadRunIDsDoNotReuseDeduplicationKeys(t *testing.T) {
	seen := map[string]bool{}
	for range 100 {
		id := newRunID()
		if id == "" || seen[id] {
			t.Fatalf("reused run ID %q", id)
		}
		seen[id] = true
	}
}

// The child process provides a Docker function stub; these tests never invoke
// a Docker executable or contact any daemon.
func TestFaultScriptRestoresKafkaOnProducerFailure(t *testing.T) {
	output, err := runFaultScript(t, `$env:GOIM_FAULT_SEND_COMMAND = 'throw "producer failed"'`)
	if err == nil {
		t.Fatalf("failed producer reported success: %s", output)
	}
	if !strings.Contains(output, "MOCK pause kafka") || !strings.Contains(output, "MOCK unpause kafka") {
		t.Fatalf("Kafka was not restored: %s", output)
	}
	if strings.Contains(output, "ASSERT_EXECUTED") {
		t.Fatalf("assertion ran after failed production: %s", output)
	}
}

func TestFaultScriptRequiresMessageProduction(t *testing.T) {
	output, err := runFaultScript(t, `$env:GOIM_FAULT_SEND_COMMAND = ''`)
	if err == nil {
		t.Fatalf("missing producer reported success: %s", output)
	}
	if strings.Contains(output, "MOCK") {
		t.Fatalf("faults started before validating producer: %s", output)
	}
}

func runFaultScript(t *testing.T, producer string) (string, error) {
	t.Helper()
	shell, err := exec.LookPath("powershell")
	if err != nil {
		shell, err = exec.LookPath("pwsh")
	}
	if err != nil {
		t.Skip("PowerShell is unavailable")
	}
	command := `$ErrorActionPreference='Stop'; function docker { Write-Output ('MOCK '+(($args | Select-Object -Last 2) -join ' ')); $global:LASTEXITCODE=0 }; $env:GOIM_ALLOW_FAULT_TEST='1'; $env:GOIM_FAULT_ASSERT_COMMAND='Write-Output ASSERT_EXECUTED'; ` + producer + `; & ./fault-test.ps1 -PresenceTtlSeconds 0 -ComposeFile ../deploy/docker-compose.yml`
	output, err := exec.Command(shell, "-NoProfile", "-Command", command).CombinedOutput()
	return string(output), err
}
