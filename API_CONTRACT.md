# API and config contract

All host APIs listen on `127.0.0.1:2521`; the VM API listens on
`127.0.0.1:2522` inside the Kiri container and is reachable from the host via
`/api/vm/*`. Neither is authenticated: the loopback-only binding is the
boundary. MCP uses the same host API.

## Config lines (`/opt/homebrew/etc/kiri-link.conf`)

| Line | Meaning |
|---|---|
| `addr 192.168.252.1/24` | host end of the tunnel |
| `port 2521` | UDP tunnel / dashboard port |
| `vm-http-port 2522` | VM API port |
| `route <CIDR> [expose]` | route released on the Mac; `expose` is a route marker, not the removed external-access feature |
| `iptables <A>+<B>` / `iptables <A>-<B>` | connect / disconnect a pair of subnets |
| `container-dns docker` | suffix for `<name>.docker` |
| `container-dns-port 53534` | resolver port |
| `capture on` | enable the capture feature (dashboard shows the capture tab); off when the line is absent. `PUT /api/config/basic` with `{"capture": true|false}` writes or removes this line; disabling it also stops a running session |

Unknown lines are logged as a warning and ignored, so an old config does not
prevent startup.

## Desired state

PUT `/api/desired-state` (host side proxies to `/api/vm/desired-state`):

```json
{
  "routes": [{"network": "172.17.0.0/16", "expose": false}],
  "iptables_pairs": [{"subnet_a": "172.17.0.0/16", "subnet_b": "172.18.0.0/16", "connect": true}],
  "capture": true,
  "capture_filter": "tcp and not port 2522",
  "capture_snaplen": 1400,
  "generated_at": "2026-12-11T19:49:43+08:00",
  "source": "desktop-config"
}
```

`capture` is the effective switch for the VM's ring (feature enabled AND a
session running AND the VM among its targets); `capture_filter` is the same
tcpdump-like expression the host ring uses, compiled with the shared parser,
and `capture_snaplen` the same per-packet length (0 means 1400).
Older VM images ignore both fields and capture everything at their own snaplen. Types live on
both sides (`desktop/vm_desired_state.go`, `docker/auto_reconciler.go`); the
pair is canonicalized to one CIDR order.
`GET /api/reconcile/status` returns `{control_plane_mode, desired,
last_reconcile, last_error, unresolved}`.

## Host API (subset)

| Method | Path | Purpose |
|---|---|---|
| GET | `/api/status` | tunnel, routes and counters |
| GET | `/api/config` | parsed config |
| GET | `/api/config/raw`, PUT | raw config file |
| POST/DELETE | `/api/config/route`, `/api/config/iptables` | config writes |
| GET | `/api/routes/verify`, POST `/api/routes/fix` | route diagnostics |
| GET | `/api/subnets`, `/api/config/discover` | candidate subnets |
| GET | `/api/containers`, `/api/container-dns/status` | names and resolver |
| PUT | `/api/config/container-dns` | set/clear the suffix |
| PUT | `/api/config/basic` | hot-reload `loglevel`; `capture: true|false` writes or removes the `capture on` line |
| GET | `/api/capture` | capture state and packet header events (no packet bytes): `{enabled, latest, count, capacity, snaplen, packets[]}`. `latest` is a session cursor that keeps going when the ring is emptied, not a packet count; `count` is how many packets the ring holds now. An event with `api: true` is the connector's own API crossing the tunnel (the host reading the VM), recorded like any other, and the dashboard hides these unless asked; `since=<seq>` and `limit=<n>` are optional |
| GET | `/api/capture/export` | classic pcap of the in-memory ring (LINKTYPE_RAW) holding whole packets, so application data is in the file: `incl_len` is the packet up to `snaplen=1400` (the tunnel MTU), `orig_len` the real length |
| GET/PUT | `/api/capture/state` | session-scoped start/stop and scope. GET: `{feature, running, target, filter, snaplen, limit, enabled, examples}`; PUT `{"running":true,"target":"host"|"vm"|"both","filter":"<expression>","snaplen":0..1500,"limit":0..2000}` starts with that scope (refused if the feature is off, or if the scope changes while running); `{"running":false}` stops. `snaplen=0` means 1400 and goes into the pcap header; `limit=0` means no limit, otherwise the session auto-stops after that many packets. Session state is in memory only: a service restart stops collecting. Filter grammar: `ip tcp udp icmp proto N host IP net CIDR port N src dst and or not ( )`, max 256 bytes |
| GET | `/api/vm/*` | reverse proxy to the VM API; `/api/vm/capture` and `/api/vm/capture/export` reach the VM's endpoints below |

## VM API

| Method | Path | Purpose |
|---|---|---|
| GET | `/api/health` | health + data plane name + version |
| GET | `/api/dataplane/status` | counters (packets and bytes), destinations, `traffic` (cumulative bytes per allowed network), gateway view with `traffic` (cumulative bytes per `from`→`to` subnet pair, as the gateway's netstack forwards them) |
| GET | `/api/dataplane/history` | 1 hour of 15s counter samples on wall-clock `:00/:15/:30/:45` boundaries (cumulative bytes, per-network `traffic`, `pairs` by `"from->to"` key, epoch) from the container filesystem |
| POST | `/api/dataplane/gateway/reprobe` | retest one pair or all |
| GET/PUT | `/api/desired-state` | desired state |
| GET | `/api/reconcile/status` | last reconcile result |
| GET | `/api/docker/containers` | container inventory from the Docker socket |
| GET | `/api/docker/subnets` | discovered bridge subnets from the Docker socket (with `active`: a host interface has an address in the CIDR); `ok=false` + `message` when discovery fails, `subnets: []` when empty |
| GET | `/api/capture` | VM netstack's opt-in ring, same shape as the host's: `{enabled, latest, capacity, snaplen, packets[]}` with `since`/`limit`; directions are `UDP->NETSTACK` / `NETSTACK->UDP` (the host's `TUN->UDP` / `UDP->TUN` line up with them); 404 on an image without the ring |
| GET | `/api/capture/export` | classic pcap of that ring, same format as the host's |

Neither capture endpoint has a write method; the switch comes only from the
desired state. An older VM image has no such routes, so the host's proxy
answers 404/502 and the dashboard says the VM capture is unavailable.

## MCP

`kiri-link mcp [-host 127.0.0.1] [-port 2521]` speaks stdio JSON-RPC; stdout
carries only protocol frames. 12 tools: `get_status`, `list_routes`,
`list_subnets`, `list_containers`, `check_connectivity`, `allow_route`,
`remove_route`, `connect_subnets`, `remove_subnet_pair`,
`reprobe_subnet_pair`, `set_container_dns`, `list_captured_packets`
(`since`/`limit`, `source=host` (default) or `source=vm` via `/api/vm/*`,
`include_api=true` to also return the marked packets of the connector's own
API, read-only). Removals require `confirm: true`;
write tools accept `wait_sec` (default 15 s). IDE config example:

```json
{"mcpServers": {"kiri-link": {"command": "/opt/homebrew/bin/kiri-link", "args": ["mcp", "-port", "2521"]}}}
```
