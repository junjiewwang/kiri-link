package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/junjiewwang/kiri-link/docker/internal/dataplane"
	"github.com/junjiewwang/kiri-link/docker/internal/dockerapi"
	"github.com/junjiewwang/kiri-link/docker/internal/infra"
)

// captureCommands records the external commands a test would have run.
func captureCommands(t *testing.T) *[]string {
	t.Helper()
	var commands []string
	previous := infra.SwapRunner(fakeCommandRunner{func(name string, args ...string) ([]byte, []byte, error) {
		commands = append(commands, strings.Join(append([]string{name}, args...), " "))
		return nil, nil, nil
	}})
	t.Cleanup(func() { infra.SwapRunner(previous) })
	return &commands
}

type fakeCommandRunner struct {
	run func(name string, args ...string) ([]byte, []byte, error)
}

func (r fakeCommandRunner) Run(name string, args ...string) ([]byte, []byte, error) {
	return r.run(name, args...)
}

type fakeSink struct {
	calls [][]string
	err   error
}

func (s *fakeSink) SetDestinations(cidrs []string) error {
	s.calls = append(s.calls, cidrs)
	return s.err
}

func TestReconcilerWithADestinationSinkHandsOverTheDesiredRoutesAndRunsNoCommand(t *testing.T) {
	commands := captureCommands(t)
	sink := &fakeSink{}
	r := NewAutoReconciler(sink, nil)

	if err := r.UpdateDesiredState(DesiredNetworkState{
		Routes: []DesiredRoute{{Network: "172.19.1.2/16"}, {Network: "10.244.0.0/16"}},
	}); err != nil {
		t.Fatal(err)
	}

	if len(sink.calls) != 1 || strings.Join(sink.calls[0], " ") != "10.244.0.0/16 172.19.0.0/16" {
		t.Errorf("the sink got %q; want the desired routes, normalized", sink.calls)
	}
	// No bridge was looked up and nothing was written to iptables: the stack connects to the destinations themselves.
	if len(*commands) != 0 {
		t.Errorf("ran %q", *commands)
	}
	if status := r.Status(); status.LastError != "" || len(status.Unresolved) != 0 {
		t.Errorf("status = %+v", status)
	}

}

func TestReconcilerReportsADestinationItWasGivenAndKeepsTheLastOnes(t *testing.T) {
	dest, err := dataplane.NewDestinations([]string{"10.0.0.0/8"})
	if err != nil {
		t.Fatal(err)
	}
	r := NewAutoReconciler(dest, nil)

	err = r.UpdateDesiredState(DesiredNetworkState{Routes: []DesiredRoute{{Network: "172.19.0.2/16"}, {Network: "fd00::/8"}}})
	if err == nil || r.Status().LastError == "" {
		t.Errorf("an IPv6 route: err = %v, LastError = %q; want the rejected destination reported", err, r.Status().LastError)
	}
	if got := dest.Prefixes(); len(got) != 1 || got[0].String() != "10.0.0.0/8" {
		t.Errorf("destinations = %v; a rejected set changes nothing", got)
	}

	if err = r.UpdateDesiredState(DesiredNetworkState{Routes: []DesiredRoute{{Network: "172.19.0.2/16"}}}); err != nil {
		t.Fatal(err)
	}
	if got := dest.Prefixes(); len(got) != 1 || got[0].String() != "172.19.0.0/16" {
		t.Errorf("destinations = %v, want the masked desired route", got)
	}
	if r.Status().LastError != "" {
		t.Errorf("LastError = %q after a good set", r.Status().LastError)
	}
}

func TestReconcilerWithAFailingSinkReportsIt(t *testing.T) {
	sink := &fakeSink{err: errors.New("boom")}
	r := NewAutoReconciler(sink, nil)

	if err := r.UpdateDesiredState(DesiredNetworkState{Routes: []DesiredRoute{{Network: "172.19.0.2/16"}}}); err == nil {
		t.Error("UpdateDesiredState = nil error; the sink failed")
	}
	if status := r.Status(); !strings.Contains(status.LastError, "boom") {
		t.Errorf("LastError = %q", status.LastError)
	}
}

type fakeDataPlane struct {
	dest   *dataplane.Destinations
	off    string
	socket string
}

func (f *fakeDataPlane) Stats() dataplane.StatsView {
	return dataplane.StatsView{In: 12, Out: 10, TCPSessions: 2, EchoRelayed: 1}
}
func (f *fakeDataPlane) Destinations() *dataplane.Destinations { return f.dest }
func (f *fakeDataPlane) EchoOff() string                       { return f.off }
func (f *fakeDataPlane) EchoSocket() string                    { return f.socket }

