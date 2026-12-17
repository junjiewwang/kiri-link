// Package dockerapi reads what the host needs to know about the containers and
// networks, through the daemon's socket. It only reads: the calls it makes
// list running containers and networks, and no command or client of docker's
// is needed for it.
package dockerapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// DefaultSocket is where the daemon listens in its own network namespace; the
// connector only reaches it when it is mounted into the container.
const DefaultSocket = "/var/run/docker.sock"

// apiVersion is the oldest whose answer has everything read here.
const apiVersion = "v1.24"

var errNoSocket = errors.New("no docker socket configured")

// Container is a running container as the host sees a name for it.
type Container struct {
	// Name is what `docker run --name` gave it, without the daemon's slash.
	Name string `json:"name"`
	// Service and Project are the Compose labels, "" outside a Compose project.
	Service string `json:"service,omitempty"`
	Project string `json:"project,omitempty"`
	// Addresses are the container's IPv4 addresses, one for each network it is
	// on, in the networks' name order. A container on the host network has
	// none, and the field is left out.
	Addresses []string `json:"addresses,omitempty"`
}

// Client talks to the daemon through its unix socket.
type Client struct {
	socket string
	http   *http.Client
}

// NewClient returns a client of the daemon at socket. Requests do not hang
// past two seconds: a name is looked up while the user waits for it.
func NewClient(socket string) *Client { return newClient(socket, 2*time.Second) }

func newClient(socket string, timeout time.Duration) *Client {
	c := &Client{socket: socket}
	dialer := net.Dialer{Timeout: time.Second}
	c.http = &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, "unix", socket)
			},
		},
		Timeout: timeout,
	}
	return c
}

// Containers lists the running containers.
func (c *Client) Containers(ctx context.Context) ([]Container, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/"+apiVersion+"/containers/json", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("docker socket %s: %w", c.socket, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("docker socket %s: status %d", c.socket, resp.StatusCode)
	}
	// The addresses sit at NetworkSettings.Networks in the listing.
	var raw []struct {
		Names           []string
		State           string
		Labels          map[string]string
		NetworkSettings struct {
			Networks map[string]struct {
				IPAddress string
			}
		}
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, fmt.Errorf("docker socket %s: %w", c.socket, err)
	}
	out := make([]Container, 0, len(raw))
	for _, item := range raw {
		if item.State != "running" || len(item.Names) == 0 {
			continue // gone by now, or never named
		}
		c := Container{
			Name:    strings.TrimPrefix(item.Names[0], "/"),
			Service: item.Labels["com.docker.compose.service"],
			Project: item.Labels["com.docker.compose.project"],
		}
		networks := make([]string, 0, len(item.NetworkSettings.Networks))
		for name := range item.NetworkSettings.Networks {
			networks = append(networks, name)
		}
		sort.Strings(networks)
		for _, name := range networks {
			if ip := net.ParseIP(item.NetworkSettings.Networks[name].IPAddress); ip != nil && ip.To4() != nil {
				c.Addresses = append(c.Addresses, ip.To4().String())
			}
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Network is a Docker network as the host sees it for subnet discovery.
// Subnets are the IPAM config in order, IPv4 and IPv6 alike.
type Network struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Driver  string            `json:"driver"`
	Subnets []string          `json:"subnets,omitempty"`
	Options map[string]string `json:"options,omitempty"`
	Labels  map[string]string `json:"labels,omitempty"`
}

// Networks lists the daemon's networks; it never changes one.
func (c *Client) Networks(ctx context.Context) ([]Network, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/"+apiVersion+"/networks", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("docker socket %s: %w", c.socket, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("docker socket %s: status %d", c.socket, resp.StatusCode)
	}
	var raw []struct {
		ID     string `json:"Id"`
		Name   string `json:"Name"`
		Driver string `json:"Driver"`
		IPAM   struct {
			Config []struct{ Subnet string } `json:"Config"`
		} `json:"IPAM"`
		Options map[string]string `json:"Options"`
		Labels  map[string]string `json:"Labels"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, fmt.Errorf("docker socket %s: %w", c.socket, err)
	}
	out := make([]Network, 0, len(raw))
	for _, item := range raw {
		n := Network{ID: item.ID, Name: item.Name, Driver: item.Driver, Options: item.Options, Labels: item.Labels}
		for _, c := range item.IPAM.Config {
			if c.Subnet != "" {
				n.Subnets = append(n.Subnets, c.Subnet)
			}
		}
		out = append(out, n)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// NetworkInventory is the networks as last listed, for an API that is polled
// far more often than the networks change. A failure keeps the last good list,
// and says why. The larger /networks answer gets a longer timeout than a name.
type NetworkInventory struct {
	client *Client
	ttl    time.Duration

	mu   sync.Mutex
	list []Network
	err  error
	at   time.Time
}

func NewNetworkInventory(socket string, ttl time.Duration) *NetworkInventory {
	if socket == "" {
		return &NetworkInventory{ttl: ttl, err: errNoSocket}
	}
	return &NetworkInventory{client: newClient(socket, 5*time.Second), ttl: ttl}
}

// Networks returns the last listing, renewed when older than the TTL.
func (i *NetworkInventory) Networks(ctx context.Context) (list []Network, err error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.client == nil {
		return nil, i.err
	}
	if i.at.IsZero() || time.Since(i.at) >= i.ttl {
		if list, err := i.client.Networks(ctx); err == nil {
			i.list, i.err = list, nil
		} else {
			i.err = err
		}
		i.at = time.Now()
	}
	return i.list, i.err
}

// Inventory is the containers as last listed, for an API that is polled far
// more often than the containers change. A failure keeps the last good list,
// and says why.
type Inventory struct {
	client *Client
	ttl    time.Duration

	mu   sync.Mutex
	list []Container
	err  error
	at   time.Time
}

// NewInventory returns an inventory of the daemon at socket, listed again only
// when the last listing is older than ttl. No socket, and every listing fails
// with errNoSocket: nothing is mounted, so there are no names to give.
func NewInventory(socket string, ttl time.Duration) *Inventory {
	if socket == "" {
		return &Inventory{ttl: ttl, err: errNoSocket}
	}
	return &Inventory{client: NewClient(socket), ttl: ttl}
}

// Containers returns the last listing, renewed when older than the TTL.
// The containers are those of the last good listing when err is not nil.
func (i *Inventory) Containers(ctx context.Context) (list []Container, err error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.client == nil {
		return nil, i.err // no socket was ever configured
	}
	// At least the TTL, not more than it: with a TTL of zero every call is due,
	// and two readings of the clock one right after the other are often the same.
	if i.at.IsZero() || time.Since(i.at) >= i.ttl {
		if list, err := i.client.Containers(ctx); err == nil {
			i.list, i.err = list, nil // only a good listing replaces the last good one
		} else {
			i.err = err
		}
		i.at = time.Now()
	}
	return i.list, i.err
}
