# ilots-manager: one self-contained binary.

BIN := bin/ilots-manager
PKG := ./cmd/server

# Strip the symbol table and DWARF. Panics keep line numbers.
LDFLAGS := -s -w

# Archipelago 0.6.8 refuses Python 3.14 and later.
AP_PYTHON := 3.13
AP_DIR := third_party/archipelago
AP_VENV := third_party/.venv

# make dev keeps its database, rooms and demo seed here, apart from make run's data/.
DEV_DIR := .dev
DEV_USER := dev
DEV_PASSWORD := dev
DEV_URL ?= http://127.0.0.1:8080
DEV_SEED := $(DEV_DIR)/seed.zip

.PHONY: generate build modules run dev dev-room test lint clean archipelago

## generate: templ -> *_templ.go (gitignored, so a fresh checkout needs it before any go command)
generate:
	go tool templ generate

## build: compile the Go binary
build: generate
	CGO_ENABLED=0 go build -ldflags="$(LDFLAGS)" -o $(BIN) $(PKG)

## modules: each modules/<name>/ Go module -> modules/<name>.wasm, which the server loads at startup;
## modules/sdk is the library they share, not a module
modules: generate
	for dir in modules/*/; do \
		[ "$$dir" = modules/sdk/ ] && continue; \
		(cd $$dir && GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o ../$$(basename $$dir).wasm .) || exit 1; \
	done

## run: build and run the binary
run: build modules
	./$(BIN)

## dev: run the server under air, rebuilt and restarted on every change (css included).
## Settings in tools/dev/ilots.yaml (data in .dev/data, localhost only), admin account dev/dev
## created on first run; any ILOTS_* you export wins.
dev: export ILOTS_CONFIG ?= tools/dev/ilots.yaml
dev: generate modules
	printf '%s\n' $(DEV_PASSWORD) | go run $(PKG) user add --admin --exist-ok $(DEV_USER)
	go tool air

## dev-room: upload a demo room (4 players, no ROM needed) to the running make dev.
## Set DEV_URL if the server is not on 127.0.0.1:8080.
dev-room: $(DEV_SEED)
	curl -fsS -c $(DEV_DIR)/cookies --form-string username=$(DEV_USER) --form-string password=$(DEV_PASSWORD) \
		-o /dev/null $(DEV_URL)/login
	curl -fsS -b $(DEV_DIR)/cookies --form-string "name=Demo room" -F seed=@$(DEV_SEED) \
		-o /dev/null -w 'Room: %{redirect_url}\n' $(DEV_URL)/rooms
	rm -f $(DEV_DIR)/cookies

# A fixed seed number, so every checkout gets the same multiworld.
$(DEV_SEED): $(wildcard tools/dev/players/*.yaml)
	rm -rf $(DEV_DIR)/gen && mkdir -p $(DEV_DIR)/gen
	cd $(AP_DIR) && ../.venv/bin/python -W ignore Generate.py --seed 1 \
		--player_files_path $(CURDIR)/tools/dev/players --outputpath $(CURDIR)/$(DEV_DIR)/gen </dev/null
	mv $(DEV_DIR)/gen/AP_*.zip $@
	rm -rf $(DEV_DIR)/gen

## test: run the Go test suite
test: generate
	go test ./...

## lint: golangci-lint, gofmt included
lint: generate
	golangci-lint run
	for dir in modules/*/; do (cd $$dir && GOOS=wasip1 GOARCH=wasm golangci-lint run) || exit 1; done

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
	rm -rf bin tmp modules/*.wasm
