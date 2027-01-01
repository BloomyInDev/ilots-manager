# Overview

A self-hosted Archipelago server for a group of friends. It replaces WebHost instead of
forking it: users own named rooms, players join with a link and a password, a better
tracker, and WASM modules on top (deathlink counter first).

## Decisions

| Topic | Decision |
|---|---|
| Backend | Go, server-rendered with templ. No SPA, no frontend build. |
| Game server | Upstream `MultiServer.py`, one process per room, unmodified. |
| Generation | Not handled. Owners upload an already generated `.zip` or `.archipelago`. |
| Archipelago files | Read by `tools/ap-export`, a Python CLI printing JSON. Python stays out of the backend. |
| Users | `auth.type` picks one login source: `local` (accounts made with the `user` CLI) or `oidc` (any OpenID Connect provider, Authelia here), never both. Users own rooms; admins see every room. |
| Players | Anonymous. Room link plus one password, the same for the page and the game. A visitor may mark the slots they play ("That's me", several allowed), kept in a cookie: their word only, nothing is gated on it. |
| Modules | WASM, trusted: whoever installs a module owns the consequences. No sanitizer, no CSP. |
| Module HTML | Module routes return raw HTML, rendered inside a wrapper box in the room layout. |
| Game traffic | MultiServer listens on `127.0.0.1` only. A built-in proxy relays each player's websocket from the configured entry points (hostname, port pool, IP pool). |

## Architecture

```
browser ──HTTP──> ilots-manager (Go)
                    ├─ web: templ pages, auth, room password sessions
                    ├─ store: SQLite
                    ├─ runner: starts/stops one MultiServer.py per room
                    ├─ observer: one websocket client per running room ──> event log
                    ├─ modules: WASM, fed from the event log
                    ├─ webclient: one TextOnly connection per open text client tab
                    └─ proxy: entry points ──> the room's 127.0.0.1 port; deathlinks ──> event log
game clients ──ws──> proxy ──ws──> MultiServer.py (one per room, private port)
```

### Runner

Starts a room with:

```
python MultiServer.py data/rooms/<id>/seed.zip --host 127.0.0.1 --port <free port> \
  --password <room password> --server_password <generated admin password> \
  --auto_shutdown <seconds>
```

Two upstream behaviors (0.6.8) shape this:

- `--savefile` is parsed and ignored: the save is always `<seed>.apsave` next to the seed.
  Hence one folder per room.
- Once a save exists, its `password` and `server_password` override the flags. So `/option password`
  is typed on the console when a manager changes the password and again on each wake, which waits for
  MultiServer to confirm it: the database's password always wins, even one changed while asleep.
  `/option` reads `none`, `null`, `""` and `''` as no password, so the manage page refuses those.

- The private port is new on each start and nobody outside sees it: players use entry points.
- `--auto_shutdown` makes MultiServer exit after that long without activity. The runner
  sees the exit and marks the room sleeping. Opening the room page does not wake it: anyone
  who may enter presses Start room (`POST /rooms/{id}/wake`), which starts it in the background.
- A site admin gets Stop room (`POST /rooms/{id}/stop`) while nobody is connected; the next connection
  wakes the room as usual. "Connected" is the connections the proxy relays plus the open web client
  tabs, not the observer's presence, which misses whoever joined while it was away.
- Progress lives in the `.apsave`, so sleep and restarts lose nothing.
- The runner keeps MultiServer's stdin open: that is its console, so the owner console writes
  server commands there directly and shows the end of `server.log`. Python runs with `-u`:
  command results are `print()`ed, and a piped stdout would buffer them.
- One Archipelago version, the `third_party/archipelago` submodule pinned to a release tag, serves
  both `MultiServer.py` and `ap-export`. An upload whose `minimum_versions.server` is newer than the
  submodule is refused with both versions named, before MultiServer would refuse to start on it.

### Observer

Connects to its room like a tracker client:

```json
{"cmd": "Connect", "name": "<any slot name>", "game": null, "password": "<room password>",
 "tags": ["Tracker"], "items_handling": 0, "uuid": "ilots-manager",
 "version": {...}, "slot_data": false}
```

