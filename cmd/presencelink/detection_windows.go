package main

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"lanbridge/internal/catalog"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type gameInfo struct{ id, name string }
type playing struct {
	gameInfo
	pid     uint32
	started int64
}
type index map[string]map[string]gameInfo

func parseIndex(catalog string) (index, map[uint32]gameInfo) {
	steam := map[uint32]gameInfo{}
	db := index{}
	for line := range strings.SplitSeq(catalog, "\n") {
		fields := strings.SplitN(line, "\t", 3)
		if len(fields) != 3 {
			continue
		}
		path := fields[0]
		if key, ok := strings.CutPrefix(path, "steam:"); ok {
			if id, e := strconv.ParseUint(key, 10, 32); e == nil && id != 0 {
				steam[uint32(id)] = gameInfo{fields[1], fields[2]}
			}
			continue
		}
		base := filepath.Base(path)
		if db[base] == nil {
			db[base] = map[string]gameInfo{}
		}
		db[base][path] = gameInfo{fields[1], fields[2]}
	}
	return db, steam
}
func match(rules map[string]gameInfo, path string) gameInfo {
	path = strings.ToLower(filepath.ToSlash(path))
	var best gameInfo
	size := 0
	for suffix, g := range rules {
		if len(suffix) > size && (path == suffix || strings.HasSuffix(path, "/"+suffix)) {
			best = g
			size = len(suffix)
		}
	}
	return best
}
func inspect(pid uint32, rules map[string]gameInfo) playing {
	h, e := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if e != nil {
		return playing{}
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 32768)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) != nil {
		return playing{}
	}
	g := match(rules, windows.UTF16ToString(buf[:n]))
	if g.id == "" {
		return playing{}
	}
	var created, exit, kernel, user windows.Filetime
	if windows.GetProcessTimes(h, &created, &exit, &kernel, &user) != nil {
		return playing{}
	}
	return playing{g, pid, created.Nanoseconds() / 1e9}
}
func (db index) scan() (playing, error) {
	var session, other, foreground uint32
	if e := windows.ProcessIdToSessionId(uint32(os.Getpid()), &session); e != nil {
		return playing{}, e
	}
	hwnd := ui("GetForegroundWindow")
	if hwnd != 0 {
		ui("GetWindowThreadProcessId", hwnd, uintptr(unsafe.Pointer(&foreground)))
	}
	snap, e := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if e != nil {
		return playing{}, e
	}
	defer windows.CloseHandle(snap)
	var p windows.ProcessEntry32
	p.Size = uint32(unsafe.Sizeof(p))
	var best playing
	for e = windows.Process32First(snap, &p); e == nil; e = windows.Process32Next(snap, &p) {
		rules := db[strings.ToLower(windows.UTF16ToString(p.ExeFile[:]))]
		if rules == nil || windows.ProcessIdToSessionId(p.ProcessID, &other) != nil || other != session {
			continue
		}
		g := inspect(p.ProcessID, rules)
		if g.id == "" {
			continue
		}
		if g.pid == foreground {
			return g, nil
		}
		if g.started > best.started {
			best = g
		}
	}
	if !errors.Is(e, windows.ERROR_NO_MORE_FILES) {
		return playing{}, e
	}
	return best, nil
}

// Only one fallback connection can own the automatic presence. A native
// SET_ACTIVITY cancels it before the native frame goes to Discord.
type detector struct {
	sync.Mutex
	disabled  bool
	native    int
	current   playing
	conn      net.Conn
	published string
}

var detection detector

func (d *detector) stop() {
	if d.conn != nil {
		d.conn.Close()
		d.conn = nil
	}
	d.published = ""
}
func (d *detector) nativeChange(delta int) {
	d.Lock()
	defer d.Unlock()
	d.native += delta
	if d.native > 0 {
		d.stop()
	}
}
func nativePresence(f frame) bool {
	var m struct {
		Args struct{ Activity json.RawMessage }
	}
	return json.Unmarshal(f.data, &m) == nil && len(m.Args.Activity) > 0 && string(m.Args.Activity) != "null"
}
func (d *detector) status() (bool, string) {
	d.Lock()
	defer d.Unlock()
	return !d.disabled, d.published
}
func (d *detector) toggle(dir string) {
	d.Lock()
	defer d.Unlock()
	path := filepath.Join(dir, "detection.off")
	var e error
	if d.disabled {
		e = os.Remove(path)
		if os.IsNotExist(e) {
			e = nil
		}
	} else {
		e = os.WriteFile(path, nil, 0600)
	}
	if e != nil {
		log.Print("Cannot save detection preference: ", e)
		return
	}
	d.disabled = !d.disabled
	if d.disabled {
		d.stop()
		d.current = playing{}
	}
}
func (d *detector) eligible(g playing) bool {
	return !d.disabled && d.native == 0 && g.id != "" && d.current == g && d.conn == nil
}
func (d *detector) run(h *hosts, cfg *tls.Config) {
	initial, updates := catalog.Start(bridgeDir())
	db, steam := parseIndex(initial)
	var session steamSession
	log.Printf("Game detection ready (%d executable names, %d Steam AppIDs)", len(db), len(steam))
	var next time.Time
	for {
		time.Sleep(3 * time.Second)
		select {
		case data := <-updates:
			db, steam = parseIndex(data)
			updates = nil
		default:
		}
		if enabled, _ := d.status(); !enabled {
			session = steamSession{}
			continue
		}
		g, e := db.scan()
		if e != nil {
			continue
		}
		g = session.detect(bridgeDir(), steam, g)
		d.Lock()
		if d.disabled {
			d.Unlock()
			continue
		}
		if g != d.current {
			d.stop()
			d.current = g
			next = time.Now().Add(2 * time.Second)
		}
		ready := d.eligible(g) && time.Now().After(next)
		d.Unlock()
		if !ready {
			continue
		}
		next = time.Now().Add(15 * time.Second)
		c, e := h.connect(cfg)
		if e != nil {
			continue
		}
		d.Lock()
		if !d.eligible(g) {
			d.Unlock()
			c.Close()
			continue
		}
		d.conn = c
		d.Unlock()
		go d.publish(c, g)
	}
}
func (d *detector) publish(c net.Conn, g playing) {
	defer func() {
		d.Lock()
		if d.conn == c {
			d.stop()
		}
		d.Unlock()
	}()
	c.SetReadDeadline(time.Now().Add(12 * time.Second))
	hello := fmt.Sprintf("{\"v\":1,\"client_id\":\"%s\"}", g.id)
	if (frame{0, []byte(hello)}).send(c) != nil {
		return
	}
	sent := false
	for {
		f, e := read(c)
		if e != nil || f.op == 2 {
			return
		}
		if f.op == 3 {
			if (frame{4, f.data}).send(c) != nil {
				return
			}
			continue
		}
		var m struct{ Evt, Cmd, Nonce string }
		if f.op != 1 || json.Unmarshal(f.data, &m) != nil {
			continue
		}
		if m.Evt == "ERROR" {
			log.Print("Discord rejected automatic presence")
			return
		}
		if m.Evt == "READY" && !sent {
			if (frame{1, activityBody(g)}).send(c) != nil {
				return
			}
			sent = true
		} else if sent && m.Cmd == "SET_ACTIVITY" && m.Nonce == "auto" {
			c.SetReadDeadline(time.Time{})
			d.Lock()
			if d.conn == c {
				d.published = g.name
				log.Print("Automatic game presence acknowledged")
			}
			d.Unlock()
		}
	}
}
