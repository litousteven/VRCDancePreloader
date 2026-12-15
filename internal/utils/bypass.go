package utils

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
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

	type queryResult struct {
		ips []net.IP
		ttl time.Duration
		err error
	}

	queryCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	results := make(chan queryResult, len(bypassDNSServers))
	for _, server := range bypassDNSServers {
		go func(server string) {
			ips, ttl, err := queryA(queryCtx, server, host)
			results <- queryResult{ips: ips, ttl: ttl, err: err}
		}(server)
	}

	var lastErr error
	for range bypassDNSServers {
		result := <-results
		if result.err == nil && len(result.ips) > 0 {
			cancel()

			ttl := result.ttl
			if ttl < 30*time.Second {
				ttl = 30 * time.Second
			}
			if ttl > 10*time.Minute {
				ttl = 10 * time.Minute
			}
			realIPCache.Store(host, cachedRealIPs{
				ips:    result.ips,
				expire: time.Now().Add(ttl),
			})
			return result.ips, nil
		}
		if result.err != nil {
			lastErr = result.err
		}
	}
	if lastErr == nil {
		lastErr = errors.New("no A records")
	}
	return nil, fmt.Errorf("resolve %s bypassing hosts: %w", host, lastErr)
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
