.PHONY: test test-race vet fmt compose-up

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
