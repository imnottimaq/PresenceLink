package main

import (
	"bufio"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

var active, pending atomic.Int32

const port = "47835"

var enc = base32.StdEncoding.WithPadding(base32.NoPadding)

func key(seed []byte, role string) ed25519.PrivateKey {
	h := sha256.Sum256(append([]byte(role), seed...))
	return ed25519.NewKeyFromSeed(h[:])
}
func config(seed []byte, host bool) *tls.Config {
	local, peer := "Game", "Host"
	if host {
		local, peer = peer, local
	}
	k := key(seed, local)
	expected := key(seed, peer).Public().(ed25519.PublicKey)
	t := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Unix(0, 0), NotAfter: time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)}
	der, err := x509.CreateCertificate(rand.Reader, t, t, k.Public(), k)
	if err != nil {
		panic(err)
	}
	// Each peer proves possession of its role-specific key during TLS.
	c := &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: k}}, MinVersion: tls.VersionTLS13, InsecureSkipVerify: true, VerifyConnection: func(s tls.ConnectionState) error {
		if len(s.PeerCertificates) == 1 && expected.Equal(s.PeerCertificates[0].PublicKey) {
			return nil
		}
		return errors.New("pairing code mismatch")
	}}
	if host {
		c.ClientAuth = tls.RequireAnyClientCert
	}
	return c
}

type frame struct {
	op   uint32
	data []byte
}

func read(r io.Reader) (frame, error) {
	var h [2]uint32
	if err := binary.Read(r, binary.LittleEndian, &h); err != nil {
		return frame{}, err
	}
	if h[1] > 1024*1024 {
		return frame{}, errors.New("oversized RPC frame")
	}
	f := frame{h[0], make([]byte, h[1])}
	_, err := io.ReadFull(r, f.data)
	return f, err
}
func (f frame) send(c net.Conn) error {
	c.SetWriteDeadline(time.Now().Add(8 * time.Second))
	b := make([]byte, 8+len(f.data))
	binary.LittleEndian.PutUint32(b, f.op)
	binary.LittleEndian.PutUint32(b[4:], uint32(len(f.data)))
	copy(b[8:], f.data)
	_, err := c.Write(b)
	return err
}
func activity(f frame) bool {
	var m struct{ Cmd string }
	return f.op == 1 && json.Unmarshal(f.data, &m) == nil && m.Cmd == "SET_ACTIVITY"
}
func filter(f frame, first bool) (frame, error) {
	if first && f.op == 0 {
		var h struct {
			V  int    `json:"v"`
			ID string `json:"client_id"`
		}
		if json.Unmarshal(f.data, &h) == nil && h.V == 1 {
			if _, e := strconv.ParseUint(h.ID, 10, 64); e == nil {
				f.data, _ = json.Marshal(h)
				return f, nil
			}
		}
	} else if !first {
		if f.op >= 2 && f.op <= 4 {
			return f, nil
		}
		if activity(f) {
			var m map[string]json.RawMessage
			var a map[string]json.RawMessage
			if json.Unmarshal(f.data, &m) == nil && json.Unmarshal(m["args"], &a) == nil && a != nil {
				a["pid"] = json.RawMessage(strconv.Itoa(os.Getpid()))
				m["args"], _ = json.Marshal(a)
				m["cmd"] = json.RawMessage("\"SET_ACTIVITY\"")
				f.data, _ = json.Marshal(m)
				return f, nil
			}
		}
	}
	return frame{}, errors.New("unsupported RPC request")
}

type event struct {
	f   frame
	err error
}

func stream(c net.Conn, done chan struct{}) chan event {
	ch := make(chan event)
	go func() {
		for {
			f, e := read(c)
			select {
			case ch <- event{f, e}:
			case <-done:
				return
			}
			if e != nil {
				return
			}
		}
	}()
	return ch
}
func relay(g net.Conn, h *hosts, cfg *tls.Config) {
	defer g.Close()
	hello, e := read(g)
	if e != nil || hello.op != 0 {
		return
	}
	done := make(chan struct{})
	defer close(done)
	game := stream(g, done)
	var remote chan event
	var c net.Conn
	defer func() {
		if c != nil {
			c.Close()
		}
	}()
	var last frame
	native := false
	defer func() {
		if native {
			detection.nativeChange(-1)
		}
	}()
	ready, ever := false, false
	pending.Add(1)
	defer func() {
		if ready {
			active.Add(-1)
		} else {
			pending.Add(-1)
		}
	}()
	retry := time.After(0)
	for {
		select {
		case <-retry:
			retry = nil
			conn, err := h.connect(cfg)
			if err != nil {
				log.Print("Retrying: ", err)
				retry = time.After(3 * time.Second)
				continue
			}
			c = conn
			c.SetReadDeadline(time.Now().Add(10 * time.Second))
			remote = stream(c, done)
			if hello.send(c) != nil {
				c.Close()
			}
		case ev := <-game:
			if ev.err != nil {
				return
			}
			if activity(ev.f) {
				last = ev.f
				if on := nativePresence(ev.f); on != native {
					native = on
					if on {
						detection.nativeChange(1)
					} else {
						detection.nativeChange(-1)
					}
				}
			}
			if ready && ev.f.send(c) != nil {
				c.Close()
			}
		case ev := <-remote:
			if ev.err != nil {
				log.Print("Disconnected, retrying")
				c.Close()
				remote = nil
				if ready {
					active.Add(-1)
					pending.Add(1)
				}
				ready = false
				retry = time.After(2 * time.Second)
				continue
			}
			f := ev.f
			if f.op == 2 {
				f.send(g)
				return
			}
			if !ready && f.op == 1 {
				var m struct{ Evt string }
				json.Unmarshal(f.data, &m)
				if m.Evt == "READY" {
					c.SetReadDeadline(time.Time{})
					active.Add(1)
					pending.Add(-1)
					ready = true
					log.Print("Rich Presence connected")
					if last.data != nil && last.send(c) != nil {
						c.Close()
					}
					if ever {
						continue
					}
					ever = true
				}
			}
			if f.send(g) != nil {
				return
			}
		}
	}
}

var input = bufio.NewReader(os.Stdin)

func ask(prompt string) string {
	fmt.Print(prompt)
	s, _ := input.ReadString('\n')
	return strings.TrimSpace(s)
}
