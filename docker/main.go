package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/junjiewwang/kiri-link/docker/capture"
	"github.com/junjiewwang/kiri-link/docker/internal/dataplane"
	"github.com/junjiewwang/kiri-link/docker/internal/dockerapi"
	"github.com/junjiewwang/kiri-link/docker/internal/infra"
	"github.com/junjiewwang/kiri-link/docker/internal/tunnel"
)

// debug turns on the other files' verbose logs; it is set from -debug before
// anything runs.
var debug bool

// version is set at build time with -ldflags "-X main.version=<tag>".
var version = "dev"

// serviceMode serves the HTTP API the Mac side's control plane talks to.
const serviceMode = "service"

// inventoryTTL is how long a listing of the containers stands: the host asks
// for it every few seconds, the containers change far more slowly.
const inventoryTTL = 2 * time.Second

// config is what the flags say.
type config struct {
	host         string // the server on the Mac, the host connector
	port         int
	addr         string // this end's tunnel address, as a CIDR
	mtu          int
	heartbeatMs  int      // without traffic this long, a heartbeat is sent
	mode         string   // service: with the HTTP API, or container: tunnel only
	httpPort     int      // of the HTTP API, on this end's tunnel address
	allow        []string // destinations the host may reach
	dockerSocket string   // the daemon's socket, for container names; empty: none mounted
	debug        bool
	// gatewayReprobe is how long what was decided of a network pair stands
	// before the next connection tests the kernel again (netstack, service mode).
	gatewayReprobe time.Duration
}

func parseConfig(args []string) (*config, error) {
	cfg := &config{}
	fs := flag.NewFlagSet("kiri-link-vm", flag.ContinueOnError)
	fs.BoolVar(&cfg.debug, "debug", false, "Provide debug info")
	fs.IntVar(&cfg.mtu, "mtu", dataplane.MTU, "network MTU")
	fs.StringVar(&cfg.host, "host", "host.docker.internal", "host to connect")
	fs.IntVar(&cfg.port, "port", 2521, "port to connect")
	fs.StringVar(&cfg.addr, "addr", "192.168.252.1/24", "virtual network address")
	fs.IntVar(&cfg.heartbeatMs, "heartbeat", 5000, "milliseconds without traffic before a heartbeat is sent")
	fs.StringVar(&cfg.mode, "mode", serviceMode, "run mode: service or container")
	fs.IntVar(&cfg.httpPort, "http-port", 2522, "VM HTTP API port (service mode only)")
	var allow string
	fs.StringVar(&allow, "allow", "", "comma-separated IPv4 CIDRs the host may reach (with -mode service the desired state replaces them)")
	fs.StringVar(&cfg.dockerSocket, "docker-socket", "", "the Docker socket, mounted into this container, to give the host container names (service mode)")
	fs.DurationVar(&cfg.gatewayReprobe, "gateway-reprobe", dataplane.DefaultGatewayReprobe, "how long the kernel's handling of a network pair stands before the next connection tests it again (service mode)")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if fs.NArg() > 0 {
		return nil, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if cfg.mode != "container" && cfg.mode != serviceMode {
		return nil, fmt.Errorf("-mode: %q is not \"container\" or \"service\"", cfg.mode)
	}
	if cfg.mtu <= 0 || cfg.heartbeatMs <= 0 || cfg.gatewayReprobe <= 0 {
		return nil, fmt.Errorf("-mtu, -heartbeat and -gateway-reprobe must be positive")
	}
	if cfg.port < 1 || cfg.port > 65535 || cfg.httpPort < 1 || cfg.httpPort > 65535 {
		return nil, fmt.Errorf("-port and -http-port must be between 1 and 65535")
	}
	for _, cidr := range strings.Split(allow, ",") {
		if cidr = strings.TrimSpace(cidr); cidr != "" {
			cfg.allow = append(cfg.allow, cidr)
		}
	}
	return cfg, nil
}

func main() {
	cfg, err := parseConfig(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "kiri-link-vm:", err)
		os.Exit(2)
	}
	debug, infra.Debug = cfg.debug, cfg.debug
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, cfg); err != nil && ctx.Err() == nil {
		fmt.Fprintln(os.Stderr, "kiri-link-vm:", err)
		stop()
		os.Exit(1)
	}
}

