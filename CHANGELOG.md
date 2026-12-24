# Changelog

All notable changes are documented here. Format follows conventional commits;
see `CONTRIBUTING.md` for the release flow.

## Unreleased

- Capture sessions gained `snaplen` (20..1500, default 1400, written into
  the pcap header) and a tcpdump-like `-c` limit (auto-stop after N packets,
  with the VM stopped through the desired state). `/api/capture` now reports
  `count` so the cumulative `latest` cursor is not mistaken for a packet
  count. Relayed echo replies are now counted in the per-network `out_bytes`.

- Split capture into a config feature flag and a session-scoped start/stop:
  the dashboard hides the capture tab until `capture on` is present, the
  config page enables/disables the feature (disabling stops a running
  capture), and the capture page starts/stops with a tcpdump-like scope
  (interface `host`/`vm`/`both`, quick fields for source/destination IP and
  port, or an editable expression). Host and VM compile the same expression
  in the shared capture module and apply it before copying packet bytes.

- Capture events now mark the connector's own API traffic crossing the
  tunnel (`api: true`): the dashboard hides it unless "显示连接器自身接口流量"
  is ticked, and `list_captured_packets` leaves it out unless
  `include_api=true`. The pcap export is unchanged and keeps every packet.

- Capture now exports whole packets: the ring keeps up to the tunnel MTU
  (1400 bytes) a packet instead of 96 bytes, so the pcap holds complete
  requests and responses. The JSON API still reports headers only. The
  dashboard's capture view gained an on/off switch (`PUT /api/config/basic`
  with `capture`), shows times in the viewer's timezone, starts empty when
  capture is turned on again, and reports an unreachable host endpoint.

- Added a VM-side observation point: the same `capture on` line now reaches the
  VM netstack through the desired state, whose `/api/capture` and
  `/api/capture/export` mirror the tunnel's two edges with the same read-only
  JSON and pcap shapes. Host and VM directions line up, so the dashboard can
  switch observation points and MCP can pass `source=vm` to
  `list_captured_packets`. Older VM images simply have no such endpoints.
- Moved the ring, IPv4 parser, pcap writer and capture handlers into the shared
  `docker/capture` module: both connectors use one implementation.
- Added the dashboard's "抓包" view: a faster (2s) live packet-header table
  with filtering, pause and pcap export, plus a read-only MCP tool
  `list_captured_packets` (`since`/`limit`). Capture stays off by default.
- Added opt-in packet capture on the host TUN: `capture on`
  enables a bounded in-memory ring of IPv4/TCP/UDP/ICMP events with ports,
  `/api/capture` reads them and `/api/capture/export` writes a classic pcap
  with truncated records (superseded above: whole packets are kept now).
  Disabled by default.

## 0.2.0

- Containers now appear in exactly one subnet group: the network of the
  address the VM picked for DNS. Other routed networks are noted on the row,
  with a truncated label and full list on hover for large numbers of networks.
- The container roster is now grouped by routed subnet, with the bridge name
  and container count in each group heading. Addresses are matched to the
  longest routed prefix, so the status badge and the groups agree for
  multi-network containers.
- Removed the duplicate "bridge gateway" diagnostics panel: pair states,
  evidence, timestamps and retest now live on the topology edges' hover tooltip,
  while network errors and bridge details live on the nodes' tooltip. The
  tooltip's height limit grew to 240px. The remaining diagnostics panels are
  unchanged.
- Subnet discovery now reads Docker networks through the daemon's socket
  instead of shelling out to the `docker` CLI, so the discovery button works in
  the VM container. It uses the same host interface list as the bridge gateway,
  reports networks without a live interface as inactive, and says why a
  discovery failed instead of answering a silent empty list.
- Rate labels are now IN/OUT in the signal band and chart readouts. The route
  table uses the compact ↓/↑ glyphs, coloured to match their sparklines.
- The chart tooltip's readout now puts each line on its own row instead of
  joining them with ` · `, so long subnet-pair labels no longer wrap in the
  middle of an arrow. The foot keeps a stable height before and after hover.
- The iptables pair table's rate cell now stacks A→B / B→A sparklines at 56x24
  on one shared Y scale, reusing the route table's `.rate-stack`; the Hover chart
  shows both directions. The combined figure is unchanged. The table's fifth
  column now has an explicit width (it was squeezed to zero).
- The route table's rate cell now stacks in/out sparklines at 56x24 on one
  shared Y scale, with the two figures shown on separate lines, and the hover
  chart shows both lines. The iptables pair table keeps its single-line cell.
