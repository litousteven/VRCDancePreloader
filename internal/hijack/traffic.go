package hijack

import (
	"net"
	"sync/atomic"
	"time"
)

// TrafficSnapshot describes traffic that reached VRCDancePreloader's
// interception server.
type TrafficSnapshot struct {
	// Requests is the number of HTTP requests handled by the interception
	// server (or the forward proxy for matched sites).
	Requests int64
	// Hits is the number of video requests served from cache/download.
	Hits int64
	// Bytes is the number of bytes written from the server to clients.
	Bytes int64
	// LastActivity is the time of the most recent request or byte transfer.
	LastActivity time.Time
}

var (
	trafficRequests     atomic.Int64
	trafficHits         atomic.Int64
	trafficBytes        atomic.Int64
	trafficLastActivity atomic.Int64
)

func markTrafficActivity() {
	trafficLastActivity.Store(time.Now().UnixNano())
}

// RecordTrafficRequest records an HTTP request reaching the interception
// server.
func RecordTrafficRequest() {
	trafficRequests.Add(1)
	markTrafficActivity()
}

// RecordTrafficHit records a video request that was handled locally.
func RecordTrafficHit() {
	trafficHits.Add(1)
	markTrafficActivity()
}

func addTrafficBytes(n int) {
	if n <= 0 {
		return
	}
	trafficBytes.Add(int64(n))
	markTrafficActivity()
}

// GetTrafficSnapshot returns the current traffic statistics.
func GetTrafficSnapshot() TrafficSnapshot {
	snapshot := TrafficSnapshot{
		Requests: trafficRequests.Load(),
		Hits:     trafficHits.Load(),
		Bytes:    trafficBytes.Load(),
	}
	if last := trafficLastActivity.Load(); last > 0 {
		snapshot.LastActivity = time.Unix(0, last)
	}
	return snapshot
}

// countingConn counts bytes written back to clients at the TCP connection
// level, so HTTP responses, HTTPS connections and tunneled connections are
// all included.
type countingConn struct {
	net.Conn
}

func (c *countingConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	addTrafficBytes(n)
	return n, err
}

type countingListener struct {
	net.Listener
}

func (l *countingListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &countingConn{Conn: conn}, nil
}
