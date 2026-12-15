package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"log"
	"net"
	"sync"
	"time"
)

const discoveryPort = 47836
const interval = 2 * time.Second

// Bind announcements to the packet source. TLS independently checks the peer.
func beacon(seed []byte, ip net.IP, stamp int64) []byte {
	b := binary.BigEndian.AppendUint64(nil, uint64(stamp))
	mac := hmac.New(sha256.New, seed)
	mac.Write([]byte("DiscordLANBridge/v1/tcp47835"))
	mac.Write(ip.To4())
	mac.Write(b)
	return mac.Sum(b)
}
func valid(seed []byte, ip net.IP, b []byte, now int64) bool {
	if len(b) != 40 || ip.To4() == nil || !ip.IsPrivate() {
		return false
	}
	ts := int64(binary.BigEndian.Uint64(b))
	return ts >= now-120 && ts <= now+120 && hmac.Equal(b, beacon(seed, ip, ts))
}
func announce(seed []byte) {
	for {
		// Re-enumerate adapters so DHCP changes and waking from sleep need no restart.
		addrs, _ := net.InterfaceAddrs()
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok || !n.IP.IsPrivate() || n.IP.To4() == nil {
				continue
			}
			ones, bits := n.Mask.Size()
			if bits != 32 || ones < 1 || ones > 30 {
				continue
			}
			dst := append(net.IP(nil), n.IP.To4()...)
			for i := range dst {
				dst[i] |= ^n.Mask[i]
			}
			if !dst.IsPrivate() {
				continue
			}
			c, e := net.ListenUDP("udp4", &net.UDPAddr{IP: n.IP})
			if e != nil {
				continue
			}
			c.WriteToUDP(beacon(seed, n.IP, time.Now().Unix()), &net.UDPAddr{IP: dst, Port: discoveryPort})
			if pairing.open() {
				c.WriteToUDP([]byte(pairProtocol), &net.UDPAddr{IP: dst, Port: discoveryPort})
			}
			c.Close()
		}
		time.Sleep(interval)
	}
}

type hosts struct {
	mu            sync.Mutex
	found, manual string
	seen          time.Time
}

func (h *hosts) listen(seed []byte) {
	for {
		c, e := net.ListenUDP("udp4", &net.UDPAddr{Port: discoveryPort})
		if e != nil {
			log.Print("Discovery unavailable: ", e)
			time.Sleep(30 * time.Second)
			continue
		}
		log.Print("Listening for paired host on UDP 47836")
		var b [1500]byte
		for {
			n, src, e := c.ReadFromUDP(b[:])
			if e != nil {
				break
			}
			now := time.Now()
			if !valid(seed, src.IP, b[:n], now.Unix()) {
				continue
			}
			addr := net.JoinHostPort(src.IP.String(), port)
			h.mu.Lock()
			if h.found != addr || now.Sub(h.seen) > 3*interval {
				log.Print("Discovered paired host ", addr)
			}
			h.found, h.seen = addr, now
			h.mu.Unlock()
		}
		c.Close()
		time.Sleep(interval)
	}
}
func (h *hosts) targets(now time.Time) (string, string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if now.Sub(h.seen) > 3*interval {
		return "", h.manual
	}
	if h.found == h.manual {
		return h.found, ""
	}
	return h.found, h.manual
}
func (h *hosts) connect(cfg *tls.Config) (*tls.Conn, error) {
	auto, manual := h.targets(time.Now())
	var err error = errors.New("waiting for paired host announcement")
	for i, addr := range []string{auto, manual} {
		if addr == "" {
			continue
		}
		mode := "LAN discovery"
		if i == 1 {
			mode = "manual fallback"
		}
		log.Printf("Connecting via %s to %s", mode, addr)
		var c *tls.Conn
		c, err = tls.DialWithDialer(&net.Dialer{Timeout: 3 * time.Second}, "tcp4", addr, cfg)
		if err == nil {
			return c, nil
		}
	}
	return nil, err
}
