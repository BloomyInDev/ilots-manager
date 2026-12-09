package config

import (
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

const (
	Domain   = "domain"
	PortPool = "port_pool"
	IPPool   = "ip_pool"

	// LeaseWake hands a pool address out on wake and takes it back on sleep; LeasePermanent keeps it.
	LeaseWake      = "wake"
	LeasePermanent = "permanent"

	// DefaultGamePort is Archipelago's: a client given no port uses it.
	DefaultGamePort = 38281

	// maxPoolSize keeps an IPv6 range from expanding into millions of addresses.
	maxPoolSize = 1024
)

// Entrypoint is one way players reach rooms; see docs/architecture/overview.md.
type Entrypoint struct {
	Type string
	Name string
	// Label is what room owners see when they pick entry points.
	Label string
	// Default: new rooms start with it on, and so do rooms that never chose.
	Default bool
	// Domain: Host holds "{room}", matched against the Host header; Listen is where traffic arrives.
	Host       string
	Listen     string
	PublicPort int
	// Port pool: one listener per port on ListenIP; players type PublicHost and the public port.
	ListenIP    string
	PublicHost  string
	Ports       []int
	PublicPorts []int
	// IP pool: one listener per IP, all on Port.
	IPs   []netip.Addr
	Port  int
	Lease string
	// TLS: a proxy in front terminates TLS, so addresses are shown as wss://. The Archipelago client
	// tries ws:// on an address without a scheme and never falls back to wss:// on an HTTP error.
	TLS bool
}

func (e Entrypoint) Pool() bool { return e.Type != Domain }

// Slots names the pool's addresses as leases store them: ports, or IPs.
func (e Entrypoint) Slots() []string {
	var out []string
	for _, p := range e.Ports {
		out = append(out, strconv.Itoa(p))
	}
	for _, ip := range e.IPs {
		out = append(out, ip.String())
	}
	return out
}

func defaultEntrypoints() []Entrypoint {
	ports := make([]int, 0, 100)
	for p := DefaultGamePort; p < DefaultGamePort+100; p++ {
		ports = append(ports, p)
	}
	return []Entrypoint{{Type: PortPool, Name: "default", Label: "Port pool", Default: true, ListenIP: "0.0.0.0",
		PublicHost: "localhost", Ports: ports, Lease: LeasePermanent}}
}

type rawEntrypoint struct {
	Type        string  `yaml:"type"`
	Name        string  `yaml:"name"`
	Label       string  `yaml:"label"`
	Default     *bool   `yaml:"default"`
	Host        string  `yaml:"host"`
	Listen      string  `yaml:"listen"`
	PublicPort  int     `yaml:"public_port"`
	ListenIP    string  `yaml:"listen_ip"`
	PublicHost  string  `yaml:"public_host"`
	Ports       portSet `yaml:"ports"`
	PublicPorts portSet `yaml:"public_ports"`
	IPs         ipSet   `yaml:"ips"`
	Port        int     `yaml:"port"`
	Lease       string  `yaml:"lease"`
	TLS         bool    `yaml:"tls"`
}

// portSet reads `{from: 1, to: 9}`, `[1, 5, 9]` or "1-9".
type portSet []int

func (p *portSet) UnmarshalYAML(n *yaml.Node) error {
	var ports []int
	switch n.Kind {
	case yaml.SequenceNode:
		if err := n.Decode(&ports); err != nil {
			return err
		}
	case yaml.MappingNode:
		var r struct{ From, To int }
		if err := n.Decode(&r); err != nil {
			return err
		}
		ports = portRangeList(r.From, r.To)
	default:
		lo, hi, ok := strings.Cut(n.Value, "-")
		from, err1 := strconv.Atoi(strings.TrimSpace(lo))
		to, err2 := strconv.Atoi(strings.TrimSpace(hi))
		if !ok || err1 != nil || err2 != nil {
			return fmt.Errorf("line %d: ports are {from, to}, a list or \"from-to\"", n.Line)
		}
		ports = portRangeList(from, to)
	}
	if len(ports) == 0 || len(ports) > maxPoolSize {
		return fmt.Errorf("line %d: a pool holds 1 to %d ports", n.Line, maxPoolSize)
	}
	for _, port := range ports {
		if port < 1 || port > 65535 {
			return fmt.Errorf("line %d: port %d out of range", n.Line, port)
		}
	}
	*p = ports
	return nil
}

func portRangeList(from, to int) []int {
	if from > to || to-from >= maxPoolSize {
		return nil
	}
	var out []int
	for port := from; port <= to; port++ {
		out = append(out, port)
	}
	return out
}

// ipSet reads a list of IPs, a CIDR or "first-last".
type ipSet []netip.Addr

func (s *ipSet) UnmarshalYAML(n *yaml.Node) error {
	var items []string
	if n.Kind == yaml.SequenceNode {
		if err := n.Decode(&items); err != nil {
			return err
		}
	} else {
		items = []string{n.Value}
	}
	var out []netip.Addr
	for _, item := range items {
		addrs, err := expandIPs(strings.TrimSpace(item))
		if err != nil {
			return fmt.Errorf("line %d: %w", n.Line, err)
		}
		out = append(out, addrs...)
		if len(out) > maxPoolSize {
			return fmt.Errorf("line %d: a pool holds at most %d IPs", n.Line, maxPoolSize)
		}
	}
	*s = out
	return nil
}

func expandIPs(item string) ([]netip.Addr, error) {
	if prefix, err := netip.ParsePrefix(item); err == nil {
		prefix = prefix.Masked()
		if prefix.Addr().BitLen()-prefix.Bits() > 10 {
			return nil, fmt.Errorf("%s holds more than %d IPs", item, maxPoolSize)
		}
		var out []netip.Addr
		for a := prefix.Addr(); prefix.Contains(a); a = a.Next() {
			out = append(out, a)
		}
		return out, nil
	}
	if lo, hi, ok := strings.Cut(item, "-"); ok {
		first, err1 := netip.ParseAddr(strings.TrimSpace(lo))
		last, err2 := netip.ParseAddr(strings.TrimSpace(hi))
		if err1 != nil || err2 != nil || first.Is4() != last.Is4() || last.Less(first) {
			return nil, fmt.Errorf("bad IP range %q", item)
		}
		var out []netip.Addr
		for a := first; !last.Less(a); a = a.Next() {
			if out = append(out, a); len(out) > maxPoolSize {
				return nil, fmt.Errorf("%s holds more than %d IPs", item, maxPoolSize)
			}
		}
		return out, nil
	}
	a, err := netip.ParseAddr(item)
	if err != nil {
		return nil, fmt.Errorf("bad IP %q", item)
	}
	return []netip.Addr{a}, nil
}

func parseEntrypoints(raws []rawEntrypoint) ([]Entrypoint, error) {
	if len(raws) == 0 {
		return defaultEntrypoints(), nil
	}
	var out []Entrypoint
	seen := map[string]bool{}
	for i, r := range raws {
		e := Entrypoint{Type: r.Type, Name: r.Name, Label: strings.TrimSpace(r.Label), Default: r.Default == nil || *r.Default,
			Host: r.Host, Listen: r.Listen, PublicPort: r.PublicPort,
			ListenIP: r.ListenIP, PublicHost: r.PublicHost, Ports: r.Ports, PublicPorts: r.PublicPorts,
			IPs: r.IPs, Port: r.Port, Lease: r.Lease, TLS: r.TLS}
		if e.Name == "" {
			e.Name = e.Type
		}
		where := fmt.Sprintf("entrypoints[%d] (%s)", i, e.Name)
		if seen[e.Name] {
			return nil, fmt.Errorf("%s: two entry points share this name", where)
		}
		seen[e.Name] = true
		if err := e.validate(); err != nil {
			return nil, fmt.Errorf("%s: %w", where, err)
		}
		out = append(out, e)
	}
	return out, nil
}

func (e *Entrypoint) validate() error {
	if e.Label == "" {
		return errors.New("label is required: room owners pick entry points by it")
	}
	if e.Pool() {
		switch e.Lease {
		case "":
			e.Lease = LeaseWake
		case LeaseWake, LeasePermanent:
		default:
			return fmt.Errorf("lease is %s or %s", LeaseWake, LeasePermanent)
		}
	}
	switch e.Type {
	case Domain:
		if strings.Count(e.Host, "{room}") != 1 {
			return errors.New(`host needs "{room}" once, as in "{room}.ap.example.org"`)
		}
		if e.Listen == "" {
			return errors.New("listen is required, such as 127.0.0.1:9000")
		}
		if e.PublicPort == 0 {
			e.PublicPort = DefaultGamePort
		}
	case PortPool:
		if e.PublicHost == "" || len(e.Ports) == 0 {
			return errors.New("public_host and ports are required")
		}
		if e.ListenIP == "" {
			e.ListenIP = "0.0.0.0"
		}
		if e.PublicPorts != nil && len(e.PublicPorts) != len(e.Ports) {
			return errors.New("public_ports must list as many ports as ports")
		}
		if hasDuplicate(e.Ports) {
			return errors.New("ports lists a port twice")
		}
	case IPPool:
		if len(e.IPs) == 0 {
			return errors.New("ips is required")
		}
		if hasDuplicate(e.IPs) {
			return errors.New("ips lists an IP twice")
		}
		if e.Port == 0 {
			e.Port = DefaultGamePort
		}
	default:
		return fmt.Errorf("type is %s, %s or %s", Domain, PortPool, IPPool)
	}
	return nil
}

func hasDuplicate[T comparable](items []T) bool {
	seen := map[T]bool{}
	for _, it := range items {
		if seen[it] {
			return true
		}
		seen[it] = true
	}
	return false
}

// Summary is one entry point on a line, as `config print` shows it.
func (e Entrypoint) Summary() string {
	if e.TLS {
		return e.describeType() + ", shown as wss://"
	}
	return e.describeType()
}

func (e Entrypoint) describeType() string {
	switch e.Type {
	case Domain:
		return fmt.Sprintf("domain %s on %s, public port %d", e.Host, e.Listen, e.PublicPort)
	case PortPool:
		return fmt.Sprintf("port_pool %s: %d ports on %s, shown as %s, lease %s", e.Name, len(e.Ports), e.ListenIP,
			e.PublicHost, e.Lease)
	}
	return fmt.Sprintf("ip_pool %s: %d IPs on port %d, lease %s", e.Name, len(e.IPs), e.Port, e.Lease)
}
