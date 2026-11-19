# ilots-manager: one self-contained binary.

BIN := bin/ilots-manager
PKG := ./cmd/server

# Strip the symbol table and DWARF. Panics keep line numbers.
LDFLAGS := -s -w

# Archipelago 0.6.8 refuses Python 3.14 and later.
AP_PYTHON := 3.13
AP_DIR := third_party/archipelago
AP_VENV := third_party/.venv

.PHONY: generate build run dev test lint clean archipelago

## generate: templ -> *_templ.go (gitignored, so a fresh checkout needs it before any go command)
generate:
	go tool templ generate

## build: compile the Go binary
build: generate
	CGO_ENABLED=0 go build -ldflags="$(LDFLAGS)" -o $(BIN) $(PKG)

## run: build and run the binary
run: build
	./$(BIN)

## dev: run the server under air, rebuilt and restarted on every change
dev:
	go tool air

## test: run the Go test suite
test: generate
	go test ./...

## lint: golangci-lint, gofmt included
lint: generate
	golangci-lint run

## archipelago: check out the pinned Archipelago and install its requirements in $(AP_VENV).
## One resolution over every requirements file, so the core pins hold; ModuleUpdate.py
## installs file by file and can leave a world's dependency above a core pin. The last line
## is the check MultiServer runs at startup: it prompts on stdin, so it must pass here first.
archipelago:
	git submodule update --init --depth 1 $(AP_DIR)
	test -x $(AP_VENV)/bin/python || uv venv --python $(AP_PYTHON) $(AP_VENV)
	uv pip install --python $(AP_VENV)/bin/python pip -r $(AP_DIR)/requirements.txt $(addprefix -r ,$(wildcard $(AP_DIR)/worlds/*/requirements.txt))
	cd $(AP_DIR) && ../.venv/bin/python -W ignore -c 'import ModuleUpdate; ModuleUpdate.update()' </dev/null

## clean: remove build artifacts
clean:
	rm -rf bin tmp
