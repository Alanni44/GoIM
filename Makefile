.PHONY: test test-race vet fmt compose-up proto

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

proto:
	go run github.com/bufbuild/buf/cmd/buf@$(BUF_VERSION) generate
