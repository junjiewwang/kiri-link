# Kiri compatibility

Kiri Link is Kiri-first: it complements the container engine rather than
replacing any of its parts. Kiri itself is a separate project (Apache-2.0).

| Kiri Link needs from Kiri | Why |
|---|---|
| UDP relay from `host.docker.internal` to the Mac loopback | the connector's tunnel is UDP; tracked by `libracoder/kiri#1329` |
| a local socket (`docker context kiri`) | `deploy/deploy-kiri.sh` builds and replaces the connector container without ssh |
| `--network host` and the default capability set | netstack terminates sessions in the connector process; no `NET_ADMIN`, no `/dev/net/tun` |
| Docker socket mounted read-only | `/api/docker/containers` supplies the names and addresses for `<name>.docker` |
| bridge names and forwarding behaviour | the gateway's state machine detects where the kernel drops cross-subnet traffic |

| Kiri Link gives back | Evidence |
|---|---|
| container IP access on arbitrary ports | netstack data plane, `docs/2026-12-10/netstack-dataplane.md` |
| cross-subnet container traffic where Kiri drops kernel forwarding | gateway: TCP/UDP/ICMP, 64MB at 61–145 MB/s, `docs/2026-12-10/bridge-gateway.md` |
| name resolution beyond Kiri's 80/443 router | `<name>.docker` on 53534, `docs/2026-12-10/container-dns.md` |
| one-command deploy with rollback | ~3 s, `docs/2026-12-11/deploy-kiri.md` |
| agent-operable topology and status | MCP acceptance, `docs/2026-12-11/desktop-mcp.md` |

## External dependency status

`libracoder/kiri#1329` was rebased to upstream main and is `mergeable=true`,
but `mergeable_state=blocked`: the fork PR's workflows still need maintainer
approval (`docs/2026-12-12/pr1329-rebase.md`). Until that lands, UDP relay has
to be available in the Kiri build in use.

## Ports

| Port | Where | Purpose |
|---|---|---|
| 2521 | Mac loopback | UDP tunnel + dashboard |
| 2522 | VM container loopback | VM HTTP API (via `/api/vm/*`) |
| 53534 | Mac | container-name DNS |
| 53535 | Kiri | Kiri's own `.kiri.local` resolver |

## Scope of verification

Only Kiri (ordinary Linux bridges + veth) has been verified. Native Linux
Docker and Kiri's compose support have not been checked
(`docs/2026-12-11/agent-context-handoff.md`).
