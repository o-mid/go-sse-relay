.PHONY: run test race vet lint fmt build demo

build:
	mkdir -p bin
	go build -mod=vendor -o bin/relay ./cmd/relay

run:
	go run -mod=vendor ./cmd/relay

test:
	go test -mod=vendor ./... -count=1

race:
	go test -mod=vendor -race ./... -count=1

vet:
	go vet -mod=vendor ./...

lint:
	go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./cmd/... ./internal/...

fmt:
	gofmt -w cmd internal

demo:
	./scripts/demo.sh
