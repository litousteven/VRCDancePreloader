package hijack

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/elazarl/goproxy"
)

func TestReadClientHelloSNIAndReplay(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	release := make(chan struct{})
	clientErr := make(chan error, 1)
	go func() {
		tlsConn := tls.Client(clientConn, &tls.Config{
			ServerName:         "api.pypy.dance",
			InsecureSkipVerify: true,
		})
		err := tlsConn.Handshake()
		clientErr <- err
		<-release
		_ = tlsConn.Close()
	}()

	_ = serverConn.SetReadDeadline(time.Now().Add(3 * time.Second))
	reader := bufio.NewReader(serverConn)
	host, raw, err := readClientHelloSNI(reader)
	if err != nil {
		t.Fatalf("readClientHelloSNI: %v", err)
	}
	if host != "api.pypy.dance" {
		t.Fatalf("unexpected SNI host: %q", host)
	}
	if len(raw) == 0 {
		t.Fatal("expected raw TLS records to be returned")
	}

	cert, err := getHostLeafCert(host)
	if err != nil {
		t.Fatalf("getHostLeafCert: %v", err)
	}
	serverTLS := tls.Server(&bufferedConn{
		Conn:   serverConn,
		reader: io.MultiReader(bytes.NewReader(raw), reader),
	}, &tls.Config{
		Certificates: []tls.Certificate{*cert},
	})
	_ = serverTLS.SetDeadline(time.Now().Add(3 * time.Second))
	if err := serverTLS.Handshake(); err != nil {
		t.Fatalf("server handshake after replay: %v", err)
	}
	close(release)
	if err := <-clientErr; err != nil {
		t.Fatalf("client handshake: %v", err)
	}
}

func TestHostLeafCertSignedByCA(t *testing.T) {
	const host = "api.dudufit.dance"
	cert, err := getHostLeafCert(host)
	if err != nil {
		t.Fatalf("getHostLeafCert: %v", err)
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		t.Fatalf("parse leaf: %v", err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(goproxy.GoproxyCa.Leaf)
	if _, err := leaf.Verify(x509.VerifyOptions{DNSName: host, Roots: roots}); err != nil {
		t.Fatalf("leaf verification failed: %v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestHostsHandlerPassThrough(t *testing.T) {
	sites := map[string]bool{"api.udon.dance": true}
	var forwarded *http.Request
	handler := newHostsHandler(sites, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		forwarded = req
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("upstream-ok")),
			Request:    req,
		}, nil
	}))

	req := httptest.NewRequest(http.MethodGet, "http://api.udon.dance/Api/Songs/list", nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK || recorder.Body.String() != "upstream-ok" {
		t.Fatalf("unexpected response: code=%d body=%q", recorder.Code, recorder.Body.String())
	}
	if forwarded == nil {
		t.Fatal("request was not forwarded")
	}
	if forwarded.URL.Scheme != "http" || forwarded.URL.Host != "api.udon.dance" || forwarded.Host != "api.udon.dance" {
		t.Fatalf("unexpected forwarded request: scheme=%q urlHost=%q host=%q",
			forwarded.URL.Scheme, forwarded.URL.Host, forwarded.Host)
	}
}

func TestHostsHandlerRejectsUnknownHost(t *testing.T) {
	handler := newHostsHandler(map[string]bool{"api.udon.dance": true}, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		t.Fatal("unknown host should not be forwarded")
		return nil, nil
	}))
	req := httptest.NewRequest(http.MethodGet, "http://evil.example/", nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d", recorder.Code)
	}
}

func TestNormalizeHost(t *testing.T) {
	cases := map[string]string{
		"API.PyPy.Dance":       "api.pypy.dance",
		"api.pypy.dance:443":   "api.pypy.dance",
		"api.pypy.dance.":      "api.pypy.dance",
		"  api.udon.dance:80 ": "api.udon.dance",
		"":                     "",
	}
	for input, expected := range cases {
		if actual := normalizeHost(input); actual != expected {
			t.Errorf("normalizeHost(%q) = %q, want %q", input, actual, expected)
		}
	}
}