func getJSON(t *testing.T, h http.HandlerFunc, method, path string) (int, map[string]interface{}) {
	t.Helper()
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(method, path, nil))
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("%s %s: %q is not JSON: %v", method, path, rec.Body.String(), err)
	}
	return rec.Code, body
}

func TestDataplaneStatusReportsCountersAndDestinations(t *testing.T) {
	dest, err := dataplane.NewDestinations([]string{"172.19.0.0/16"})
	if err != nil {
		t.Fatal(err)
	}
	s := NewVMHTTPServer(nil, "127.0.0.1", 0, dataplane.NameNetstack, &fakeDataPlane{dest: dest, off: "no ICMP socket"}, nil, nil)

	code, body := getJSON(t, s.handleDataplaneStatus, http.MethodGet, "/api/dataplane/status")

	if code != http.StatusOK || body["dataplane"] != "netstack" {
		t.Fatalf("status %d, body %v", code, body)
	}
	stats, _ := body["stats"].(map[string]interface{})
	if stats["in"] != float64(12) || stats["tcp_sessions"] != float64(2) || stats["echo_relayed"] != float64(1) {
		t.Errorf("stats = %v", stats)
	}
	if dests, _ := body["destinations"].([]interface{}); len(dests) != 1 || dests[0] != "172.19.0.0/16" {
		t.Errorf("destinations = %v", body["destinations"])
	}
	if body["echo_relay_off"] != "no ICMP socket" {
		t.Errorf("echo_relay_off = %v", body["echo_relay_off"])
	}
	if code, body := getJSON(t, s.handleDataplaneStatus, http.MethodPost, "/api/dataplane/status"); code != http.StatusMethodNotAllowed {
		t.Errorf("POST = %d %v", code, body)
	}
}

// On the VM pings were answered, and the status said echo was off: the
// socket's kind had been taken for why it is off.
func TestDataplaneStatusNamesTheEchoSocketWhenPingsAreRelayed(t *testing.T) {
	dest, err := dataplane.NewDestinations(nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewVMHTTPServer(nil, "127.0.0.1", 0, dataplane.NameNetstack, &fakeDataPlane{dest: dest, socket: "ping"}, nil, nil)

	_, body := getJSON(t, s.handleDataplaneStatus, http.MethodGet, "/api/dataplane/status")
	if body["echo_socket"] != "ping" {
		t.Errorf("echo_socket = %v, want ping", body["echo_socket"])
	}
	if _, off := body["echo_relay_off"]; off {
		t.Errorf("echo_relay_off = %v with pings relayed", body["echo_relay_off"])
	}
}

func TestDataplaneStatusWithoutCountersIsNotFound(t *testing.T) {
	s := NewVMHTTPServer(nil, "127.0.0.1", 0, "legacy", nil, nil, nil)

	if code, _ := getJSON(t, s.handleDataplaneStatus, http.MethodGet, "/api/dataplane/status"); code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", code, http.StatusNotFound)
	}
}

func TestHealthNamesTheDataPlane(t *testing.T) {
	s := NewVMHTTPServer(nil, "127.0.0.1", 0, dataplane.NameNetstack, nil, nil, nil)

	_, body := getJSON(t, s.handleHealth, http.MethodGet, "/api/health")
	if body["status"] != "ok" || body["dataplane"] != "netstack" || body["mode"] != "service" {
		t.Errorf("health = %v", body)
	}
}

type fakeLister struct {
	list []dockerapi.Container
	err  error
}

func (f *fakeLister) Containers(context.Context) ([]dockerapi.Container, error) { return f.list, f.err }

func TestDockerContainersGivesTheListerSListing(t *testing.T) {
	lister := &fakeLister{list: []dockerapi.Container{
		{Name: "db", Addresses: []string{"172.17.0.3"}},
		{Name: "shop-api-1", Service: "api", Project: "shop", Addresses: []string{"172.19.0.2", "172.20.0.5"}},
		{Name: "on-host"},
	}}
	s := NewVMHTTPServer(nil, "127.0.0.1", 0, dataplane.NameNetstack, nil, lister, nil)

	code, body := getJSON(t, s.handleDockerContainers, http.MethodGet, "/api/docker/containers")
	if code != http.StatusOK || body["ok"] != true {
		t.Fatalf("status %d, body %v", code, body)
	}
	got, _ := body["containers"].([]interface{})
	if len(got) != 3 {
		t.Fatalf("containers = %v; want three", body["containers"])
	}
	first, _ := got[0].(map[string]interface{})
	second, _ := got[1].(map[string]interface{})
	last, _ := got[2].(map[string]interface{})
	if first["name"] != "db" || len(first["addresses"].([]interface{})) != 1 || first["address"] != "172.17.0.3" {
		t.Errorf("first = %v", first)
	}
	if second["name"] != "shop-api-1" || second["service"] != "api" || second["project"] != "shop" || len(second["addresses"].([]interface{})) != 2 {
		t.Errorf("second = %v", second)
	}
	if last["name"] != "on-host" || last["addresses"] != nil {
		t.Errorf("a container on the host network: %v; want the addresses left out", last)
	}
}

