package requesting

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/wzhqwq/VRCDancePreloader/internal/utils"
)

var (
	directHostsMu sync.RWMutex
	directHosts   = map[string]bool{}
)

// SetDirectHosts configures hosts that are redirected to the local hosts-mode
// interception server. Requests of these hosts must not be resolved through
// the system hosts file before reaching a configured proxy, otherwise the
// proxy may loop them back into our local server.
func SetDirectHosts(hosts []string) {
	next := make(map[string]bool, len(hosts))
	for _, host := range hosts {
		host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
		if host != "" {
			next[host] = true
		}
	}
	directHostsMu.Lock()
	directHosts = next
	directHostsMu.Unlock()
}

func shouldBypassProxy(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	directHostsMu.RLock()
	defer directHostsMu.RUnlock()
	return directHosts[host]
}

func newBaseTransport(proxy *url.URL) *http.Transport {
	tr := &http.Transport{
		DialContext:           utils.NewBypassDialContext(15*time.Second, 30*time.Second),
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	if proxy != nil {
		tr.Proxy = http.ProxyURL(proxy)
	} else {
		tr.Proxy = http.ProxyFromEnvironment
	}
	return tr
}

// directHostTransport routes requests to hosts redirected by the hosts file
// in a way that avoids the system hosts file while still honoring the
// configured HTTP proxy.
//
// When a proxy is configured, the real IP is resolved without the hosts file
// and the request is sent to the proxy using that IP. The original Host header
// and TLS ServerName are preserved. This lets bandwidth-heavy requests such
// as video downloads use the proxy (for example Clash) without the proxy
// resolving the domain back to 127.0.0.1 through the system hosts file.
type directHostTransport struct {
	proxy *url.URL

	directBypass *http.Transport // direct, never uses proxy
	directEnv    *http.Transport // direct, honors environment proxy
	proxied      *http.Transport // explicit proxy

	mu     sync.Mutex
	byHost map[string]*http.Transport
}

func createTransport(proxy *url.URL) http.RoundTripper {
	t := &directHostTransport{
		proxy:  proxy,
		byHost: make(map[string]*http.Transport),
	}
	t.directBypass = newBaseTransport(nil)
	t.directBypass.Proxy = nil
	if proxy != nil {
		t.proxied = newBaseTransport(proxy)
	} else {
		t.directEnv = newBaseTransport(nil)
	}
	return t
}

func (t *directHostTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	host := strings.ToLower(strings.TrimSuffix(req.URL.Hostname(), "."))
	if shouldBypassProxy(host) {
		if t.proxy == nil {
			return t.directBypass.RoundTrip(req)
		}
		return t.roundTripManagedHostViaProxy(req, host)
	}
	if t.proxy != nil {
		return t.proxied.RoundTrip(req)
	}
	return t.directEnv.RoundTrip(req)
}

func (t *directHostTransport) transportForManagedHost(host string) *http.Transport {
	t.mu.Lock()
	defer t.mu.Unlock()
	if tr, ok := t.byHost[host]; ok {
		return tr
	}
	tr := newBaseTransport(t.proxy)
	tr.TLSClientConfig = &tls.Config{ServerName: host}
	t.byHost[host] = tr
	return tr
}

func (t *directHostTransport) roundTripManagedHostViaProxy(req *http.Request, host string) (*http.Response, error) {
	ips, err := utils.ResolveRealIPs(req.Context(), host)
	if err != nil {
		return nil, err
	}
	// Plain HTTP requests sent through an HTTP proxy expose their Host header
	// to the proxy. Clash (and similar proxies) may use that Host header for
	// rule matching or hosts resolution, which would point back to 127.0.0.1.
	// Upgrade to HTTPS when using the standard HTTP port so the proxy only sees
	// the IP in CONNECT; the original hostname is still sent as TLS SNI and
	// Host header to the real server.
	upgraded := req.URL.Scheme == "http" && (req.URL.Port() == "" || req.URL.Port() == "80")
	var lastErr error
	for _, ip := range ips {
		clone := req.Clone(req.Context())
		cloneURL := *req.URL
		if upgraded {
			cloneURL.Scheme = "https"
			cloneURL.Host = ip.String()
			if ip.To4() == nil {
				cloneURL.Host = "[" + ip.String() + "]"
			}
		} else if port := cloneURL.Port(); port != "" {
			cloneURL.Host = net.JoinHostPort(ip.String(), port)
		} else if ip.To4() == nil {
			cloneURL.Host = "[" + ip.String() + "]"
		} else {
			cloneURL.Host = ip.String()
		}
		clone.URL = &cloneURL
		if clone.Host == "" || upgraded {
			if req.Host != "" {
				clone.Host = req.Host
			} else if upgraded {
				clone.Host = host
			} else {
				clone.Host = req.URL.Host
			}
		}
		if clone.Host == "" {
			clone.Host = req.URL.Host
		}

		resp, err := t.transportForManagedHost(host).RoundTrip(clone)
		if err != nil {
			lastErr = err
			continue
		}
		// Keep the original URL so redirect handling and cache metadata still
		// see the real domain instead of the rewritten IP.
		resp.Request = req
		return resp, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no usable address for %s", host)
	}
	if upgraded {
		// Some legacy hosts (for example jd.pypy.moe) do not serve HTTPS.
		// Keep those working by falling back to a direct plain-HTTP request.
		return t.directBypass.RoundTrip(req)
	}
	return nil, lastErr
}

func createProxyClient(proxyURL string) *http.Client {
	proxy, err := url.Parse(proxyURL)
	if err != nil {
		logger.FatalLn("Error parsing proxy URL:", err)
	}
	return &http.Client{
		Transport: createTransport(proxy),
	}
}

func newDirectClient() *http.Client {
	return &http.Client{
		Transport: createTransport(nil),
	}
}

type ClientEvent string

const (
	ClientChanged ClientEvent = "changed"
)

var ErrClientChanged = errors.New("proxy configuration changed")

type ClientProvider struct {
	client *http.Client
	name   string

	em *utils.EventManager[ClientEvent]
}

func NewProxyProvider(proxyUrl, name string) *ClientProvider {
	var c *http.Client
	if proxyUrl != "" {
		c = createProxyClient(proxyUrl)
	} else {
		c = newDirectClient()
	}

	return &ClientProvider{
		client: c,
		name:   name,
		em:     utils.NewEventManager[ClientEvent](),
	}
}

func (p *ClientProvider) SetProxy(proxyUrl string) {
	if proxyUrl != "" {
		p.client = createProxyClient(proxyUrl)
	} else {
		p.client = newDirectClient()
	}
	p.em.NotifySubscribers(ClientChanged)
}

func (p *ClientProvider) Test(tc testCase) (bool, string) {
	return testClient(p.client, p.name, tc)
}

func (p *ClientProvider) Client() *http.Client {
	return p.client
}

func (p *ClientProvider) Context(parent context.Context) context.Context {
	ctx, cancel := context.WithCancelCause(parent)
	go func() {
		ch := p.em.SubscribeEvent()
		defer ch.Close()

		select {
		case <-ch.Channel:
			cancel(ErrClientChanged)
		case <-ctx.Done():
		}
	}()

	return ctx
}

func (p *ClientProvider) NewGetRequest(url string, parent context.Context) (*http.Request, error) {
	return http.NewRequestWithContext(p.Context(parent), "GET", url, nil)
}

func (p *ClientProvider) Get(url string) (*http.Response, error) {
	req, err := p.NewGetRequest(url, context.Background())
	if err != nil {
		return nil, err
	}

	SetupHeader(req, url)

	return p.Do(req)
}

func (p *ClientProvider) Do(req *http.Request) (*http.Response, error) {
	resp, err := p.client.Do(req)
	if err != nil {
		if cause := context.Cause(req.Context()); errors.Is(err, context.Canceled) && cause != nil {
			// canceled by p.Context
			return nil, cause
		}
		return nil, err
	}

	resp.Body = utils.NewBodyWithContext(req.Context(), resp.Body)
	return resp, nil
}
