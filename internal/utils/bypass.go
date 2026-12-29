package utils

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// bypassDNSServers are public resolvers used when the system hosts file cannot
// be trusted (e.g. hosts mode points intercepted domains at 127.0.0.1).
// Go's own resolver always consults the hosts file on Windows, so queries are
// sent directly to these servers instead.
var bypassDNSServers = []string{
	"223.5.5.5",
	"119.29.29.29",
	"1.1.1.1",
	"8.8.8.8",
}

type dohEndpoint struct {
	ip         string
	serverName string
	path       string
}

// DoH endpoints are queried first: a local accelerator / DNS filter that
// rewrites UDP/53 answers (including returning 127.0.0.1 because of our hosts
// entries) cannot tamper with these HTTPS queries.
var dohEndpoints = []dohEndpoint{
	{"223.5.5.5", "223.5.5.5", "/resolve?name=%s&type=A"},
	{"1.12.12.12", "doh.pub", "/dns-query?name=%s&type=A"},
	{"1.1.1.1", "cloudflare-dns.com", "/dns-query?name=%s&type=A"},
	{"8.8.8.8", "dns.google", "/resolve?name=%s&type=A"},
}

type dnsQueryResult struct {
	ips []net.IP
	ttl time.Duration
	err error
}

type cachedRealIPs struct {
	ips    []net.IP
	expire time.Time
}

var realIPCache sync.Map // map[string]cachedRealIPs

// ResolveRealIPs resolves a hostname without consulting the system hosts file.
func ResolveRealIPs(ctx context.Context, host string) ([]net.IP, error) {
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if ip := net.ParseIP(host); ip != nil {
		return []net.IP{ip}, nil
	}
	if host == "" {
		return nil, errors.New("empty host")
	}

	if value, ok := realIPCache.Load(host); ok {
		entry := value.(cachedRealIPs)
		if time.Now().Before(entry.expire) {
			return entry.ips, nil
		}
		realIPCache.Delete(host)
	}

	ips, ttl, err := resolveViaDoH(ctx, host)
	if err != nil {
		ips, ttl, err = resolveViaUDP(ctx, host)
	}
	if err != nil {
		return nil, fmt.Errorf("resolve %s bypassing hosts: %w", host, err)
	}
	if ttl < 30*time.Second {
		ttl = 30 * time.Second
	}
	if ttl > 10*time.Minute {
		ttl = 10 * time.Minute
	}
	realIPCache.Store(host, cachedRealIPs{
		ips:    ips,
		expire: time.Now().Add(ttl),
	})
	return ips, nil
}

func isUsableRealIP(ip net.IP) bool {
	ip4 := ip.To4()
	if ip4 == nil {
		return false
	}
	if ip.IsLoopback() || ip.IsUnspecified() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsMulticast() {
		return false
	}
	// Clash TUN fake-ip range.
	if ip4[0] == 198 && (ip4[1] == 18 || ip4[1] == 19) {
		return false
	}
	return true
}

func filterUsableIPs(ips []net.IP) []net.IP {
	seen := make(map[string]bool, len(ips))
	var result []net.IP
	for _, ip := range ips {
		if !isUsableRealIP(ip) {
			continue
		}
		key := ip.String()
		if seen[key] {
			continue
		}
		seen[key] = true
		result = append(result, ip.To4())
	}
	return result
}

func resolveViaDoH(ctx context.Context, host string) ([]net.IP, time.Duration, error) {
	queryCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	results := make(chan dnsQueryResult, len(dohEndpoints))
	for _, endpoint := range dohEndpoints {
		go func(endpoint dohEndpoint) {
			ips, ttl, err := queryDoH(queryCtx, endpoint, host)
			results <- dnsQueryResult{ips: ips, ttl: ttl, err: err}
		}(endpoint)
	}
	var lastErr error
	for range dohEndpoints {
		result := <-results
		if result.err == nil && len(result.ips) > 0 {
			cancel()
			return result.ips, result.ttl, nil
		}
		if result.err != nil {
			lastErr = result.err
		}
	}
	if lastErr == nil {
		lastErr = errors.New("no usable A records from DoH")
	}
	return nil, 0, lastErr
}