// Of the addresses a container has on several networks, the one in a network
// the host routed is the one its name goes to.
func TestDockerContainersResolvesToTheAddressInTheRoutedNetwork(t *testing.T) {
	lister := &fakeLister{list: []dockerapi.Container{
		{Name: "shop-api-1", Addresses: []string{"172.19.0.2", "172.20.0.5"}},
		{Name: "stray", Addresses: []string{"192.168.99.5", "10.9.8.7"}},
		{Name: "on-host"},
	}}
	// No reconciler: nothing is routed, and the first address stands.
	s := NewVMHTTPServer(nil, "127.0.0.1", 0, dataplane.NameNetstack, nil, lister, nil)
	if got := addressesOf(t, s); got["shop-api-1"] != "172.19.0.2" || got["stray"] != "192.168.99.5" || got["on-host"] != "" {
		t.Errorf("without routed networks: %v", got)
	}

	reconciler := NewAutoReconciler(&fakeSink{}, nil)
	if err := reconciler.UpdateDesiredState(DesiredNetworkState{Routes: []DesiredRoute{{Network: "172.20.0.0/16"}, {Network: "10.9.0.0/16"}, {Network: "fd00::/8"}}}); err != nil {
		t.Fatal(err)
	}
	s = NewVMHTTPServer(nil, "127.0.0.1", 0, dataplane.NameNetstack, nil, nil, nil)
	s.reconciler, s.containers = reconciler, lister
	if got := addressesOf(t, s); got["shop-api-1"] != "172.20.0.5" || got["stray"] != "10.9.8.7" || got["on-host"] != "" {
		t.Errorf("with routed networks: %v; want the address in one of them, else the first", got)
	}
}

func addressesOf(t *testing.T, s *VMHTTPServer) map[string]string {
	t.Helper()
	_, body := getJSON(t, s.handleDockerContainers, http.MethodGet, "/api/docker/containers")
	got := map[string]string{}
	for _, item := range body["containers"].([]interface{}) {
		c := item.(map[string]interface{})
		address, _ := c["address"].(string)
		got[c["name"].(string)] = address
	}
	return got
}

func TestDockerContainersSaysWhyWhenTheDaemonFails(t *testing.T) {
	s := NewVMHTTPServer(nil, "127.0.0.1", 0, dataplane.NameNetstack, nil,
		&fakeLister{list: []dockerapi.Container{{Name: "db", Addresses: []string{"172.17.0.3"}}}, err: errors.New("docker socket /var/run/docker.sock: refused")}, nil)

	_, body := getJSON(t, s.handleDockerContainers, http.MethodGet, "/api/docker/containers")
	if err, _ := body["error"].(string); body["ok"] != false || !strings.Contains(err, "refused") || len(body["containers"].([]interface{})) != 1 {
		t.Errorf("body = %v; want ok false, the error, and still the last good listing", body)
	}
	if code, _ := getJSON(t, s.handleDockerContainers, http.MethodPost, "/api/docker/containers"); code != http.StatusMethodNotAllowed {
		t.Errorf("POST = %d, want %d", code, http.StatusMethodNotAllowed)
	}
}

func TestDockerContainersWithoutAListerSaysSo(t *testing.T) {
	s := NewVMHTTPServer(nil, "127.0.0.1", 0, dataplane.NameNetstack, nil, nil, nil)

	_, body := getJSON(t, s.handleDockerContainers, http.MethodGet, "/api/docker/containers")
	if body["ok"] != false || body["error"] == nil || body["containers"] == nil {
		t.Errorf("body = %v; want ok false, an error, and an empty listing", body)
	}
}

type fakeNetworkLister struct {
	list []dockerapi.Network
	err  error
}

func (f *fakeNetworkLister) Networks(context.Context) ([]dockerapi.Network, error) {
	return f.list, f.err
}

func fakeHostInterfaces(ifaces ...dataplane.Interface) func() ([]dataplane.Interface, error) {
	return func() ([]dataplane.Interface, error) { return ifaces, nil }
}

