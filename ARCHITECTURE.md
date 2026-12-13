# Architecture

Kiri Link has two Go modules and one UDP wire protocol between them:

| Directory | Module | Runs on | Responsibility |
|---|---|---|---|
| `desktop/` | `github.com/junjiewwang/kiri-link/desktop` | macOS host (root service) | TUN device and kernel routes, config hot reload, desired-state publisher, container-name DNS, dashboard, MCP stdio tools |
| `docker/` | `github.com/junjiewwang/kiri-link/docker` | Kiri VM (host-network container) | netstack user-space data plane, bridge gateway, HTTP API, container inventory |

`go.work` at the root joins the modules for local builds. The dashboard
(`desktop/dashboard/`) is embedded with `//go:embed dashboard` as ES modules;
Cytoscape.js and the fonts are vendored, so no runtime CDN is involved.

## Data plane

- **Host side is a TUN device** (`desktop/net_darwin.go`, `service.go`): the
  kernel routes the host's traffic to the container networks into it.
- **VM side is netstack only** (`docker/internal/dataplane/netstack.go`): the
  user-space stack terminates TCP/UDP/ICMP sessions and connects to the
  destination from the connector process itself. No `NET_ADMIN`, no
  `/dev/net/tun`, and no kernel forwarding chain is involved. This is why the
  Kiri firewall that drops forwarded cross-subnet traffic does not apply.
- The two ends speak the UDP tunnel protocol derived from upstream
  (`docker/internal/tunnel/`): a one-byte heartbeat and raw IP packets.
  The upstream legacy control frame (DNS/hosts/proxy rules) had no consumer
  and is no longer part of the wire protocol.

## Control plane

1. The host reads `/opt/homebrew/etc/kiri-link.conf`; `route`/`iptables`/
   `container-dns` lines are parsed in one place (`desktop/config.go`).
2. `desktop/vm_desired_state.go` builds `{routes, iptables_pairs}` and PUTs it
   to the VM's `/api/desired-state` (through the dashboard's `/api/vm/*`
   reverse proxy), then re-pushes every 30 seconds.
3. `docker/auto_reconciler.go` normalizes the state and hands routes to the
   netstack `Destinations` sink, and connected pairs to the bridge `Gateway`.
   There are no managed iptables rules or managed routes on the VM side.
4. `GET /api/reconcile/status` and `GET /api/dataplane/status` report what was
   actually applied; the dashboard renders them.

## Bridge gateway

`docker/internal/dataplane/gateway*.go` opens one netstack bridge per network
that has a connected pair. Each direction has a state machine
`untested → dropped | forwarded | rejected`: the first SYN is held for 60 ms
to see whether the kernel forwards it, and every `-gateway-reprobe` (60 s by
default) it is tested again. Where the kernel drops, the gateway answers.
`POST /api/dataplane/gateway/reprobe` forces the next connection to be tested.

## Names, dashboard, MCP

- `desktop/container_dns.go` serves `<container>.docker` and
  `<service>.<project>.docker` on port 53534 through `/etc/resolver/docker`;
  the container list comes from the VM's `/api/docker/containers`.
- `desktop/dashboard/` is a modular ES-module UI: `api.js` is the only HTTP
  caller, `model.js` derives view state, `views.js` owns markup, and
  `topology.js` is the only Cytoscape.js owner.
- `desktop/mcp*.go` expose 11 stdio tools that call the same loopback API the
  dashboard uses; write tools wait for config reload and report
  `{changed, effective, detail, waited_ms}`. The MCP process holds no state.

For the endpoint and config contract, see `API_CONTRACT.md`. For the external
engine contract, see `KIRI_COMPATIBILITY.md`.
