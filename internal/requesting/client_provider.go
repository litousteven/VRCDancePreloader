package requesting

import (
	"context"
	"errors"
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

// SetDirectHosts configures hosts whose requests must bypass any configured
// HTTP proxy and connect directly to the real origin. In hosts mode these
// domains are pointed at 127.0.0.1 by the hosts file; sending them through
// another local proxy that also honors the system hosts file would loop back
// into the interception server.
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

func createTransport(proxy *url.URL) *http.Transport {
	return &http.Transport{
		Proxy: func(req *http.Request) (*url.URL, error) {
			if shouldBypassProxy(req.URL.Hostname()) {
				return nil, nil
			}
			if proxy != nil {
				return proxy, nil
			}
			return http.ProxyFromEnvironment(req)
		},
		DialContext:           utils.NewBypassDialContext(15*time.Second, 30*time.Second),
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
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