func TestGetDockerBridgesUsesTheSocketAndHostInterfaceAddresses(t *testing.T) {
	n := &NetworkInfoProvider{
		networks: &fakeNetworkLister{list: []dockerapi.Network{
			{ID: "a", Name: "shop_default", Driver: "bridge", Subnets: []string{"172.18.0.0/16"}},
			{ID: "b", Name: "idle_default", Driver: "bridge", Subnets: []string{"172.20.0.0/16"}},
			{ID: "c", Name: "dual_default", Driver: "bridge", Subnets: []string{"2001:db8::/64", "172.21.0.0/16"},
				Options: map[string]string{"com.docker.network.bridge.name": "br-custom"}},
			{ID: "d", Name: "host", Driver: "host"},
		}},
		interfaces: fakeHostInterfaces(
			dataplane.Interface{Name: "kiri1", Address: netip.MustParsePrefix("172.18.0.1/16")},
			dataplane.Interface{Name: "kiri4", Address: netip.MustParsePrefix("172.21.0.1/16")},
		),
	}
	bridges, err := n.GetDockerBridges()
	if err != nil {
		t.Fatal(err)
	}
	if len(bridges) != 3 {
		t.Fatalf("bridges = %+v; want three bridge networks, host driver left out", bridges)
	}
	if bridges[0].Subnet != "172.18.0.0/16" || !bridges[0].Active || bridges[0].Name != "kiri1" || bridges[0].Interface != "kiri1" {
		t.Errorf("shop = %+v; want the real host interface, not br-<id>", bridges[0])
	}
	if bridges[1].Subnet != "172.20.0.0/16" || bridges[1].Active || bridges[1].Name != "idle_default" || bridges[1].Interface != "" {
		t.Errorf("idle = %+v; want an inactive network still reported", bridges[1])
	}
	if bridges[2].Subnet != "172.21.0.0/16" || !bridges[2].Active || bridges[2].Name != "br-custom" {
		t.Errorf("dual = %+v; want the first IPv4 CIDR and the named bridge", bridges[2])
	}
}

func TestDockerSubnetsAnswersBridgesAndWhyDiscoveryFailed(t *testing.T) {
	lister := &fakeNetworkLister{list: []dockerapi.Network{
		{ID: "a", Name: "shop_default", Driver: "bridge", Subnets: []string{"172.18.0.0/16"}},
		{ID: "b", Name: "idle_default", Driver: "bridge", Subnets: []string{"172.20.0.0/16"}},
	}}
	s := NewVMHTTPServer(nil, "127.0.0.1", 0, dataplane.NameNetstack, nil, nil, nil, lister)
	s.network.interfaces = fakeHostInterfaces(dataplane.Interface{
		Name: "kiri1", Address: netip.MustParsePrefix("172.18.0.1/16"),
	})
	_, body := getJSON(t, s.handleDockerSubnets, http.MethodGet, "/api/docker/subnets")
	subnets, _ := body["subnets"].([]interface{})
	if body["ok"] != true || len(subnets) != 2 {
		t.Fatalf("body = %v; want both bridge networks", body)
	}
	first, _ := subnets[0].(map[string]interface{})
	second, _ := subnets[1].(map[string]interface{})
	if first["network"] != "172.18.0.0/16" || first["name"] != "kiri1" || first["active"] != true ||
		second["network"] != "172.20.0.0/16" || second["name"] != "idle_default" || second["active"] != false {
		t.Errorf("subnets = %v; want the interface name and the inactive network", subnets)
	}

	// An empty answer is a list, not a null, and the reason is visible.
	lister.list = nil
	_, body = getJSON(t, s.handleDockerSubnets, http.MethodGet, "/api/docker/subnets")
	if body["ok"] != true || body["subnets"] == nil {
		t.Errorf("empty body = %v; want ok true and an empty list", body)
	}
	lister.err = errors.New("docker socket: refused")
	_, body = getJSON(t, s.handleDockerSubnets, http.MethodGet, "/api/docker/subnets")
	if body["ok"] != false || body["message"] != "docker socket: refused" || body["subnets"] == nil {
		t.Errorf("failed body = %v; want ok false, the reason and an empty list", body)
	}

	without := NewVMHTTPServer(nil, "127.0.0.1", 0, dataplane.NameNetstack, nil, nil, nil)
	_, body = getJSON(t, without.handleDockerSubnets, http.MethodGet, "/api/docker/subnets")
	if body["ok"] != false || body["message"] == nil {
		t.Errorf("without a socket = %v; want ok false and a reason", body)
	}
}
