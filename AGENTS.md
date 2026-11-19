# ilots-manager

The detail lives in `docs/architecture/`; this file holds what is true everywhere plus,
for each area, the rule that breaks silently if forgotten. **Read the linked file before
working in that area.**

## Project

A self-hosted Archipelago server replacing WebHost, for a group of friends. One Go binary,
server-rendered with templ, SQLite storage. Users own rooms; each room is an uploaded,
already generated multiworld run by its own upstream `MultiServer.py`. Players are
anonymous: a room link plus one password, the same for the page and the game. WASM
modules (deathlink counter first) are fed by an event log an observer client records.
Design, data model and milestones: [overview.md](docs/architecture/overview.md).

## Settled, don't re-propose

- Go + templ, server-rendered. No Vue or SPA.
- Upstream `MultiServer.py` runs unmodified, one process per room. Never fork Archipelago.
- Python only in `tools/ap-export`. The backend never imports or embeds Python.
- No generation: rooms come from uploaded, already generated files.
- Modules are trusted WASM. No HTML sanitizer, no CSP on module output.
- One password per room, for both the page and the game.

Changing one means updating the decision table in `overview.md` in the same commit.

## Comments

**Write few comments. Default to none.** The test: would removing it let a competent Go
reader make a wrong change? If they would just have to read the code, delete it.

- Target one line, five is the hard stop. Past five it belongs in `docs/architecture/`.
- An unexported identifier gets a doc comment only for a non-obvious *why*.
- Never restate the code, tour a struct's fields, or argue against alternatives nobody
  proposed. If a comment is needed to follow *what* the code does, rename or split instead.

## Commands

```
make build    # CGO_ENABLED=0 go build -> bin/ilots-manager
make run      # build + run
make dev      # go tool air: rebuild and restart on change
make test     # go test ./...
make lint     # golangci-lint run, gofmt included
```

CLI subcommands on the binary itself, `serve` being the default:
```
config print   # every ILOTS_* variable and what it resolved to
```
One action per file in `cmd/server/`.

### A new `ILOTS_*` variable

`internal/config/config.go` reads it through the loader, so `config print` lists it.
Read it nowhere else.

## Conventions

- Commits: Conventional Commits with a scope, `type(scope): subject`.
- No `Co-Authored-By` trailer (or any other AI attribution line) in commit messages.
