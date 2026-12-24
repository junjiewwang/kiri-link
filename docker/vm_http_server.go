package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/junjiewwang/kiri-link/docker/capture"
	"github.com/junjiewwang/kiri-link/docker/internal/dataplane"
	"github.com/junjiewwang/kiri-link/docker/internal/dockerapi"
	"io"
	"net"
	"net/http"
	"net/netip"
	"time"
)

// DataPlaneSource reports what the data plane does: for /api/dataplane/status.
type DataPlaneSource interface {
	Stats() dataplane.StatsView
}

// GatewaySource is the bridge gateway, for the data plane's status and its
// retest of a network pair.
type GatewaySource interface {
	View() dataplane.GatewayView
	Retest(from, to netip.Prefix) (dataplane.PairView, bool)
}

// ContainerLister gives the running containers, as the host resolves names by.
type ContainerLister interface {
	Containers(ctx context.Context) ([]dockerapi.Container, error)
}

// VMHTTPServer is the API embedded in the connector on the VM. In netstack
// service mode it listens on 127.0.0.1 inside the container; the host reaches
// it through the connector's /api/vm/* reverse proxy.
type VMHTTPServer struct {
	reconciler *AutoReconciler
	localIP    string
	port       int
	server     *http.Server
	// dataPlane is the data plane's name and, when it has one, its counters.
	dataPlane string
	stats     DataPlaneSource
	// containers lists the running containers, when the daemon's socket is
	// mounted into the connector; nil, and names cannot be resolved.
	containers ContainerLister
	// gateway is the netstack data plane's bridge gateway, where there is one.
	gateway GatewaySource
	// network reads the Docker bridges for subnet discovery.
	network NetworkInfoProvider
	// history samples the cumulative counters into the container's writable layer.
	history *History
	// capture is the opt-in packet ring of the tunnel netstack.
	capture *capture.Ring
}

// NewVMHTTPServer creates the VM API server.
// dataPlane names the data plane; stats, containers and gateway may be nil.
// networks is optional: the existing callers need no change, and a VM without
// a mounted socket reports why discovery failed instead of an empty list.
func NewVMHTTPServer(reconciler *AutoReconciler, localIP string, port int, dataPlane string, stats DataPlaneSource, containers ContainerLister, gateway GatewaySource, networks ...NetworkLister) *VMHTTPServer {
	// A nil gateway may come as a typed nil pointer, which in an interface is
	// not nil: it is taken as the nil it means.
	if g, ok := gateway.(*dataplane.Gateway); ok && g == nil {
		gateway = nil
	}
	var history *History
	if stats != nil {
		// The path is fixed by the program; no request or user input reaches it.
		snapshot := func() Sample {
			st := stats.Stats()
			s := Sample{In: st.In, Out: st.Out, InBytes: st.InBytes, OutBytes: st.OutBytes,
				Traffic: map[string]TrafficBytes{}, Pairs: map[string]TrafficBytes{}}
			if traffic, ok := stats.(interface {
				Traffic() []dataplane.TrafficView
			}); ok {
				for _, t := range traffic.Traffic() {
					s.Traffic[t.Network] = TrafficBytes{In: t.InBytes, Out: t.OutBytes}
				}
			}
			if gw, ok := gateway.(interface{ View() dataplane.GatewayView }); ok {
				for _, p := range gw.View().Traffic {
					s.Pairs[p.From+"->"+p.To] = TrafficBytes{In: p.InBytes, Out: p.OutBytes}
				}
			}
			return s
		}
		h, err := NewHistory(DefaultHistoryPath, HistoryLimit, HistoryTTL, HistoryInterval, snapshot)
		if err != nil {
			fmt.Printf("[HISTORY] 无法读取历史文件，改用内存: %v\n", err)
			h, _ = NewHistory("", HistoryLimit, HistoryTTL, HistoryInterval, snapshot)
		}
		history = h
	}
	return &VMHTTPServer{
		reconciler: reconciler,
		localIP:    localIP,
		port:       port,
		dataPlane:  dataPlane,
		stats:      stats,
		containers: containers,
		gateway:    gateway,
		network:    NetworkInfoProvider{networks: firstNetworkLister(networks)},
		history:    history,
	}
}

// SetCapture installs the opt-in packet ring. Without one the capture API
// says so, rather than reporting an empty ring that looks like "no traffic".
func (s *VMHTTPServer) SetCapture(ring *capture.Ring) {
	s.capture = ring
}

func firstNetworkLister(networks []NetworkLister) NetworkLister {
	if len(networks) > 0 {
		return networks[0]
	}
	return nil
}

