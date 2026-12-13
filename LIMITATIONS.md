# Known limitations

Documented from real-environment measurements, not guessed.
`docs/implementation.md` holds the implementation record and the open-item list.

- **IPv4 only**: inbound IPv4 fragments are dropped; IPv6 is not implemented.
- **ICMP** depends on an available raw or unprivileged ping socket; TCP/UDP
  are unaffected. The unprivileged path has not been measured on a real VM.
- **Concurrent TCP**: with 16+ parallel downloads a few connections can take
  5–50 s while the median is 0.1–0.2 s; the existing tunnel path shows the
  same symptom, root cause not located.
- **`rejected` gateway state** has only been covered by unit tests, not by an
  end-to-end run on Kiri (Kiri drops rather than rejects).
- **Reconnect**: after a container restart, 2 of 24 netstack restarts showed a
  ~20–25 s unreachable window; cause not established, suspected in the Kiri
  UDP relay path.
- **User-space path is slower** than the engine's published-port path:
  roughly 75–81 MB/s in the prototype.
- **Startup deny window**: destinations open only after the host pushes its
  desired state (seconds).
- **`-addr` must match the host tunnel network**; the default is
  `192.168.252.1/24`. A mismatch shows as growing `denied` counters on the VM.
- **No authn**: dashboard, VM API and MCP are loopback/private-network only.
  Do not expose port 2521 or 2522 externally.
- **Only Kiri was tested**; native Linux Docker and Kiri compose support are
  unknown.
- **Inherited wire-level gateway tests are environment-sensitive on Linux**:
  the same `golang:1.25` + `--cap-add NET_RAW` container command fails one
  gateway test and passes on the next run locally, and hosted Linux runners
  vary between one and many failing cases; on macOS they are stable. CI runs
  the deterministic VM packages on Linux, the whole VM suite (including
  `internal/dataplane`) on macOS, and keeps the Linux wire suite as a separate
  `continue-on-error` step so the failure stays visible. Fixing the cleanup
  race / raw-socket assumption in `docker/internal/dataplane/gateway_test.go`
  is follow-up work.

The authoritative open-item list is the "未完成 / 遗留" section of
`docs/implementation.md`.
