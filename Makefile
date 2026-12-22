OUTPUT_BINARY_PATH := bin/ethgate
COMMAND := ./cmd/ethgate

.PHONY: build run test test-race lint clean

build:
	go build -o $(OUTPUT_BINARY_PATH) $(COMMAND)

run:
	go run $(COMMAND)

test:
	go test ./...

test-race:
	go test -race -cover ./...

lint:
	golangci-lint run

clean:
	rm -rf bin/