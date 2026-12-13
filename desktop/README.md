# kiri-link（宿主机端）

macOS 宿主机连接器：TUN 设备 + 内核路由、container-dns、dashboard、MCP stdio 工具，
以及把配置推送到 VM 的期望状态控制面。源码在本目录，模块路径
`github.com/junjiewwang/kiri-link/desktop`。

```bash
go test ./... -count=1
go build -ldflags "-X main.version=<tag>" -o ../build/kiri-link .
```

安装：`brew tap junjiewwang/tap && brew trust junjiewwang/tap && brew install kiri-link`，或从
`github.com/junjiewwang/kiri-link/releases` 下载归档。配置模板见 `options.conf.template`，
管理脚本见 `../deploy/deploy-desktop.sh`。

子命令：`kiri-link mcp [-host 127.0.0.1] [-port 2521]`（stdio，stdout 只有 JSON-RPC），
其余服务管理命令见 `main.go`。Dashboard 静态资源用 `//go:embed dashboard` 内嵌，
无运行时 CDN 依赖。
