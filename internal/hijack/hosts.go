package hijack

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/elazarl/goproxy"
	"github.com/wzhqwq/VRCDancePreloader/internal/constants"
	"github.com/wzhqwq/VRCDancePreloader/internal/utils"
)

var hostsServer *hostsModeServer

var (
	leafCertMu sync.Mutex
	leafCerts  = map[string]*tls.Certificate{}
)

func normalizeHost(hostport string) string {
	hostport = strings.TrimSpace(hostport)
	if hostport == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(hostport); err == nil {
		hostport = host
	}
	return strings.ToLower(strings.TrimSuffix(hostport, "."))
}

// ensureCACertFile writes the root certificate used by the MITM handlers to
// ca.crt so that users can import it into the Windows trusted root store.
func ensureCACertFile() {
	ca := &goproxy.GoproxyCa
	pemBytes := pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: ca.Certificate[0],
	})
	if existing, err := os.ReadFile("ca.crt"); err == nil && bytes.Equal(existing, pemBytes) {
		return
	}
	if err := os.WriteFile("ca.crt", pemBytes, 0644); err != nil {
		logger.WarnLn("Failed to write ca.crt:", err)
		return
	}
	logger.InfoLn("Root CA certificate has been written to ca.crt (trust it if HTTPS hijacking is needed)")
}

func getHostLeafCert(host string) (*tls.Certificate, error) {
	leafCertMu.Lock()
	defer leafCertMu.Unlock()
	if cert, ok := leafCerts[host]; ok {
		return cert, nil
	}

	ca := &goproxy.GoproxyCa
	if ca.Leaf == nil {
		leaf, err := x509.ParseCertificate(ca.Certificate[0])
		if err != nil {
			return nil, err
		}
		ca.Leaf = leaf
	}

	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, err
	}
	now := time.Now()
	notAfter := now.AddDate(0, 0, 365)
	if ca.Leaf.NotAfter.Before(notAfter) {
		notAfter = ca.Leaf.NotAfter
	}
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: host},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{host},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, ca.Leaf, &privateKey.PublicKey, ca.PrivateKey)
	if err != nil {
		return nil, err
	}
	cert := &tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  privateKey,
	}
	leafCerts[host] = cert
	return cert, nil
}

type bufferedConn struct {
	net.Conn
	reader io.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) {
	return c.reader.Read(p)
}

// readClientHelloSNI reads TLS records until the complete ClientHello message
// is available and extracts the SNI host name. It returns the raw wire bytes
// (record headers included) that were consumed so the connection can be
// replayed to either the TLS terminator or the upstream server.
func readClientHelloSNI(reader *bufio.Reader) (string, []byte, error) {
	var handshake []byte
	var raw []byte
	var messageLen int
	for {
		header := make([]byte, 5)
		if _, err := io.ReadFull(reader, header); err != nil {
			return "", raw, err
		}
		if header[0] != 0x16 {
			return "", raw, errors.New("not a TLS handshake record")
		}
		recordLen := int(binary.BigEndian.Uint16(header[3:5]))
		if recordLen <= 0 || recordLen > 1<<16 {
			return "", raw, errors.New("invalid TLS record length")
		}
		record := make([]byte, recordLen)
		if _, err := io.ReadFull(reader, record); err != nil {
			return "", raw, err
		}
		raw = append(raw, header...)
		raw = append(raw, record...)
		handshake = append(handshake, record...)
		if len(handshake) >= 4 {
			messageLen = int(handshake[1])<<16 | int(handshake[2])<<8 | int(handshake[3])
			if messageLen > 1<<20 {
				return "", raw, errors.New("ClientHello too large")
			}
			if len(handshake) >= 4+messageLen {
				break
			}
		}
		if len(handshake) > 1<<20 {
			return "", raw, errors.New("TLS handshake too large")
		}
	}

	if handshake[0] != 0x01 {
		return "", raw, errors.New("not a ClientHello")
	}
	body := handshake[4 : 4+messageLen]
	if len(body) < 34 {
		return "", raw, errors.New("short ClientHello")
	}
	pos := 34 // legacy_version(2) + random(32)

	if pos >= len(body) {
		return "", raw, errors.New("short ClientHello")
	}
	pos += 1 + int(body[pos]) // session_id
	if pos+2 > len(body) {
		return "", raw, errors.New("short ClientHello")
	}
	pos += 2 + int(binary.BigEndian.Uint16(body[pos:pos+2])) // cipher_suites
	if pos >= len(body) {
		return "", raw, errors.New("short ClientHello")
	}
	pos += 1 + int(body[pos]) // compression_methods
	if pos+2 > len(body) {
		return "", raw, errors.New("missing SNI")
	}
	extensionsLen := int(binary.BigEndian.Uint16(body[pos : pos+2]))
	pos += 2
	end := pos + extensionsLen
	if end > len(body) {
		end = len(body)
	}
	for pos+4 <= end {
		extType := binary.BigEndian.Uint16(body[pos : pos+2])
		extLen := int(binary.BigEndian.Uint16(body[pos+2 : pos+4]))
		pos += 4
		if pos+extLen > end {
			break
		}
		if extType == 0x0000 {
			data := body[pos : pos+extLen]
			if len(data) < 2 {
				break
			}
			listLen := int(binary.BigEndian.Uint16(data[:2]))
			if 2+listLen > len(data) {
				listLen = len(data) - 2
			}
			names := data[2 : 2+listLen]
			for len(names) >= 3 {
				nameType := names[0]
				nameLen := int(binary.BigEndian.Uint16(names[1:3]))
				names = names[3:]
				if nameLen > len(names) {
					break
				}
				if nameType == 0 && nameLen > 0 {
					return normalizeHost(string(names[:nameLen])), raw, nil
				}
				names = names[nameLen:]
			}
		}
		pos += extLen
	}
	return "", raw, errors.New("missing SNI")
}

