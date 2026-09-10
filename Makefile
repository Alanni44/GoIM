.PHONY: test test-race vet fmt compose-up test-integration load fault-test proto

BUF_VERSION := v1.57.2

test:
	go test ./...

test-race:
	go test -race ./...

vet:
	go vet ./...

fmt:
	go fmt ./...

compose-up:
	docker compose -f deploy/docker-compose.yml up --build

test-integration:
	go test -tags=integration ./integration

load:
	go run ./scripts/load.go $(ARGS)

fault-test:
	pwsh -NoProfile -File scripts/fault-test.ps1

proto:
	go run github.com/bufbuild/buf/cmd/buf@$(BUF_VERSION) generate
