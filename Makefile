# ilots-manager: one self-contained binary.

BIN := bin/ilots-manager
PKG := ./cmd/server

# Strip the symbol table and DWARF. Panics keep line numbers.
LDFLAGS := -s -w

# Archipelago 0.6.8 refuses Python 3.14 and later.
AP_PYTHON := 3.13
AP_DIR := third_party/archipelago
AP_VENV := third_party/.venv

.PHONY: build run dev test lint clean archipelago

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

## archipelago: check out the pinned Archipelago and install its requirements in $(AP_VENV).
## pip is needed because Archipelago's ModuleUpdate shells out to it.
archipelago:
	git submodule update --init --depth 1 $(AP_DIR)
	test -x $(AP_VENV)/bin/python || uv venv --python $(AP_PYTHON) $(AP_VENV)
	uv pip install --python $(AP_VENV)/bin/python pip
	cd $(AP_DIR) && ../.venv/bin/python ModuleUpdate.py --yes </dev/null

## clean: remove build artifacts
clean:
	rm -rf bin tmp