// Start starts the API in a goroutine.
func (s *VMHTTPServer) Start() error {
	mux := http.NewServeMux()

	mux.HandleFunc("/api/docker/subnets", s.handleDockerSubnets)
	mux.HandleFunc("/api/docker/containers", s.handleDockerContainers)
	mux.HandleFunc("/api/desired-state", s.handleDesiredState)
	mux.HandleFunc("/api/reconcile/status", s.handleReconcileStatus)
	mux.HandleFunc("/api/health", s.handleHealth)
	mux.HandleFunc("/api/dataplane/status", s.handleDataplaneStatus)
	mux.HandleFunc("/api/dataplane/history", s.handleDataplaneHistory)
	mux.HandleFunc("/api/dataplane/gateway/reprobe", s.handleGatewayReprobe)
	mux.HandleFunc("/api/capture", s.handleCapture)
	mux.HandleFunc("/api/capture/export", s.handleCaptureExport)

	listenAddr := fmt.Sprintf("%s:%d", s.localIP, s.port)
	s.server = &http.Server{
		Addr:         listenAddr,
		Handler:      s.corsMiddleware(mux),
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 10 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return fmt.Errorf("无法监听 %s: %v", listenAddr, err)
	}

	if s.history != nil {
		go s.history.Run(context.Background())
	}
	go func() {
		fmt.Printf("[VM-HTTP] HTTP API 已启动: http://%s\n", listenAddr)
		if err := s.server.Serve(ln); err != nil && err != http.ErrServerClosed {
			fmt.Printf("[VM-HTTP] HTTP 服务异常: %v\n", err)
		}
	}()
	return nil
}

// corsMiddleware is for the dashboard's reverse proxy.
func (s *VMHTTPServer) corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == "OPTIONS" {
			w.WriteHeader(http.StatusOK)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// handleHealth GET /api/health
func (s *VMHTTPServer) handleHealth(w http.ResponseWriter, r *http.Request) {
	s.writeJSON(w, http.StatusOK, map[string]interface{}{
		"status":    "ok",
		"version":   version,
		"mode":      "service",
		"dataplane": s.dataPlane,
		"time":      time.Now().Format(time.RFC3339),
	})
}

// handleDataplaneStatus GET /api/dataplane/status
func (s *VMHTTPServer) handleDataplaneStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		s.writeError(w, http.StatusMethodNotAllowed, "仅支持 GET 方法")
		return
	}
	if s.stats == nil {
		s.writeError(w, http.StatusNotFound, "该数据面没有计数")
		return
	}
	payload := map[string]interface{}{
		"dataplane": s.dataPlane,
		"stats":     s.stats.Stats(),
		"time":      time.Now().Format(time.RFC3339),
	}
	if stack, ok := s.stats.(interface {
		Destinations() *dataplane.Destinations
		EchoOff() string
		EchoSocket() string
	}); ok {
		payload["destinations"] = stack.Destinations().Prefixes()
		if why := stack.EchoOff(); why != "" {
			payload["echo_relay_off"] = why
		}
		if kind := stack.EchoSocket(); kind != "" {
			payload["echo_socket"] = kind
		}
	}
	if traffic, ok := s.stats.(interface {
		Traffic() []dataplane.TrafficView
	}); ok {
		payload["traffic"] = traffic.Traffic()
	}
	if s.gateway != nil {
		payload["gateway"] = s.gateway.View()
	}
	s.writeJSON(w, http.StatusOK, payload)
}

// handleDataplaneHistory GET /api/dataplane/history: the samples the dashboard
// uses for its rate charts. Older images without the endpoint fall back to
// sampling in the browser.
func (s *VMHTTPServer) handleDataplaneHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		s.writeError(w, http.StatusMethodNotAllowed, "仅支持 GET 方法")
		return
	}
	if s.history == nil {
		s.writeJSON(w, http.StatusOK, historyFile{Samples: []Sample{}})
		return
	}
	s.writeJSON(w, http.StatusOK, s.history.View())
}

// handleCapture GET /api/capture: the state and header events of the
// tunnel netstack's two edges. Read-only: the switch is a desired-state line.
func (s *VMHTTPServer) handleCapture(w http.ResponseWriter, r *http.Request) {
	if s.capture == nil {
		s.writeError(w, http.StatusNotFound, "该数据面没有抓包环")
		return
	}
	s.capture.Handle(w, r)
}

// handleCaptureExport GET /api/capture/export: a classic pcap of that ring.
func (s *VMHTTPServer) handleCaptureExport(w http.ResponseWriter, r *http.Request) {
	if s.capture == nil {
		s.writeError(w, http.StatusNotFound, "该数据面没有抓包环")
		return
	}
	s.capture.HandleExport(w, r)
}

