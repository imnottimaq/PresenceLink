package main

import (
	"bytes"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

const pairProtocol = "presencelink-pair/1"
const probeProtocol = "presencelink-check/1"

type request struct {
	peer, fingerprint string
	decision          chan bool
}
type pairGate struct {
	sync.Mutex
	seed    []byte
	until   time.Time
	pending *request
}

var pairing pairGate

func (g *pairGate) open() bool {
	g.Lock()
	defer g.Unlock()
	return time.Now().Before(g.until) && g.pending == nil
}
func (g *pairGate) arm() error {
	g.Lock()
	defer g.Unlock()
	if g.pending != nil {
		return errors.New("finish the pending request first")
	}
	g.until = time.Now().Add(90 * time.Second)
	return nil
}
func (g *pairGate) decide(id string, allow bool) error {
	g.Lock()
	defer g.Unlock()
	if g.pending == nil || id != g.pending.fingerprint {
		return errors.New("request expired")
	}
	g.pending.decision <- allow
	g.pending = nil
	return nil
}

func serverTLS(seed []byte) *tls.Config {
	pairing.seed = seed
	cfg := config(seed, true)
	cfg.NextProtos = []string{probeProtocol}
	// Only the explicitly armed pairing protocol may omit client authentication.
	cfg.GetConfigForClient = func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		if len(hello.SupportedProtos) == 1 && hello.SupportedProtos[0] == pairProtocol && pairing.open() {
			return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: cfg.Certificates, NextProtos: []string{pairProtocol}, SessionTicketsDisabled: true}, nil
		}
		return nil, nil
	}
	return cfg
}
func fingerprint(c *tls.Conn) (string, error) {
	s := c.ConnectionState()
	b, e := s.ExportKeyingMaterial("PresenceLink pairing verification v1", nil, 6)
	if e != nil {
		return "", e
	}
	return fmt.Sprintf("%X-%X-%X", b[:2], b[2:4], b[4:]), nil
}

func acceptPair(c *tls.Conn) {
	id, e := fingerprint(c)
	if e != nil {
		return
	}
	r := &request{c.RemoteAddr().String(), id, make(chan bool, 1)}
	pairing.Lock()
	if !time.Now().Before(pairing.until) || pairing.pending != nil {
		pairing.Unlock()
		return
	}
	pairing.until = time.Time{}
	pairing.pending = r
	pairing.Unlock()
	c.SetDeadline(time.Now().Add(65 * time.Second))
	select {
	case ok := <-r.decision:
		if ok {
			c.Write(pairing.seed)
		}
	case <-time.After(time.Minute):
		pairing.decide(id, false)
	}
}
func discoverPair(ip string) (string, error) {
	if ip == "" || ip == "auto" {
		fmt.Println("Open Settings on the Discord PC and click Allow pairing. Searching for 30 seconds...")
		sock, e := net.ListenUDP("udp4", &net.UDPAddr{Port: discoveryPort})
		if e != nil {
			return "", e
		}
		defer sock.Close()
		sock.SetReadDeadline(time.Now().Add(30 * time.Second))
		var buf [128]byte
		for {
			n, from, e := sock.ReadFromUDP(buf[:])
			if e != nil {
				return "", fmt.Errorf("pairing discovery: %w", e)
			}
			if from.IP.IsPrivate() && bytes.Equal(buf[:n], []byte(pairProtocol)) {
				ip = from.IP.String()
				break
			}
		}
	}
	if p := net.ParseIP(ip); p.To4() == nil || !p.IsPrivate() {
		return "", errors.New("expected a private IPv4 address")
	}
	code, err := pairWith(net.JoinHostPort(ip, port), func(id string) { fmt.Printf("Compare %s with the Discord PC. Approve there only if identical.\n", id) })
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(ask("Did the fingerprints match and did you approve on your Discord PC? [y/N] "), "y") {
		return "", errors.New("pairing cancelled")
	}
	return code, nil
}
func pairWith(addr string, display func(string)) (string, error) {
	// No shared key yet. The user authenticates this specific TLS session
	// by comparing the exporter on both screens before releasing the seed.
	c, e := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp4", addr, &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true, NextProtos: []string{pairProtocol}})
	if e != nil {
		return "", e
	}
	defer c.Close()
	if c.ConnectionState().NegotiatedProtocol != pairProtocol {
		return "", errors.New("server is not accepting pairing")
	}
	id, e := fingerprint(c)
	if e != nil {
		return "", e
	}
	display(id)
	c.SetReadDeadline(time.Now().Add(65 * time.Second))
	b := make([]byte, 16)
	if _, e = io.ReadFull(c, b); e != nil {
		return "", errors.New("pairing declined or timed out")
	}
	return enc.EncodeToString(b), nil
}
