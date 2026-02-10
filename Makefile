.PHONY: run fmt test

run:
	go run ./cmd/server

fmt:
	gofmt -w $(shell find cmd internal -name '*.go')

test:
	go test ./...