// handleGatewayReprobe POST /api/dataplane/gateway/reprobe
func (s *VMHTTPServer) handleGatewayReprobe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.writeError(w, http.StatusMethodNotAllowed, "仅支持 POST 方法")
		return
	}
	if s.gateway == nil {
		s.writeError(w, http.StatusNotFound, "该数据面没有网桥网关")
		return
	}
	var req struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if r.Body != nil {
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10))
		if err := dec.Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			s.writeError(w, http.StatusBadRequest, "请求体不是合法的 JSON")
			return
		}
	}
	var pairs []dataplane.PairView
	if req.From == "" && req.To == "" {
		for _, pair := range s.gateway.View().Pairs {
			if view, ok := s.gateway.Retest(netip.MustParsePrefix(pair.From), netip.MustParsePrefix(pair.To)); ok {
				pairs = append(pairs, view)
			}
		}
		s.writeJSON(w, http.StatusOK, map[string]any{"ok": true, "pairs": pairs})
		return
	}
	from, fromErr := netip.ParsePrefix(req.From)
	to, toErr := netip.ParsePrefix(req.To)
	if fromErr != nil || toErr != nil || !from.Addr().Is4() || !to.Addr().Is4() {
		s.writeError(w, http.StatusBadRequest, "from 和 to 都要是 IPv4 网段")
		return
	}
	view, ok := s.gateway.Retest(from, to)
	if !ok {
		s.writeError(w, http.StatusNotFound, "这一对网段不在策略里")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true, "pairs": []dataplane.PairView{view}})
}

// containerView is a container of the listing, with the one address the host
// resolves its names to.
type containerView struct {
	dockerapi.Container
	Address string `json:"address"`
}

// handleDockerContainers GET /api/docker/containers
// A failing listing answers ok=false with error, plus the last good listing.
func (s *VMHTTPServer) handleDockerContainers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		s.writeError(w, http.StatusMethodNotAllowed, "仅支持 GET 方法")
		return
	}
	containers := []containerView{}
	payload := map[string]interface{}{
		"time": time.Now().Format(time.RFC3339),
	}
	if s.containers == nil {
		payload["ok"] = false
		payload["error"] = "连接器没有配置 -docker-socket，容器名无从得知"
	} else {
		list, err := s.containers.Containers(r.Context())
		routed := s.routedNetworks()
		for _, c := range list {
			containers = append(containers, containerView{Container: c, Address: addressFor(c.Addresses, routed)})
		}
		payload["ok"] = err == nil
		if err != nil {
			payload["error"] = err.Error()
		}
	}
	payload["containers"] = containers
	s.writeJSON(w, http.StatusOK, payload)
}

// routedNetworks are the networks the host had routed: an address in one of
// them is the one to resolve a name to, of the several a container may have.
func (s *VMHTTPServer) routedNetworks() []*net.IPNet {
	if s.reconciler == nil {
		return nil
	}
	var routed []*net.IPNet
	for _, route := range s.reconciler.DesiredState().Routes {
		if _, network, err := net.ParseCIDR(route.Network); err == nil && network.IP.To4() != nil {
			routed = append(routed, network)
		}
	}
	return routed
}

// addressFor picks the first address in a routed network, or, outside them
// all, the first one; "" for a container that has none.
func addressFor(addresses []string, routed []*net.IPNet) string {
	if len(addresses) == 0 {
		return ""
	}
	for _, addr := range addresses {
		ip := net.ParseIP(addr)
		for _, network := range routed {
			if network.Contains(ip) {
				return addr
			}
		}
	}
	return addresses[0]
}

// handleDockerSubnets returns the Docker bridge networks, for the host's
// subnet discovery: GET /api/docker/subnets
func (s *VMHTTPServer) handleDockerSubnets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		s.writeError(w, http.StatusMethodNotAllowed, "仅支持 GET 方法")
		return
	}
	type SubnetInfo struct {
		Network string `json:"network"`
		Name    string `json:"name"`
		Driver  string `json:"driver"`
		Active  bool   `json:"active"`
	}
	subnets := make([]SubnetInfo, 0)
	bridges, err := s.network.GetDockerBridges()
	if err != nil {
		s.writeJSON(w, http.StatusOK, map[string]interface{}{
			"ok": false, "message": err.Error(), "subnets": subnets,
		})
		return
	}
	for _, b := range bridges {
		_, ipNet, err := net.ParseCIDR(b.Subnet)
		if err != nil {
			if debug {
				fmt.Printf("[VM-HTTP] 跳过非法 CIDR: %s (%s)\n", b.Subnet, b.Name)
			}
			continue
		}
		subnets = append(subnets, SubnetInfo{
			Network: ipNet.String(), Name: b.Name, Driver: "bridge", Active: b.Active,
		})
	}
	s.writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "subnets": subnets})
}

// writeJSON writes a JSON response.
func (s *VMHTTPServer) writeJSON(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.Encode(data)
}

// writeError writes an error response.
func (s *VMHTTPServer) writeError(w http.ResponseWriter, status int, message string) {
	s.writeJSON(w, status, map[string]interface{}{
		"error":   true,
		"message": message,
	})
}