- `Tracker` allows an empty `game`. No `DeathLink` tag: the observer sits on a player's slot, so
  once a module keeps deaths inside groups it would only see its own group's. The proxy records
  deathlinks instead (Entry points).
- `PrintJSON` is broadcast to the whole team, so one observer sees every `ItemSend`, `Hint`,
  `Join`, `Part`, `Chat`, `Goal`, `Release`, `Collect`.
- Every packet of interest is appended to the event log as-is (type, timestamp, JSON).
- Limit: events that happen while the observer is down are lost. The save file restores
  the *state* (checks, received items, hints), not the history.
- Side effect: players see "<slot> is tracking" in chat when it joins.
- The server logs three events of its own, shaped like a `PrintJSON` with one text part:
  `RoomWake` once a started room accepts connections, `RoomSleep` when a room that did stops,
  and `ObserverGap` when the observer gets back into its room after losing it, with `from` and
  `to` (Unix ms) bounding what went unrecorded.
- Presence stays in memory (who is online from `Join`/`Part`, goal from `SetNotify` on
  `_read_client_status_*`) and feeds the room page's dots. Goals and releases are also saved on
  `slots`, so a sleeping room still shows them. A release made while the observer is out is lost:
  the save has no flag for it.
- A room is tagged "ended" once every player slot has a goal or a release. That is computed from
  `slots` on each read, not stored, and only a label: an ended room still wakes.
- The room page follows `/rooms/{id}/live`, a server-sent event stream: `feed` events carry new
  activity lines (their `id` is the last event's, so a reconnect resumes), `status` events who is
  online and the room's state (asleep, starting, running) with its connect box rendered. `internal/services/live` wakes each stream when its room
  logs an event, someone's presence changes, or the room starts or stops.
- A `tiles` event lists the modules whose box changed, without its HTML, since a panel is rendered
  per viewer: the page fetches it from `/rooms/{id}/panels/{module}`, at most every 3 s per box. A
  `kv_set` is what marks a box changed, except during a replay or from `panel` itself; so is the end
  of the replay. Nothing is resent: the page fetches every box each time the stream opens. A panel
  that shows only `room_state` would not refresh by itself.
- A `module` event is `{module, data}`, a message a module sent its box (Modules, `send`).
- The page's cards are Players, Activity, then one per enabled module with a panel, whose header links
  to the module's page when it has routes: a panel needs no link of its own. A manager reorders
  or hides them per room on the manage page (`internal/services/cards`). Hiding is display only: the
  module keeps running, its routes stay open, and `/live` still carries the feed.
- Logged: every `PrintJSON` under its `type` (`Text` when untyped), except `Tutorial`,
  `CommandResult` and `AdminCommandResult`, which only answer us, and our own `Join`.
  `internal/services/feed` turns the ids into names for the
  room page's activity feed.

### Modules (WASM)

Host: Extism (built on wazero, pure Go, plugin kits for Rust, Go, JS, AssemblyScript...),
in `internal/services/modules`. Every `*.wasm` in `paths.modules` (default `modules/`) is loaded
at startup; the file name is the module's id. The owner turns modules on per room; those in
`modules.enabled_by_default` start on in new rooms. `modules.settings.<id>` reaches the module as
Extism config (`pdk.GetConfig`), and `modules.timeout` bounds each call.

Compiling the modules to native code is most of a start (5 s for six), so wazero keeps the result in
`paths.data`'s `cache/modules`, found again by the module's content, the wazero version and the CPU.
Nothing prunes it (about 9 MB per changed module); deleting it only costs a slower start. When the
cache fails, the module is compiled without it. The server runs the code in that folder as is, so only
its own user may write there.

Our own modules are Go, one Go module each under `modules/<name>/`, built by `make modules` with
TinyGo (`-target=wasip1 -buildmode=c-shared`, exports marked `//go:wasmexport`), pinned in the Makefile
and the Dockerfile: plain Go's modules are five times larger, two to three times slower per call.
They import `modules/sdk` (through a `replace ../sdk`), which owns the exports below and wraps the host
functions. A module's `init` calls `sdk.Define`, then registers a handler per thing it does (`On`,
`OnCommand`, `OnTick`, `OnBounce`, `Panel`, `Page`, `JSON`, `ManagerPost`); the manifest is built from
those. `init` and not `main`, which never runs in these builds. `sdk.Store` keeps its state: read at
most once per call, saved once when the call succeeds. `modules/deathlink` is the one to copy.
Modules render their HTML with templ, at the root `go.mod`'s version: generator and runtime must match.

