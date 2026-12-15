package main

import (
	"crypto/rand"
	"crypto/tls"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"lanbridge/internal/catalog"
)

//go:embed settings.html
var settingsHTML string
var page = template.Must(template.New("settings").Parse(settingsHTML))

type preferences struct {
	Channel          string
	Automatic, Quiet bool
}
type controls struct {
	sync.Mutex
	h                   *hosts
	cfg                 *tls.Config
	dir, ipc, url, file string
	native              bool
	prefs               preferences
	result              string
	updating            bool
}

var panel *controls

func writePrivate(path string, data []byte) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".settings-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.Write(data)
	closeErr := f.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
func startControls(h *hosts, cfg *tls.Config, dir, ipc string, native bool) {
	kind := "client"
	if h == nil {
		kind = "server"
	}
	p := &controls{h: h, cfg: cfg, dir: dir, ipc: ipc, native: native, file: filepath.Join(dir, kind+".json")}
	p.prefs.Channel = buildChannel
	if b, e := os.ReadFile(p.file); e == nil {
		json.Unmarshal(b, &p.prefs)
	}
	if p.prefs.Channel != "Nightly" {
		p.prefs.Channel = "Stable"
	}
	panel = p
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		log.Print(e)
		return
	}
	token := make([]byte, 24)
	rand.Read(token)
	p.url = fmt.Sprintf("http://%s/%x", l.Addr(), token)
	if st, e := os.Stdout.Stat(); e == nil && st.Mode()&os.ModeCharDevice != 0 {
		fmt.Println("Local settings:", p.url)
	}
	srv := &http.Server{Handler: p, ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 8 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 16384}
	go srv.Serve(l)
	go p.monitor()
	go p.autoUpdates()
}
func showSettings() {
	if panel != nil {
		openWindow(panel.url)
	}
}
func diagnoseWindow() {
	if panel == nil {
		return
	}
	panel.setResult(panel.diagnose())
	showSettings()
}
func (p *controls) setResult(s string) { p.Lock(); p.result = s; p.Unlock() }
func (p *controls) diagnose() string {
	if p.h == nil {
		c, e := discordDial(p.ipc)
		if e != nil {
			return "Server listening. Discord IPC unavailable: " + e.Error()
		}
		c.Close()
		return "Server listening on TCP " + port + ". Discord IPC is reachable."
	}
	cfg := p.cfg.Clone()
	cfg.NextProtos = []string{probeProtocol}
	c, e := p.h.connect(cfg)
	if e != nil {
		return "No authenticated connection. Check LAN discovery, pairing and TCP 47835. " + e.Error()
	}
	defer c.Close()
	if c.ConnectionState().NegotiatedProtocol != probeProtocol {
		return "TLS connected. Update the server for Discord diagnostics."
	}
	c.SetReadDeadline(time.Now().Add(8 * time.Second))
	var b [1]byte
	if _, e = io.ReadFull(c, b[:]); e != nil {
		return "TLS connected. Discord probe timed out."
	}
	if b[0] != 1 {
		return "Pairing OK. Start Discord or Vesktop on the server."
	}
	return "Connection OK. TLS pairing verified and the Discord RPC endpoint is reachable."
}
func (p *controls) monitor() {
	last := false
	discovered := false
	ticker := time.NewTicker(time.Second)
	for range ticker.C {
		idx, _ := trayStatus(p.h, active.Load(), pending.Load())
		online := idx == 1
		found := false
		if p.h != nil {
			auto, _ := p.h.targets(time.Now())
			found = auto != ""
		}
		if online != last || found != discovered {
			changed := online != last
			discovered = found
			last = online
			p.Lock()
			quiet := p.prefs.Quiet
			p.Unlock()
			if !quiet {
				msg := "Rich Presence disconnected"
				if online {
					msg = "Rich Presence connected"
				}
				if !changed {
					if online {
						continue
					}
					msg = "Lost LAN announcements from the paired host"
					if found {
						msg = "Paired host found on LAN"
					}
				}
				desktopNotify(msg)
			}
		}
	}
}
func (p *controls) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if "http://"+r.Host+r.URL.Path != p.url {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'")
	w.Header().Set("Referrer-Policy", "same-origin")
	if r.Method == "POST" {
		if r.Header.Get("Origin") != "http://"+r.Host {
			http.Error(w, "Local requests only", 403)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 2048)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Bad form", 400)
			return
		}
		msg, e := p.action(r.PostFormValue("do"), r)
		if e != nil {
			msg = e.Error()
		}
		if msg != "" {
			p.setResult(msg)
		}
		http.Redirect(w, r, r.URL.Path, 303)
		return
	}
	if r.Method != "GET" {
		http.Error(w, "GET or POST only", 405)
		return
	}
	p.Lock()
	pref, res, busy := p.prefs, p.result, p.updating
	p.Unlock()
	_, status := trayStatus(p.h, active.Load(), pending.Load())
	enabled, _ := detection.status()
	manual := ""
	if p.h != nil {
		p.h.mu.Lock()
		manual = strings.TrimSuffix(p.h.manual, ":"+port)
		p.h.mu.Unlock()
	}
	pairing.Lock()
	var peer, id string
	if req := pairing.pending; req != nil {
		peer, id = req.peer, req.fingerprint
	}
	armed := time.Now().Before(pairing.until) && pairing.pending == nil
	pairing.Unlock()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	page.Execute(w, map[string]any{"Host": p.h == nil, "Client": p.h != nil && !p.native, "Status": status, "Manual": manual, "Armed": armed, "Peer": peer, "ID": id, "Refresh": armed || busy, "Prefs": pref, "Result": res, "Games": enabled, "Steam": steamEnabled(p.dir), "Catalog": catalog.UpdatesEnabled(p.dir), "Startup": startupEnabled(), "Version": buildVersion, "Busy": busy, "CanStart": runtime.GOOS == "windows" || serviceMatches(p.h == nil)})
}
func (p *controls) action(op string, r *http.Request) (string, error) {
	switch op {
	case "check", "install":
		p.update(op == "install", false)
		return "", nil
	case "diagnose":
		return p.diagnose(), nil
	case "save":
		pref := preferences{r.PostFormValue("channel"), r.PostFormValue("automatic") == "on", r.PostFormValue("quiet") == "on"}
		if pref.Channel != "Stable" && pref.Channel != "Nightly" {
			return "", errors.New("invalid channel")
		}
		p.Lock()
		defer p.Unlock()
		if p.updating {
			return "", errors.New("wait for the update to finish")
		}
		data, _ := json.Marshal(pref)
		if e := writePrivate(p.file, data); e != nil {
			return "", e
		}
		p.prefs = pref
		return "Preferences saved.", nil
	case "startup":
		if serviceMatches(p.h == nil) {
			return "Autostart changed.", setStartup(!startupEnabled())
		}
	case "fallback":
		if p.h == nil {
			break
		}
		ip := strings.TrimSpace(r.PostFormValue("ip"))
		addr := ""
		if ip == "" {
			ip = "auto"
		} else {
			v := net.ParseIP(ip)
			if v.To4() == nil || !v.IsPrivate() {
				return "", errors.New("enter a private LAN IPv4 address")
			}
			addr = net.JoinHostPort(ip, port)
		}
		p.h.mu.Lock()
		defer p.h.mu.Unlock()
		if e := saveFallback(p.dir, ip); e != nil {
			return "", e
		}
		p.h.manual = addr
		return "Fallback saved.", nil
	}
	if p.h == nil {
		switch op {
		case "arm":
			return "Start discovery on the gaming PC within 90 seconds.", pairing.arm()
		case "approve", "deny":
			return "Pairing request processed.", pairing.decide(r.PostFormValue("id"), op == "approve")
		}
	} else if !p.native {
		switch op {
		case "games":
			detection.toggle(p.dir)
			return "Detection preference updated.", nil
		case "steam":
			return "Steam preference updated.", toggleSteam(p.dir)
		case "catalog":
			return "Catalog preference updated.", catalog.ToggleUpdates(p.dir)
		}
	}
	return "", errors.New("unavailable action")
}
