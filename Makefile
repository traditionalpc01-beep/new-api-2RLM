.PHONY: test build vet

test:
	go test ./...

vet:
	go vet ./...

build:
	go build -trimpath -o build/request-audit ./cmd/server