ABI v1, JSON in, JSON out:

| Export | Input | Output |
|---|---|---|
| `manifest` | none | `{name, version, events: [types], panel: bool, routes: bool, tick: seconds, bounce_tags: [tags], bounce_failure, commands: [{name, args, help}], scripts: [files]}` |
| `on_events` | `{room, replay}`, the events coming from `next_event` | `[actions]`; required when the manifest's `events` is not empty |
| `on_tick` | `{room, now}` | `[actions]` |
| `panel` | `{room, viewer}` | HTML for the box on the room page |
| `handle_route` | `{method, path, query, form, room, viewer}` | `{status, html}`, or `{status, content_type, body}` sent without the page around it |
| `transform_bounce` | `{room, slot, bounce}` | `{bounce}` or `{drop: true}` |
| `on_command` | `{room, slot, command, args, now}` | `[actions]` |
| `assets` | none | `{path: content in base64}`; optional |

- Routes live under `/rooms/{id}/m/{module}/...`. The host checks the room password session
  before calling the module.
- `room` is `{id, name, base, slots: [{slot, name, game, type}]}`, `base` being the module's route
  prefix in that room. `ts` is Unix milliseconds; `payload` is the packet as the observer (or, for a
  `DeathLink`, the proxy) logged it.
- For `panel` and `handle_route` only, a slot also has `locations`, how many its world holds (absent
  when unknown, and for an item-link group). The count comes from the tracker, whose lock a save can
  hold for seconds: a bounce can't wait for it.
- `viewer` is `{manager, slots}`: `manager` is true for the room's owner and admins, so a module
  can show them a settings form; `slots` are the ones the visitor marked as theirs on the room
  page, which anyone can claim. Anyone with the room password can still post to a module route: a module checks
  `manager` itself before acting on such a form.
- An event is `{id, ts, type, payload, text, parts}`: `text` is the line a text client would print, and
  `parts` that line in runs of `{text, class, slot}` with ids already resolved, where `class` is
  `player`, `item` (plus `progression`, `useful` or `trap`), `location` or `entrance`, and `slot` the
  player named or whose world holds the item or location.
- Host functions (namespace `extism:host/user`): `kv_get(key) -> value` (0 when unset) and
  `kv_set(key, value)`, scoped to module and room; `room_state() -> {running, players: [{slot,
  online, goal}]}`, the room as it is now, even while a replay feeds old events; `send(json)`, a
  message to the module's box on every page open on the room; `next_event() -> event`, during
  `on_events` only, the next event, oldest first, 0 after the last. Logging is Extism's own `log`.
- `assets` is called once, at load: the host keeps the files in memory, gzipped too, and serves them
  at `/modules/{module}/{hash}/{path}`, cached for good since the hash is the content's. Anyone can
  fetch them, with no room password: code only. Our modules embed an `assets/` directory.
- `scripts` names the assets loaded, in order, by the room page and the module's own pages. A module
  with one owns its box: `kv_set` no longer refreshes it. Where a `tiles` event would have, when the
  stream opens or a replay ends, its `.module-panel` gets a `module:stale` DOM event. A `<script>` in a
  panel's HTML may never run, so a script defines a custom element, which starts however it is inserted.
- A `send` reaches the box as a `module:message` DOM event on its `.module-panel`, `detail` being the
  JSON. Everyone in the room gets the same one, so it never holds anything private to a viewer. It is
  dropped during a replay and from `panel`. A page that falls 256 messages behind loses them and gets
  a `tiles` event instead.
- Actions v1: `{"type": "say", "text": ...}`, a `[Server]:` chat line in the room. A leading `/`
  is stripped, so a module can never run a console command. `{"type": "reply", "text": ...}`, from
  `on_command` only, is a `PrintJSON` (`CommandResult`) to the connection that typed the command.
  Webhooks come when a module needs them.
