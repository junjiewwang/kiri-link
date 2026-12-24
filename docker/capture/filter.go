package capture

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"
)

// A small tcpdump-like filter language. It is compiled once into predicates
// over a packet's Meta and evaluated in user space, so no BPF bytecode, no
// expression evaluation at run time and no payload inspection. Both ends
// compile the same expression, so host and VM keep the same packets.
//
//	expr := or
//	or   := and ('or' and)*
//	and  := term ('and' term)*
//	term := '(' expr ')' | 'not' term | 'src'/'dst' qualifier | primitive
//	primitive := 'ip' | 'tcp' | 'udp' | 'icmp' | 'proto' N
//	           | 'host' IP | 'net' CIDR | 'port' N
//
// "and" may be left out between terms (tcpdump accepts "tcp port 80" too).
// An empty expression matches everything.
const (
	maxFilterLen   = 256
	maxFilterDepth = 8
)

type predicate func(Meta) bool

// Filter is an immutable compiled expression. Its zero value matches all.
type Filter struct {
	expr string
	root predicate
}

// Matches says whether a packet's headers pass the expression.
func (f *Filter) Matches(m Meta) bool {
	return f == nil || f.root == nil || f.root(m)
}

func (f *Filter) String() string {
	if f == nil {
		return ""
	}
	return f.expr
}

// ParseFilter compiles a filter expression, reporting a readable error at
// the point that fails. Both connectors use it to validate at the switch,
// not per packet.
func ParseFilter(expr string) (*Filter, error) {
	expr = strings.TrimSpace(expr)
	if len(expr) > maxFilterLen {
		return nil, fmt.Errorf("抓包表达式最长 %d 字节", maxFilterLen)
	}
	if expr == "" {
		return &Filter{}, nil
	}
	p := &filterParser{tokens: strings.Fields(strings.NewReplacer("(", " ( ", ")", " ) ").Replace(expr))}
	root, err := p.parseOr(0)
	if err != nil {
		return nil, err
	}
	if p.more() {
		return nil, fmt.Errorf("表达式多余的 %q", p.peek())
	}
	return &Filter{expr: expr, root: root}, nil
}

type filterParser struct {
	tokens []string
	at     int
}

func (p *filterParser) more() bool   { return p.at < len(p.tokens) }
func (p *filterParser) peek() string { return p.tokens[p.at] }
func (p *filterParser) take() string {
	t := p.tokens[p.at]
	p.at++
	return t
}

func (p *filterParser) parseOr(depth int) (predicate, error) {
	if depth > maxFilterDepth {
		return nil, fmt.Errorf("表达式嵌套过深（最多 %d 层）", maxFilterDepth)
	}
	left, err := p.parseAnd(depth)
	if err != nil {
		return nil, err
	}
	for p.more() && p.peek() == "or" {
		p.take()
		right, err := p.parseAnd(depth)
		if err != nil {
			return nil, err
		}
		prev := left
		left = func(m Meta) bool { return prev(m) || right(m) }
	}
	return left, nil
}

func (p *filterParser) parseAnd(depth int) (predicate, error) {
	left, err := p.parseTerm(depth)
	if err != nil {
		return nil, err
	}
	for p.more() && p.peek() != "or" && p.peek() != ")" {
		if p.peek() == "and" {
			p.take()
		} // tcpdump's implicit AND: "tcp port 80"
		right, err := p.parseTerm(depth)
		if err != nil {
			return nil, err
		}
		prev := left
		left = func(m Meta) bool { return prev(m) && right(m) }
	}
	return left, nil
}

func (p *filterParser) parseTerm(depth int) (predicate, error) {
	if !p.more() {
		return nil, fmt.Errorf("表达式不完整")
	}
	switch tok := p.take(); tok {
	case "(":
		inner, err := p.parseOr(depth + 1)
		if err != nil {
			return nil, err
		}
		if !p.more() || p.take() != ")" {
			return nil, fmt.Errorf("缺少右括号")
		}
		return inner, nil
	case ")":
		return nil, fmt.Errorf("多余的右括号")
	case "not":
		inner, err := p.parseTerm(depth)
		if err != nil {
			return nil, err
		}
		return func(m Meta) bool { return !inner(m) }, nil
	case "src", "dst":
		return p.parseQualified(tok)
	default:
		return p.parsePrimitive(tok, "")
	}
}

func (p *filterParser) parseQualified(dir string) (predicate, error) {
	if !p.more() {
		return nil, fmt.Errorf("%s 后面缺少 host / net / port", dir)
	}
	return p.parsePrimitive(p.take(), dir)
}

func (p *filterParser) parsePrimitive(word, dir string) (predicate, error) {
	switch word {
	case "ip":
		return func(m Meta) bool { return m.Src != "" }, nil
	case "tcp", "udp", "icmp":
		want := strings.ToUpper(word)
		return func(m Meta) bool { return m.Protocol == want }, nil
	case "proto":
		n, err := p.number("proto")
		if err != nil {
			return nil, err
		}
		return func(m Meta) bool { return protocolNumber(m.Protocol) == n }, nil
	case "host":
		raw, err := p.argument("host")
		if err != nil {
			return nil, err
		}
		addr, err := netip.ParseAddr(raw)
		if err != nil || !addr.Is4() {
			return nil, fmt.Errorf("host %q 不是 IPv4 地址", raw)
		}
		ip := addr.String()
		return addressMatch(dir, func(metaIP string) bool { return metaIP == ip }), nil
	case "net":
		raw, err := p.argument("net")
		if err != nil {
			return nil, err
		}
		prefix, err := netip.ParsePrefix(raw)
		if err != nil || !prefix.Addr().Is4() {
			return nil, fmt.Errorf("net %q 不是 IPv4 网段", raw)
		}
		prefix = prefix.Masked()
		return addressMatch(dir, func(ip string) bool {
			a, err := netip.ParseAddr(ip)
			return err == nil && prefix.Contains(a)
		}), nil
	case "port":
		n, err := p.number("port")
		if err != nil {
			return nil, err
		}
		return portMatch(dir, n), nil
	default:
		return nil, fmt.Errorf("不认识的关键字 %q（可用：ip tcp udp icmp proto host net port src dst and or not）", word)
	}
}

func (p *filterParser) argument(word string) (string, error) {
	if !p.more() {
		return "", fmt.Errorf("%s 后面缺少参数", word)
	}
	return p.take(), nil
}

func (p *filterParser) number(word string) (int, error) {
	raw, err := p.argument(word)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 || n > 65535 {
		return 0, fmt.Errorf("%s %q 不是 0..65535 的整数", word, raw)
	}
	return n, nil
}

func addressMatch(dir string, match func(string) bool) predicate {
	switch dir {
	case "src":
		return func(m Meta) bool { return match(m.Src) }
	case "dst":
		return func(m Meta) bool { return match(m.Dst) }
	default:
		return func(m Meta) bool { return match(m.Src) || match(m.Dst) }
	}
}

func portMatch(dir string, n int) predicate {
	switch dir {
	case "src":
		return func(m Meta) bool { return m.SrcPort == n }
	case "dst":
		return func(m Meta) bool { return m.DstPort == n }
	default:
		return func(m Meta) bool { return m.SrcPort == n || m.DstPort == n }
	}
}

func protocolNumber(name string) int {
	switch name {
	case "ICMP":
		return 1
	case "TCP":
		return 6
	case "UDP":
		return 17
	}
	if strings.HasPrefix(name, "Protocol-") {
		n, _ := strconv.Atoi(strings.TrimPrefix(name, "Protocol-"))
		return n
	}
	return -1
}
