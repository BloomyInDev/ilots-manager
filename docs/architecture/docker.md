# Docker

One image holds the Go binary, the WASM modules, the pinned Archipelago and its venv. The server
spawns one `MultiServer.py` per room inside the container, as it does on a host. Start from
[example.compose.yaml](../../example.compose.yaml).

```
git submodule update --init third_party/archipelago
docker build -t ilots-manager .
```

CI (`.github/workflows/image.yml`) builds it on every pull request and pushes
`ghcr.io/bloomyindev/ilots-manager` from master (`edge`, `sha-<short>`) and from `v*` tags
(`1.2.3`, `1.2`), for amd64 and arm64. Each builds on a native runner, since kivy compiles from
source and QEMU would take hours; a last job tags both digests as one multi-platform image.

## Image

- Alpine, three stages: Go (binary, templ, modules; on Debian, TinyGo's arm64 binary needs glibc), Python (venv, `_speedups` compiled), runtime.
- The venv installs every Archipelago requirements file, as `make archipelago` does, and the build
  runs the `ModuleUpdate` check, so a submodule bump that adds a dependency fails the build
  instead of a room start. Kivy builds from source (no musl wheels); MultiServer never imports it.
- `SKIP_REQUIREMENTS_UPDATE=1` skips that check at each room start; the build already ran it.
- `/opt/archipelago` belongs to the `ilots` user: Archipelago writes `host.yaml` and logs next to
  itself, and its fallback to the home directory fails in the image.
- tini is PID 1 and reaps whatever a room leaves behind.
- The `paths.*` settings point inside the image through `ILOTS_PATHS_*`. All state is in `/data`.

## Running it

- `stop_grace_period` must be above the 15s rooms get to save on shutdown.
- Entry points: `port_pool` and `domain` work on a bridge network. Publish each pool port and keep
  pools small, since Docker sets up forwarding for each published port. A `domain` entry point
  must listen on `0.0.0.0` inside the container. `ip_pool` binds host addresses, so it needs
  `network_mode: host`.
- Without an `entrypoints:` key the default pool is 100 ports: set a smaller one.