- `on_tick` runs every `tick` seconds (5 at least) in each awake room that enabled the module, never
  in a sleeping one. `now` is Unix milliseconds. Modules have no wall clock (`time.Now()` is not
  the real time): event `ts` and the `now` of `on_tick` and `on_command` are the only times they get.
- Each call runs in a fresh instance (2 to 5 ms for a small one), so state lives in the kv only.
  Calls to one module are serialized and time out after 5 s.
- `transform_bounce` reshapes a `Bounce` a player sends before MultiServer delivers it, for
  instance by adding `slots` and `"operator": "and"` to keep a DeathLink inside a group. The proxy
  calls it for each bounce carrying one of the module's `bounce_tags`, with `slot` the sender as
  the server authenticated it. Every module the room enabled that claims a tag runs, in id order,
  each on the previous one's output; a `drop` stops the chain. `cmd` always stays `Bounce`.
- `modules/dlgroups` is the first user: the owner names a group per player on its page, and a
  death only reaches the players in the sender's group (players with none form one group).
  It declares `closed`: on a failure, a death is lost rather than sent outside its group.
- The player's packets wait for the chain, so each call has its own `modules.bounce_timeout`
  (250 ms), waiting for the module included. On an error or a timeout the module's policy applies:
  `open` hands the bounce on unchanged, `closed` drops it. The manifest's `bounce_failure` sets it,
  `modules.bounce_failure.<id>` overrides it, and `open` is the default.
- `modules/deathlink` answers `!deaths` with each player's total, to the sender only.
- `modules/traps` counts the traps each slot sends and receives: an `ItemSend` whose `item.flags`
  has bit 4 set, stored per `item.player`, `receiving` slot and the name of the event's item part. A
  trap found in its own world counts as received, not sent. `!traps` answers the totals to the
  sender only, without the item-link groups.
- `modules/checks` charts each player's cumulative checks (one `ItemSend` from their world), as a
  share of their own locations or as a count, with the busiest hour below. Its x axis only spans what
  was recorded: `RoomWake`, `RoomSleep` and `ObserverGap` cut it into stretches laid end to end, and
  no line crosses a break. A release or collect sends every remaining location at once, so it shows
  as a jump. `!checks` answers each player's total to the sender only, highest first.
- Its `assets/checks.js` draws with Chart.js (vendored next to it), from the module's `/data` route
  once, then from messages: `{n, slot, t}` for a check, `n` being the room's total, so a page that
  gets any but the next one loads `/data` again; `{now}` on a tick; `{reload}` when a session changes.
- `modules/helpers` counts the items players find for each other (`ItemSend`), as a grid on its own
  page; the box on the room page has the top three. Traps are counted apart, on
  the same page with `?show=traps`. Items found for oneself don't count. After a `Release` every send
  from that world is part of it, and after a `Collect` every send to that slot: those are
  kept apart, left out of the box and counted on the page only with `?bulk=1`, its checkbox. An item
  link only ever receives, so it is a column, and one send to it counts once, since modules don't
  know its members.
- `modules/commands` has no panel, only commands, answered to the sender alone: `!left` (players
  without their goal, from `room_state`), `!goals`, `!last <player>` and `!session`. A `<player>` is
  a slot name in any case, never an item-link group. A goal's time counts what `modules/checks`
  draws, the time the room was awake and recorded. `!last` ignores the checks of a release or a
  collect, which the server sends for the player.
- Chat commands: a player types `!name args`. A module declares each command it answers in its
  manifest (`args` is the hint `!help` shows); `on_command` gets the name lowercase and without the
  `!`, `args` the rest of the line trimmed, and `slot` the sender. The proxy takes such a `Say` out of
  what MultiServer receives, so nobody sees it in chat and MultiServer never answers "command not
  found"; every other `Say` passes untouched. Names match without regard to case.
- A module may not declare one of MultiServer's own `!` commands: it fails to load. `serve` reads
  them at startup with `ap-export commands` (the Archipelago the rooms run, so an upgrade needs no
  code change) and refuses to start if that fails. Enabling a module whose command another enabled
  module of the room declares is refused (409); among `enabled_by_default`, the later one stays off.
