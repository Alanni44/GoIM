.PHONY: test test-race vet fmt compose-up proto

PROTOC ?= protoc
PROTOC_INCLUDE ?= D:/protoc/include
PROTO_TOOL_DIR := .tools
PROTOC_GEN_GO := $(PROTO_TOOL_DIR)/protoc-gen-go.exe
PROTOC_GEN_GO_GRPC := $(PROTO_TOOL_DIR)/protoc-gen-go-grpc.exe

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
	mkdir -p $(PROTO_TOOL_DIR)
	GOBIN=$(CURDIR)/$(PROTO_TOOL_DIR) GOTOOLCHAIN=local go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.9
	GOBIN=$(CURDIR)/$(PROTO_TOOL_DIR) GOTOOLCHAIN=local go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.5.1
	$(PROTOC) -I api/proto -I $(PROTOC_INCLUDE) --plugin=protoc-gen-go=$(PROTOC_GEN_GO) --plugin=protoc-gen-go-grpc=$(PROTOC_GEN_GO_GRPC) --go_out=paths=source_relative:api/proto --go-grpc_out=paths=source_relative:api/proto api/proto/im/v1/message.proto
