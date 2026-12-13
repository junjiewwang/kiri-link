# kiri-link-vm（VM 端）

在 Kiri 的 `--network host` 容器里运行：netstack 用户态数据面、网桥网关、
`127.0.0.1:2522` 的 HTTP API、Docker socket 容器清单。模块路径
`github.com/junjiewwang/kiri-link/docker`。只有 netstack 一种数据面，不需要
`NET_ADMIN` 或 `/dev/net/tun`。

```bash
go test ./... -count=1
go build -ldflags "-X main.version=<tag>" -o kiri-link-vm .
docker build -t ghcr.io/junjiewwang/kiri-link-vm:latest .
```

部署到 Kiri 用仓库根目录的 `bash deploy/deploy-kiri.sh`（自动读当前容器参数、健康检查、
失败回滚）。`compose.yaml` 给出等价的静态写法。主要参数：

| 参数 | 默认 | 说明 |
|---|---|---|
| `-addr` | `192.168.252.1/24` | 本端隧道地址，必须与宿主机配置一致 |
| `-port` | `2521` | 宿主机 UDP 隧道端口 |
| `-host` | `host.docker.internal` | 宿主机地址（Kiri UDP 代发） |
| `-mode` | `service` | 启 HTTP API 与网关；`container` 仅隧道 |
| `-docker-socket` | 空 | 挂载后可按容器名解析 |
| `-gateway-reprobe` | `60s` | 网段对重新检验间隔 |

API 契约见 `../API_CONTRACT.md`。