- Added subnet-pair traffic: the gateway's per-bridge byte counters (already
  kept by destination prefix) are now exposed as `gateway.traffic` and sampled
  into history under directional `pairs` keys. The existing iptables pair table
  gains a rate column with a sparkline and hover chart, showing the sum of both
  directions. Kernel-forwarded pairs are not counted.
- The signal band's stacked in/out sparklines now share the chart tooltip's
  Y axis, so both views show the same relative amplitudes. Single-line table
  sparklines keep their own scale.
- Clicking a rate chart now pins its tooltip, so the mouse can travel across
  the route table without the tooltip switching to another row or disappearing.
  Click the same cell again, press Escape, or click outside to close; the
  pinned view keeps its frozen snapshot while readouts still follow the cursor.
- The chart tooltip now shows the whole one-hour series in a wider view: its
  width is 1.4x the hovered chart area (min 280px, capped by the viewport), and
  the SVG viewBox matches the CSS width 1:1 so axis text is not stretched.
  Nothing is sliced out of the data; the tooltip is centred under its anchor.
- Chart tooltip point times now show only the sample's absolute clock; the
  derived "time since window start" offset was redundant with the X axis ticks.
- VM history samples now land on wall-clock 15s boundaries (`:00/:15/:30/:45`),
  so chart tooltip point times show regular clock values. The sampling timer is
  re-armed from `time.Now()` every round to avoid phase drift; a freshly replaced
  container has no samples until its first boundary.
- Added `deploy/bump-formula.sh` to sync the Homebrew formula to a release tag
  and documented the release SOP in `CONTRIBUTING.md`.
- Keep only the three `docs/` topic notes under version control; local
  implementation records stay untracked.
- `deploy/deploy-kiri.sh --image=REF` deploys a published VM image without a
  local build, reusing the container config and rollback tag.
- Topology edges no longer carry text labels: state is read from colour and
  line style, with the short labels kept in the legend, tooltips and `sr-only`.
- The VM keeps one hour of 15s counter samples in its container filesystem
  (`/api/dataplane/history`), so rate charts survive a page reload, work with
  no dashboard open and are shared by clients; the browser falls back to its
  in-memory window on older images. A container replacement clears the file.
- Chart tooltip point times now show the sample's absolute clock time, instead
  of a rounded "minutes ago" value.
- The chart tooltip opens from anywhere in the rate cell or signal-band chart
  area (not just the thin curve), and the rate cell now exposes its value via
  `aria-label` instead of a competing native tooltip.
- Hovering any rate sparkline opens an enlarged chart tooltip with time/rate
  axes, ticks and the value of the nearest sample under the cursor; the signal
  band's in/out lines share one comparable Y axis.
- The Route Management rate column now carries a tiny per-network sparkline
  with a hover value, and the signal band's two traffic cells became one with
  symmetric in/out numbers and a two-line sparkline; sparkline coordinates are
  patched by key so many charts share one mechanism.
- Added per-network byte rates: the VM counts bytes by allowed prefix and
  exposes them in `/api/dataplane/status`; the dashboard shows a 15-second
  average with automatic B/kB/MB/GB units as a column of the existing Route
  Management table (host ↔ each network, not inter-subnet traffic), and the
  global signal band now uses byte rates too.

## 0.1.0

First independent release under the Kiri Link name, derived from
`wenjunxiao/mac-docker-connector` (MIT; see `NOTICE`).

- Rebranded to `kiri-link`; fresh repository, own LICENSE notice, own tap and
  GHCR namespace.
- Netstack is the only VM data plane: removed the VM tun data plane, the
  `vm-link` managers, managed iptables/route/DNS rules and the SSE link stream.
- Removed the legacy `token`/`expose` external-access feature and the old
  Python link-manager / IDE skill directories. `route ... expose` (a route
  marker used by the desired state and MCP) is unchanged.
- Removed the unused upstream `hosts`/`proxy`/`pong` config, their dashboard
  controls and API endpoints, and the legacy control frame from the UDP wire
  protocol, together with the VM-side DNS server and command runner.
- Unified module paths under `github.com/junjiewwang/kiri-link/*` with a root
  `go.work`; version is injectable via ldflags.
- Published the dated development logs with personal paths redacted, and wrote
  product docs (`ARCHITECTURE.md`, `API_CONTRACT.md`,
  `KIRI_COMPATIBILITY.md`, `LIMITATIONS.md`).
- Added CI (Go tests/vet, JS syntax, shell syntax, docs secret scan) and a
  tag-based release workflow.
- Made the gateway/netstack wire tests deterministic (condition barriers
  instead of fixed sleeps, no implicit reprobe) and started versioning the
  `docs/` topic notes with the repository; CI now scans `docs/*.md` too.
- Source-built VM images report their commit SHA in `/api/health`; release
  builds inject the tag instead.