type hostsModeServer struct {
	sites       map[string]bool
	enableHttps bool

	httpLn     net.Listener
	httpServer *http.Server
	tlsMux     *sniMuxListener
	tlsServer  *http.Server
	tlsConfig  *tls.Config

	stopCh   chan struct{}
	done     chan struct{}
	serveErr chan error
	stopOnce sync.Once
}

func startHostsMode(sites []string, enableHttps bool) error {
	serverMu.Lock()
	stopServersLocked()
	hs, err := newHostsModeServer(sites, enableHttps)
	if err != nil {
		serverMu.Unlock()
		return err
	}
	hostsServer = hs
	serverMu.Unlock()

	logger.InfoLn("Hosts mode started: listening on 127.0.0.1:80 and 127.0.0.1:443")
	err = hs.Serve()
	if err != nil {
		hs.Stop()
		serverMu.Lock()
		if hostsServer == hs {
			hostsServer = nil
		}
		serverMu.Unlock()
	}
	return err
}

func newHostsModeServer(sites []string, enableHttps bool) (*hostsModeServer, error) {
	siteSet := make(map[string]bool, len(sites))
	for _, site := range sites {
		host := normalizeHost(site)
		if host != "" {
			siteSet[host] = true
		}
	}

	httpLn, err := net.Listen("tcp", "127.0.0.1:80")
	if err != nil {
		return nil, fmt.Errorf("hosts mode: failed to listen on 127.0.0.1:80 (is another program using it?): %w", err)
	}
	tlsLn, err := net.Listen("tcp", "127.0.0.1:443")
	if err != nil {
		httpLn.Close()
		return nil, fmt.Errorf("hosts mode: failed to listen on 127.0.0.1:443 (is another program using it?): %w", err)
	}
	httpLn = &countingListener{Listener: httpLn}
	tlsLn = &countingListener{Listener: tlsLn}

	h := &hostsModeServer{
		sites:       siteSet,
		enableHttps: enableHttps,
		httpLn:      httpLn,
		stopCh:      make(chan struct{}),
		done:        make(chan struct{}),
		serveErr:    make(chan error, 2),
	}
	h.tlsConfig = &tls.Config{
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			host := normalizeHost(hello.ServerName)
			if host == "" {
				return nil, errors.New("missing SNI")
			}
			return getHostLeafCert(host)
		},
		NextProtos: []string{"http/1.1"},
	}

	handler := newHostsHandler(siteSet, nil)
	h.httpServer = &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 30 * time.Second,
	}
	h.tlsServer = &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 30 * time.Second,
		TLSConfig:         h.tlsConfig,
	}
	h.tlsMux = newSNIMuxListener(tlsLn, h)
	return h, nil
}

func (h *hostsModeServer) shouldMITM(host string) bool {
	return h.enableHttps && h.sites[host] && constants.IsHttpsSite(host)
}

func (h *hostsModeServer) Serve() error {
	go func() {
		if err := h.httpServer.Serve(h.httpLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			select {
			case h.serveErr <- fmt.Errorf("hosts mode HTTP server: %w", err):
			default:
			}
		}
	}()
	go func() {
		if err := h.tlsServer.Serve(h.tlsMux); err != nil && !errors.Is(err, http.ErrServerClosed) {
			select {
			case h.serveErr <- fmt.Errorf("hosts mode HTTPS server: %w", err):
			default:
			}
		}
	}()

	select {
	case <-h.done:
		return nil
	case err := <-h.serveErr:
		return err
	}
}

func (h *hostsModeServer) Stop() {
	h.stopOnce.Do(func() {
		close(h.stopCh)
		close(h.done)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = h.httpServer.Shutdown(ctx)
		_ = h.tlsServer.Shutdown(ctx)
		_ = h.tlsMux.Close()
		_ = h.httpLn.Close()
	})
}