- `!help` is the host's, never MultiServer's: it answers privately with the commands of the room's
  modules, then MultiServer's own from that same list, worded by `upstreamWording` in
  `internal/services/modules/commands.go` or else by the first line of their docstring. Forwarding it
  would have meant parsing MultiServer's reply to splice ours in, and its `!help` is broadcast to the
  room as chat.
- `/admin/modules`, for admins only, lists the loaded modules with how many rooms enabled each,
  their calls, failures and average call time since startup, and each one's last 20 failures.
- A live event is an `on_events` call with one event. Turning a module on clears its kv for the room,
  then streams it the room's log, only the types it asks for, with `replay: true`; actions returned
  then are dropped. The events are pulled one by one, so nothing limits how many a call takes but time:
  100 ms after the first, the host ends the stream and makes another call, so that the module's
  commands and bounces in other rooms get their turn. The module loads and saves its state once per
  call and not once per event (6000 events in `checks`: 1.4 s, against 103 s one call each).
- The module stays off until the replay ends, and when it fails. Events the room logs meanwhile wait
  for it, for every module of the room, and each reaches the module once: one the replay already read
  is not handed over again live, so a death logged right then is counted but not announced.

### Web client

`/rooms/{id}/client/{slot}` is a text client in the browser, with a hint helper beside it. The
server does the Archipelago side in `internal/services/webclient`; the browser only follows an SSE
stream and posts lines, so no protocol code runs in JS.

- The stream (`.../stream`) opens one session per tab: a direct connection to the room's private
  port as the slot, tags `TextOnly`, empty `game`. It lives as long as the stream. A sleeping room
  shows Start room; once it runs, the stream joins it, and joins again after a drop.
- `items_handling` is 7 like CommonClient's text client: it only means this connection hears about
  items too, so the game client loses nothing.
- Events: `status` (in the room or not, plus the session id the page posts with), `lines` (each
  PrintJSON, rendered like the activity feed), `hints` (the helper, rendered again on each change).
- `.../say` takes `session` and `text`. The room's module commands and `!help` are answered there,
  as the proxy does, and never reach MultiServer; anything else is a `Say`.
- The helper's numbers come live from the connection: `hint_points` (`Connected`, `RoomUpdate`),
  `hint_cost` (`RoomInfo`), the hint list from `_read_hints_<team>_<slot>`
  (`Get` then `SetNotify`). The cost is MultiServer's `get_hint_cost`: `hint_cost`% of the slot's
  locations, at least 1.
- Its lists are the multidata's (`tracker.Catalog`): items placed for the slot, minus the copies
  already received from a location, progression first; and the slot's unchecked locations. A pick
  only fills the input with `!hint <name>` or `!hint_location <name>`: points are spent on Send.
- Opening the client shows "<slot> viewing has joined" in the room, as any text client does.

### Accounts

- `auth.type: local`: `ilots-manager user add [--admin] <name>` on the host; there is no sign-up
  page. `user add` and `user passwd` refuse to run under `oidc`.
