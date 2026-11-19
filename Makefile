# ilots-manager: one self-contained binary.

BIN := bin/ilots-manager
PKG := ./cmd/server

# Strip the symbol table and DWARF. Panics keep line numbers.
LDFLAGS := -s -w

.PHONY: build run dev test lint clean

## build: compile the Go binary
build:
	CGO_ENABLED=0 go build -ldflags="$(LDFLAGS)" -o $(BIN) $(PKG)

## run: build and run the binary
run: build
	./$(BIN)

## dev: run the server under air, rebuilt and restarted on every change
dev:
	go tool air

## test: run the Go test suite
test:
	go test ./...

## lint: golangci-lint, gofmt included
lint:
	golangci-lint run

## clean: remove build artifacts
clean:
	rm -rf bin tmp