func queryDoH(ctx context.Context, endpoint dohEndpoint, host string) ([]net.IP, time.Duration, error) {
	target := "https://" + endpoint.serverName + fmt.Sprintf(endpoint.path, url.QueryEscape(host))
	dialer := &net.Dialer{Timeout: 4 * time.Second}
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, net.JoinHostPort(endpoint.ip, "443"))
		},
		TLSClientConfig:   &tls.Config{ServerName: endpoint.serverName},
		ForceAttemptHTTP2: true,
		DisableKeepAlives: true,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/dns-json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, 0, fmt.Errorf("DoH HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Status int `json:"Status"`
		Answer []struct {
			Type int    `json:"type"`
			TTL  int    `json:"TTL"`
			Data string `json:"data"`
		} `json:"Answer"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return nil, 0, err
	}
	if payload.Status != 0 {
		return nil, 0, fmt.Errorf("DoH status %d", payload.Status)
	}
	var ips []net.IP
	var minTTL time.Duration
	for _, answer := range payload.Answer {
		if answer.Type != 1 {
			continue
		}
		ip := net.ParseIP(answer.Data)
		if ip == nil || !isUsableRealIP(ip) {
			continue
		}
		ips = append(ips, ip.To4())
		ttl := time.Duration(answer.TTL) * time.Second
		if minTTL == 0 || ttl < minTTL {
			minTTL = ttl
		}
	}
	ips = filterUsableIPs(ips)
	if len(ips) == 0 {
		return nil, 0, errors.New("no usable A records from DoH")
	}
	return ips, minTTL, nil
}

func resolveViaUDP(ctx context.Context, host string) ([]net.IP, time.Duration, error) {
	queryCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	results := make(chan dnsQueryResult, len(bypassDNSServers))
	for _, server := range bypassDNSServers {
		go func(server string) {
			ips, ttl, err := queryA(queryCtx, server, host)
			results <- dnsQueryResult{ips: ips, ttl: ttl, err: err}
		}(server)
	}

	var lastErr error
	for range bypassDNSServers {
		result := <-results
		if result.err == nil {
			valid := filterUsableIPs(result.ips)
			if len(valid) > 0 {
				cancel()
				return valid, result.ttl, nil
			}
			lastErr = errors.New("DNS returned no usable address")
			continue
		}
		lastErr = result.err
	}
	if lastErr == nil {
		lastErr = errors.New("no usable A records")
	}
	return nil, 0, lastErr
}

func queryA(ctx context.Context, server, host string) ([]net.IP, time.Duration, error) {
	qname, err := dnsmessage.NewName(host + ".")
	if err != nil {
		return nil, 0, err
	}
	msg := dnsmessage.Message{
		Header: dnsmessage.Header{
			ID:               uint16(rand.Uint32()),
			RecursionDesired: true,
		},
		Questions: []dnsmessage.Question{{
			Name:  qname,
			Type:  dnsmessage.TypeA,
			Class: dnsmessage.ClassINET,
		}},
	}
	packet, err := msg.Pack()
	if err != nil {
		return nil, 0, err
	}

	dialer := net.Dialer{}
	conn, err := dialer.DialContext(ctx, "udp", net.JoinHostPort(server, "53"))
	if err != nil {
		return nil, 0, err
	}
	defer conn.Close()

	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	if _, err := conn.Write(packet); err != nil {
		return nil, 0, err
	}
	response := make([]byte, 4096)
	n, err := conn.Read(response)
	if err != nil {
		return nil, 0, err
	}

	var parser dnsmessage.Parser
	header, err := parser.Start(response[:n])
	if err != nil {
		return nil, 0, err
	}
	if header.ID != msg.Header.ID {
		return nil, 0, errors.New("DNS response ID mismatch")
	}
	if header.RCode != dnsmessage.RCodeSuccess {
		return nil, 0, fmt.Errorf("DNS error: %s", header.RCode)
	}
	if err := parser.SkipAllQuestions(); err != nil {
		return nil, 0, err
	}

	var ips []net.IP
	var minTTL time.Duration
	for {
		answerHeader, err := parser.AnswerHeader()
		if errors.Is(err, dnsmessage.ErrSectionDone) {
			break
		}
		if err != nil {
			return nil, 0, err
		}
		if answerHeader.Type != dnsmessage.TypeA || answerHeader.Class != dnsmessage.ClassINET {
			if err := parser.SkipAnswer(); err != nil {
				return nil, 0, err
			}
			continue
		}
		resource, err := parser.AResource()
		if err != nil {
			return nil, 0, err
		}
		ips = append(ips, net.IPv4(resource.A[0], resource.A[1], resource.A[2], resource.A[3]))
		ttl := time.Duration(answerHeader.TTL) * time.Second
		if minTTL == 0 || ttl < minTTL {
			minTTL = ttl
		}
	}
	return ips, minTTL, nil
}

// NewBypassTransport returns an HTTP transport whose direct connections
// resolve hostnames without consulting the system hosts file. Environment
// proxies are still honoured; connections through them are handled by the
// proxy itself.
func NewBypassTransport() *http.Transport {
	return &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           NewBypassDialContext(15*time.Second, 30*time.Second),
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
}

// NewBypassDialContext returns a DialContext function that resolves hostnames
// without consulting the system hosts file and connects to the real address.
func NewBypassDialContext(connectTimeout, keepAlive time.Duration) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		dialer := &net.Dialer{
			Timeout:   connectTimeout,
			KeepAlive: keepAlive,
		}
		if ip := net.ParseIP(host); ip != nil {
			return dialer.DialContext(ctx, network, addr)
		}

		ips, err := ResolveRealIPs(ctx, host)
		if err != nil {
			return nil, err
		}
		var lastErr error
		for _, ip := range ips {
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if err == nil {
				return conn, nil
			}
			lastErr = err
			if ctx.Err() != nil {
				break
			}
		}
		if lastErr == nil {
			lastErr = errors.New("no usable address")
		}
		return nil, lastErr
	}
}