- `auth.type: oidc`: code flow with PKCE, state and nonce. A subject seen for the first time gets a new
  account named after `preferred_username` (then the email's local part), with a
  `-2`, `-3`... suffix when taken. It is never matched to an existing account by name or email,
  or the provider's users could take over accounts left from a switch away from `local`.
- Claims come from the ID token, completed by the userinfo endpoint: Authelia leaves profile
  and groups out of the ID token by default.
- Admin under `oidc`: with `auth.oidc.admin_group` set, membership of that group decides at
  every login, and `user admin` refuses OIDC accounts. Leaving the group drops admin at the next
  login; a session already open keeps it until it ends. Unset, `user admin <name>` decides.
- `/profile`, from the menu on the username, shows the account and its sessions. A local account
  changes its password there after typing the current one (a stolen session cookie alone can't
  lock the owner out), which also ends its other sessions; "Log out everywhere else" does that alone.
- `/admin`, for admins only, is read-only: an overview with what needs a look (a full pool, a seed
  newer than the server, a tracker gap in the last 24 h, module failures) and one card per page.
  The pages list every room, each entry point with its leases, the accounts with their last login,
  the newest events of every room, and the versions, uptime and disk use. Changes still go through
  `ilots.yaml`, the environment and the CLI.

### Entry points

`entrypoints:` in `ilots.yaml` lists the ways players reach rooms; several of any type mix freely.
Without the key, one `permanent` port pool serves 38281-38380 as `localhost`.

- Each room picks its entry points, at creation and on its manage page, by their required `label`.
  A room that never chose (made before this, or an entry point added later) follows each entry
  point's `default` (true unless set). A lone entry point is always on, and a room keeps at least one.
- A room takes no lease in a pool it turned off and the proxy refuses it there; turning a pool off
  drops its lease, even a permanent one, and turning it on while the room runs leases one at once.

| Type | Listens on | Player types | Room found by |
|---|---|---|---|
| `domain` | `listen`, one address for every room | `<id>.ap.example.org:<public_port>` | the `{room}` part of the Host header |
| `port_pool` | `listen_ip`, one listener per port | `public_host:<public port>` | the port's lease |
| `ip_pool` | one listener per IP, all on `port` | `<ip>:<port>` | the IP's lease |

- A lease ties a pool slot to a room in the `leases` table. Waking a room leases one slot per
  pool: the one it held last, else a never used one, else the one idle the longest. A full pool
  gives no address in it; the room page says so.
- `lease: wake` (default) hands the slot back when the room sleeps; it stays the room's "last" one,
  so the same address usually comes back. `permanent` keeps it while the room exists.
- A connection to a slot wakes the room that holds it or held it last, so a sleeping room is
  reachable from its old address. A browser opening a game address is sent to the room page.
- A `domain` client reaching a room that isn't ready gets a PrintJSON "starting, connect again"
  and a normal close while the room starts. Pool slots hold the client until the room is up instead:
  a slot can change rooms, so its client must not be told to come back to it.
- `tls: true` on any entry point shows its addresses as `wss://…`, for a proxy in front that
  terminates TLS. Without a scheme the Archipelago client connects with `ws://`, and it falls back
  to `wss://` only on a reply it can't parse, not on the HTTP error a TLS proxy sends to plain HTTP.
  The proxy has to make up for two client habits (Behind a TLS proxy).
- `public_ports` maps pool ports to what a forwarder in front (a VPS) exposes, when they differ.
  The forwarder itself stays out of this app: it forwards the whole pool statically.
- The proxy relays websocket messages, not bytes, compressed on both legs when the client asks.
  Server messages pass untouched; it only notes the slot in `Connected`. A client `Bounce` before
  `Connected` is dropped. After it, a `Bounce` tagged `DeathLink` is logged as `DeathLink`, the
  packet as MultiServer will deliver it (`cmd` `Bounced`) and before any module reshapes it; then
  every bounce goes through `transform_bounce` (Modules). Deaths sent while the observer is
  down are therefore not lost. A `Say` after `Connected` that is a chat command of the room's
  modules, or `!help`, is answered by the proxy and never forwarded (Modules); the module's answer
  runs off the read loop, so the player's other packets don't wait for it.
- Interception only holds because MultiServer listens on `127.0.0.1` on a new port per start: only
  processes on the same host (the container, under Docker) can reach it without the proxy.

- Sessions are random tokens in a cookie; the DB keeps only their SHA-256, for `auth.session_ttl`
  (30 days by default).
- Behind Traefik, list it in `server.trusted_proxies`: the client address is then read from
  `X-Forwarded-For`, right to left, stopping at the first hop that is not a trusted proxy.
- `rooms.max_per_user` caps the rooms an account owns; admins are exempt.
- Rooms made before accounts existed have no owner; the first account created takes them.
- The owner and admins manage a room (manage page, console, modules, delete, spoiler) and
  enter it without its password. To anyone else, its manage routes don't exist (404).

#### Behind a TLS proxy

A `domain` entry point with `public_port: 443` needs two things from the proxy in front, here Traefik
with `https` on 443, `http` on 80 and `ap` on 38281:

- **Close plain connections on 443.** After connecting, the Archipelago client drops `wss://` from the
  address it shows and saves, so the next connection sends plain `ws://` to 443. It retries with
  `wss://` when the connection closes, but gives up on a 404, and follows a redirect without TLS.
- **Route 38281 by hostname, with and without TLS.** Clients use it when given no port, and sites built
  on archipelago.js dial it even for `:443`, since browsers strip a scheme's default port
  ([upstream fix](https://github.com/ThePhar/archipelago.js/pull/250)). So keep 38281 out of any port
  pool on the same address, or a room's hostname without a port leads to whichever room leases it.

```yaml
http:
  routers:
    rooms:
      entryPoints: [https, ap]
      rule: "HostRegexp(`^[a-z2-7]+\\.ap\\.example\\.org$`)"
      service: rooms
      tls: {}
    rooms-plain: # also for games without TLS; the traffic is readable on the way
      entryPoints: [http, ap]
      rule: "HostRegexp(`^[a-z2-7]+\\.ap\\.example\\.org$`)"
      service: rooms
  services:
    rooms:
      loadBalancer:
        servers:
          - url: "http://127.0.0.1:9000" # the entry point's listen
tcp:
  routers:
    close-plain: # without tls, `*` only matches plain connections, and Traefik refuses a narrower rule
      entryPoints: [https]
      rule: "HostSNI(`*`)"
      service: closed
  services:
    closed:
      loadBalancer:
        servers:
          - address: "127.0.0.1:1" # nothing listens here
```

If `http` redirects to https, give the redirect a low `priority` so `rooms-plain` wins.

### Metrics

With `server.metrics_token` set, `/metrics` serves Prometheus metrics to a scraper sending
`Authorization: Bearer <token>` (Prometheus: `authorization: {credentials: <token>}`); unset, the
route doesn't exist. The site is public behind Traefik, hence the token. Rooms, awake rooms and
players online are read at scrape time; events recorded count by type; each module's calls,
failures and call time come from the same counters as `/admin/modules`; plus Go and process metrics.

### Data model (SQLite)

| Table | Columns |
|---|---|
| `users` | id, username (unique, any case), oidc_sub (nullable), password_hash, admin, created_at, last_login (nullable) |
| `sessions` | token_hash, user_id, expires_at |
| `rooms` | id (slug), name, owner_id, password, server_password, seed_name, ap_version, created_at |
| `leases` | entrypoint, slot (port or IP), room_id, active, last_used |
| `slots` | room_id, slot, name, game, type, goal_at, released_at |
| `events` | id, room_id, ts, type, payload (JSON) |
| `room_modules` | room_id, module (a row means enabled) |
| `room_cards` | room_id, card (`players`, `activity` or `module:<id>`), position, hidden (no row: last, shown) |
| `room_entrypoints` | room_id, entrypoint, enabled (no row: the entry point's `default`) |
| `module_kv` | module, room_id, key, value |

`rooms.password` and `server_password` are stored in clear: MultiServer needs them as
arguments. Anyone who reads the DB can join every room and run admin commands on it.

### ap-export

```
ap-export multidata <file.zip|file.archipelago>   # slots, games, locations, item placements
ap-export save <file.apsave>                      # checks, received items, hints, client status
ap-export version                                 # the Archipelago version of the checkout
ap-export commands                                # MultiServer's ! chat commands: name, args, docstring
```

Both formats are zlib-compressed Python pickles of Archipelago's classes, loaded with
`Utils.restricted_loads`. That's the only reason Python is in the project.

## Milestones

| # | Goal | Done when |
|---|---|---|
| M0 | Skeleton | `make build` and `make lint` pass, overview and AGENTS.md in the repo. |
| M1 | Rooms | Upload a generated zip, `ap-export multidata` fills `slots`, the runner starts MultiServer, the room page shows connect info and patch downloads behind the room password. One hard-coded admin user. |
| M2 | Accounts | OIDC and local login, users own rooms, room list per user. |
| M3 | Observer | Event log filled live, raw event feed on the room page, owner console. |
| M4 | Modules | Extism host, ABI v1, deathlink counter as the first module. |
| M5 | Tracker | Tracker page from multidata + save + event log. |

M4 comes before M5 because the deathlink counter is the reason the project exists. Swap
them if the tracker matters more.

## Open questions

- Where it runs: a new standard CT (`ct-archipelago`, ~1 GB) is the likely answer.
