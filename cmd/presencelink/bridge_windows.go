package main

import (
	"crypto/rand"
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

func discordDial(path string) (net.Conn, error) {
	timeout := 2 * time.Second
	return winio.DialPipe(path, &timeout)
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
			code = strings.ToUpper(ask("Pairing code (Enter to discover an open pairing request): "))
			if code == "" {
				code, err = discoverPair("")
				if err != nil {
					return err
				}
			}
		}
		s := ""
		if len(fields) == 0 {
			s = ask("LAN discovery enabled. Optional fallback IPv4 [" + addr + "] (Enter to keep, - to clear): ")
		}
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
		return runHost(seed, dir, pipe, false)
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
	startControls(h, cfg, dir, pipe, false)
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