func (h *hostsModeServer) tunnel(client net.Conn, host string) {
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	ips, err := utils.ResolveRealIPs(ctx, host)
	cancel()
	if err != nil {
		logger.WarnLnf("Hosts mode failed to resolve %s for TLS passthrough: %v", host, err)
		return
	}

	var upstream net.Conn
	var lastErr error
	for _, ip := range ips {
		select {
		case <-h.stopCh:
			return
		default:
		}
		dialCtx, dialCancel := context.WithTimeout(context.Background(), 10*time.Second)
		var dialer net.Dialer
		upstream, lastErr = dialer.DialContext(dialCtx, "tcp", net.JoinHostPort(ip.String(), "443"))
		dialCancel()
		if lastErr == nil {
			break
		}
	}
	if upstream == nil {
		logger.WarnLnf("Hosts mode failed to connect %s:443 for TLS passthrough: %v", host, lastErr)
		return
	}
	defer upstream.Close()

	tunnelDone := make(chan struct{})
	defer close(tunnelDone)
	go func() {
		select {
		case <-h.stopCh:
			_ = client.Close()
			_ = upstream.Close()
		case <-tunnelDone:
		}
	}()

	copyDone := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(upstream, client)
		copyDone <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(client, upstream)
		copyDone <- struct{}{}
	}()

	select {
	case <-h.stopCh:
	case <-copyDone:
	}
	_ = client.Close()
	_ = upstream.Close()
}

type sniMuxListener struct {
	ln        net.Listener
	mode      *hostsModeServer
	conns     chan net.Conn
	closed    chan struct{}
	closeOnce sync.Once
}

func newSNIMuxListener(ln net.Listener, mode *hostsModeServer) *sniMuxListener {
	l := &sniMuxListener{
		ln:     ln,
		mode:   mode,
		conns:  make(chan net.Conn),
		closed: make(chan struct{}),
	}
	go l.acceptLoop()
	return l
}

func (l *sniMuxListener) acceptLoop() {
	for {
		conn, err := l.ln.Accept()
		if err != nil {
			select {
			case <-l.closed:
			default:
				logger.WarnLn("Hosts mode TLS listener stopped:", err)
			}
			return
		}
		go l.handleConn(conn)
	}
}

func (l *sniMuxListener) handleConn(conn net.Conn) {
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	reader := bufio.NewReader(conn)
	host, raw, err := readClientHelloSNI(reader)
	if err != nil {
		logger.DebugLnf("Hosts mode TLS handshake rejected: %v", err)
		_ = conn.Close()
		return
	}
	_ = conn.SetReadDeadline(time.Time{})

	if !l.mode.sites[host] {
		logger.DebugLnf("Hosts mode rejected TLS connection for unexpected host %s", host)
		_ = conn.Close()
		return
	}
	buffered := &bufferedConn{
		Conn:   conn,
		reader: io.MultiReader(bytes.NewReader(raw), reader),
	}
	if l.mode.shouldMITM(host) {
		tlsConn := tls.Server(buffered, l.mode.tlsConfig)
		select {
		case l.conns <- tlsConn:
		case <-l.closed:
			_ = tlsConn.Close()
		}
		return
	}
	l.mode.tunnel(buffered, host)
}

func (l *sniMuxListener) Accept() (net.Conn, error) {
	select {
	case <-l.closed:
		return nil, net.ErrClosed
	default:
	}
	select {
	case conn := <-l.conns:
		return conn, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *sniMuxListener) Close() error {
	l.closeOnce.Do(func() {
		close(l.closed)
		_ = l.ln.Close()
	})
	return nil
}

func (l *sniMuxListener) Addr() net.Addr {
	return l.ln.Addr()
}

type hostsHandler struct {
	sites map[string]bool
	proxy *httputil.ReverseProxy
}

func newHostsHandler(sites map[string]bool, transport http.RoundTripper) *hostsHandler {
	if transport == nil {
		t := utils.NewBypassTransport()
		// Never send localhost-intercepted traffic back through an environment
		// proxy, which could loop it into this process or another local proxy.
		t.Proxy = nil
		transport = t
	}
	h := &hostsHandler{sites: sites}
	h.proxy = &httputil.ReverseProxy{
		Director: func(out *http.Request) {
			scheme := "http"
			if out.TLS != nil {
				scheme = "https"
			}
			host := normalizeHost(out.Host)
			out.URL.Scheme = scheme
			out.URL.Host = host
			out.Host = host
		},
		Transport:     transport,
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			logger.WarnLnf("Hosts mode failed to fetch %s%s: %v", r.Host, r.URL.Path, err)
			http.Error(w, "Bad Gateway", http.StatusBadGateway)
		},
	}
	return h
}

func (h *hostsHandler) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	host := normalizeHost(req.Host)
	if host == "" || !h.sites[host] {
		http.Error(w, "host is not handled by VRCDancePreloader hosts mode", http.StatusBadGateway)
		return
	}
	req.Host = host
	RecordTrafficRequest()

	if req.Method == http.MethodGet {
		if handled, wg := handleVideoRequest(w, req); handled {
			wg.Wait()
			return
		}
	}
	h.proxy.ServeHTTP(w, req)
}
