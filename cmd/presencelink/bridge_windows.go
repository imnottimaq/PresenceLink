package main

import (
	"crypto/rand"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

var role = "Host"

const pipe = "\\\\.\\pipe\\discord-ipc-0"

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
