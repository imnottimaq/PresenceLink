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
	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
	"io"
	"log"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var role = "Host"

const port = "47835"
const pipe = "\\\\.\\pipe\\discord-ipc-0"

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
func serve(c *tls.Conn, path string) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	if c.Handshake() != nil {
		return
	}
	first, err := read(c)
	if err != nil {
		return
	}
	first, err = filter(first, true)
	if err != nil {
		return
	}
	timeout := 2 * time.Second
	d, err := winio.DialPipe(path, &timeout)
	if err != nil {
		log.Print("Waiting for Discord desktop")
		return
	}
	defer d.Close()
	c.SetDeadline(time.Time{})
	if first.send(d) != nil {
		return
	}
	active.Add(1)
	defer active.Add(-1)
	log.Print("Connected to Discord")
	go func() {
		defer c.Close()
		for {
			f, e := read(d)
			if e != nil || f.send(c) != nil {
				return
			}
		}
	}()
	for {
		f, e := read(c)
		if e != nil {
			return
		}
		f, e = filter(f, false)
		if e != nil || f.send(d) != nil {
			return
		}
	}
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
func run() error {
	host := role == "Host"
	fmt.Println("Discord LAN Bridge | " + role + " PC")
	dir := filepath.Join(os.Getenv("LOCALAPPDATA"), "DiscordLANBridge")
	if e := os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	path := filepath.Join(dir, role+".txt")
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	fields := strings.Fields(string(raw))
	var addr, code string
	if host {
		if len(fields) == 0 {
			seed := make([]byte, 16)
			if _, e := rand.Read(seed); e != nil {
				return e
			}
			code = enc.EncodeToString(seed)
		} else {
			code = fields[0]
		}
		ips, _ := net.InterfaceAddrs()
		for _, a := range ips {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsPrivate() {
				fmt.Println("LAN IP:", n.IP)
			}
		}
		fmt.Println("Private pairing code:", code)
	} else {
		if len(fields) == 1 {
			code = fields[0]
		}
		if len(fields) == 2 {
			addr, code = fields[0], fields[1]
		}
		if code == "" {
			code = strings.ToUpper(ask("Pairing code: "))
		}
		s := ask("LAN discovery enabled. Optional fallback IPv4 [" + addr + "] (Enter to keep, - to clear): ")
		if s == "-" {
			addr = ""
		} else if s != "" {
			addr = s
		}
		if addr != "" {
			ip := net.ParseIP(addr)
			if ip.To4() == nil || !ip.IsPrivate() {
				return errors.New("fallback must be a private LAN IPv4 address")
			}
		}
	}
	seed, e := enc.DecodeString(code)
	if e != nil || len(seed) != 16 || enc.EncodeToString(seed) != code {
		return errors.New("invalid pairing code")
	}
	cfg := config(seed, host)
	if e = os.WriteFile(path, []byte(strings.TrimSpace(addr+" "+code)), 0600); e != nil {
		return e
	}
	if host {
		l, e := net.Listen("tcp4", ":"+port)
		if e != nil {
			return e
		}
		defer l.Close()
		go tray(nil, dir)
		go announce(seed)
		log.Print("Broadcasting on UDP 47836")
		log.Print("Waiting for games on TCP " + port)
		for {
			c, e := l.Accept()
			if e != nil {
				return e
			}
			if !c.RemoteAddr().(*net.TCPAddr).IP.IsPrivate() {
				c.Close()
				continue
			}
			go serve(tls.Server(c, cfg), pipe)
		}
	}
	h := &hosts{}
	if addr != "" {
		h.manual = net.JoinHostPort(addr, port)
	}
	go h.listen(seed)
	u, e := windows.GetCurrentProcessToken().GetTokenUser()
	if e != nil {
		return e
	}
	l, e := winio.ListenPipe(pipe, &winio.PipeConfig{SecurityDescriptor: "D:P(A;;GA;;;" + u.User.Sid.String() + ")"})
	if e != nil {
		return fmt.Errorf("quit Discord and other bridges on this PC: %w", e)
	}
	defer l.Close()
	_, err = os.Stat(filepath.Join(dir, "detection.off"))
	detection.disabled = !os.IsNotExist(err)
	go detection.run(h, cfg)
	go tray(h, dir)
	log.Print("Waiting for a game. Start it now.")
	for {
		c, e := l.Accept()
		if e != nil {
			return e
		}
		go relay(c, h, cfg)
	}
}
