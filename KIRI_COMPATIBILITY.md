# Kiri compatibility

Kiri Link is Kiri-first: it complements the container engine rather than
replacing any of its parts. [Kiri](https://github.com/libracoder/kiri) itself
is a separate project (Apache-2.0).

| Kiri Link needs from Kiri | Why |
|---|---|
| UDP relay from `host.docker.internal` to the Mac loopback | the connector's tunnel is UDP; tracked by [libracoder/kiri#1329](https://github.com/libracoder/kiri/pull/1329) |
| a local socket (`docker context kiri`) | `deploy/deploy-kiri.sh` builds and replaces the connector container without ssh |
| `--network host` and the default capability set | netstack terminates sessions in the connector process; no `NET_ADMIN`, no `/dev/net/tun` |
| Docker socket mounted read-only | `/api/docker/containers` supplies the names and addresses for `<name>.docker` |
| bridge names and forwarding behaviour | the gateway's state machine detects where the kernel drops cross-subnet traffic |

| Kiri Link gives back | Evidence |
|---|---|
| container IP access on arbitrary ports | netstack data plane, verified end-to-end |
| cross-subnet container traffic where Kiri drops kernel forwarding | gateway: TCP/UDP/ICMP, 64MB at 61–145 MB/s |
| name resolution beyond Kiri's 80/443 router | `<name>.docker` on 53534, including non-HTTP ports |
| one-command deploy with rollback | ~3 s, health check with automatic rollback |
| agent-operable topology and status | 11 MCP tools accepted in a real environment |

Measurements come from real-environment acceptance runs; see `README.md`
("实测过的价值证据") for the summary.

## External dependency status

Kiri Link requires
[libracoder/kiri#1329](https://github.com/libracoder/kiri/pull/1329) to be merged
into Kiri: it provides the UDP relay from `host.docker.internal` to the Mac
loopback that the tunnel depends on. The PR was rebased to upstream main and is
`mergeable=true`, but `mergeable_state=blocked`: the fork PR's workflows still
need maintainer approval. Until it lands, only a Kiri build that already carries
the relay can run Kiri Link.

## Ports

| Port | Where | Purpose |
|---|---|---|
| 2521 | Mac loopback | UDP tunnel + dashboard |
| 2522 | VM container loopback | VM HTTP API (via `/api/vm/*`) |
| 53534 | Mac | container-name DNS |
| 53535 | Kiri | Kiri's own `.kiri.local` resolver |

## Scope of verification

Only Kiri (ordinary Linux bridges + veth) has been verified. Native Linux
Docker and Kiri's compose support have not been checked.