// run connects to the server on the Mac and forwards until ctx is done.
func run(ctx context.Context, cfg *config) error {
	addresses, err := tunnelAddresses(cfg.addr)
	if err != nil {
		return fmt.Errorf("-addr: %w", err)
	}

	// The service mode's API is served by the stack on 127.0.0.1.
	apiHost := "127.0.0.1"
	// The opt-in ring of the tunnel netstack's two edges. The
	// host's `capture on` line reaches it through the desired state.
	var captureRing capture.Ring
	var dest *dataplane.Destinations
	var gateway *dataplane.Gateway // the netstack data plane's bridge gateway
	var dp dataplane.Dataplane
	var reporter dataplane.Reporter
	{
		var localPorts []uint16
		if cfg.mode == serviceMode {
			localPorts = []uint16{uint16(cfg.httpPort)}
		}
		if cfg.mode == serviceMode {
			// The API's own packets cross the tunnel too: they are marked, so a
			// view can hide what the observer itself sent.
			captureRing.SetOwn(capture.NewOwnAPI(addresses.local.As4(), uint16(cfg.httpPort)))
		}
		stack, err := dataplane.NewNetstack(dataplane.NetstackConfig{
			Local: addresses.local, Prefix: addresses.prefix, MTU: cfg.mtu,
			LocalPorts: localPorts, Allowed: cfg.allow, Capture: &captureRing,
		})
		if err != nil {
			return err
		}
		if why := stack.EchoOff(); why != "" {
			fmt.Printf("[DATAPLANE] netstack: pings are not relayed (%s)\n", why)
		}
		fmt.Println("[DATAPLANE] netstack: sessions end here and are connected to their destinations locally")
		dp, reporter, dest = stack, stack, stack.Destinations()
		if cfg.mode == serviceMode {
			// The pairs come with the desired state, which the service mode serves.
			var err error
			if gateway, err = dataplane.NewGateway(dataplane.GatewayConfig{Reprobe: cfg.gatewayReprobe}, nil); err != nil {
				return err
			}
			if err := gateway.Start(ctx); err != nil {
				return err
			}
			defer gateway.Close()
			fmt.Printf("[DATAPLANE] netstack: containers of paired networks reach each other through the bridges' gateway\n")
		}
	}
	defer dp.Close()

	udp, err := tunnel.Dial(net.JoinHostPort(cfg.host, fmt.Sprint(cfg.port)))
	if err != nil {
		return fmt.Errorf("failed to dial %s:%d: %w", cfg.host, cfg.port, err)
	}
	defer udp.Close()
	fmt.Printf("local => %s\n", udp.LocalAddr())
	fmt.Printf("remote => %s:%d\n", cfg.host, cfg.port)
	if err := udp.SendHello(); err != nil {
		return fmt.Errorf("handshake with %s:%d: %w", cfg.host, cfg.port, err)
	}
	heartbeat := time.Duration(cfg.heartbeatMs) * time.Millisecond
	go udp.KeepAlive(ctx, heartbeat, heartbeat)

	in, out := make(chan []byte, 64), make(chan []byte, 512)
	go dp.Run(ctx, in, out)
	go send(ctx, udp, out)

	if cfg.mode == serviceMode {
		reconciler := NewAutoReconciler(dest, gateway, &captureRing)
		reconciler.Start()
		server := NewVMHTTPServer(reconciler, apiHost, cfg.httpPort, dataplane.NameNetstack, reporter,
			dockerapi.NewInventory(cfg.dockerSocket, inventoryTTL), gateway,
			dockerapi.NewNetworkInventory(cfg.dockerSocket, inventoryTTL))
		server.SetCapture(&captureRing)
		if err := server.Start(); err != nil {
			fmt.Printf("HTTP API 启动失败: %v（继续运行隧道）\n", err)
		} else {
			fmt.Printf("[MODE] service 模式已启动: HTTP API http://%s:%d\n", apiHost, cfg.httpPort)
		}
		// SIGHUP: the VM's services changed: look again, now.
		hup := make(chan os.Signal, 1)
		signal.Notify(hup, syscall.SIGHUP)
		go func() {
			for range hup {
				fmt.Println("[SIGNAL] 收到 SIGHUP，触发 reconcile")
				_ = reconciler.Reconcile("sighup-reload")
			}
		}()
	} else {
		fmt.Println("[MODE] container 模式（仅隧道，无 HTTP API）")
	}

recv:
	for {
		d, err := udp.Recv()
		if err != nil {
			if ctx.Err() != nil {
				break recv
			}
			fmt.Printf("failed read udp msg, error: %v\n", err)
			time.Sleep(100 * time.Millisecond) // the socket fails: do not spin
			continue
		}
		switch d.Kind {
		case tunnel.Packet:
			// The buffer is the tunnel's to reuse: the data plane keeps a copy.
			select {
			case <-ctx.Done():
				break recv
			case in <- append([]byte(nil), d.Packet...):
			}
		}
	}
	<-ctx.Done()
	return nil
}

// send writes what the data plane gives to the tunnel until ctx is done.
func send(ctx context.Context, udp *tunnel.Conn, out <-chan []byte) {
	for {
		select {
		case <-ctx.Done():
			return
		case pkt := <-out:
			if err := udp.SendPacket(pkt); err != nil && ctx.Err() == nil {
				fmt.Printf("udp write error: %v\n", err)
			}
		}
	}
}

// tunnelAddresses reads -addr: this end's tunnel address and its network,
// the host's address at the other end of the point-to-point link, and the
// device's forms of the same for the kernel data plane.
func tunnelAddresses(cidr string) (a tunnelAddress, err error) {
	localIP, subnet, err := net.ParseCIDR(cidr)
	if err != nil || localIP.To4() == nil {
		return tunnelAddress{}, fmt.Errorf("%q: %w (an IPv4 CIDR is wanted)", cidr, err)
	}
	localIP = localIP.To4()
	local, _ := netip.AddrFromSlice(localIP)
	local = local.Unmap() // AddrFromSlice gives an IPv4-mapped IPv6 address
	ones, _ := subnet.Mask.Size()
	// The host's address: the other end of the link.
	peer := net.IP(append([]byte(nil), localIP...))
	peer[3]++
	return tunnelAddress{
		local:   local,
		prefix:  netip.PrefixFrom(local, ones).Masked(),
		localIP: localIP,
		subnet:  subnet,
		peer:    peer,
	}, nil
}

// tunnelAddress is what -addr says, for both data planes.
type tunnelAddress struct {
	local   netip.Addr // as the stack takes it
	prefix  netip.Prefix
	localIP net.IP // as the TUN device takes it
	subnet  *net.IPNet
	peer    net.IP
}
