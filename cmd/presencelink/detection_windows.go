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

// Most executable names have one rule. Keep collisions in the same backing
// array instead of allocating a separate map for every executable.
type rule struct {
	suffix string
	game   gameInfo
	next   *rule
}
type index map[string]*rule

func parseIndex(data string) (index, map[uint32]gameInfo) {
	steam := make(map[uint32]gameInfo, strings.Count(data, "steam:"))
	count := strings.Count(data, ".exe\t")
	db := make(index, count)
	rules := make([]rule, 0, count)
	for line := range strings.SplitSeq(data, "\n") {
		path, rest, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		id, name, ok := strings.Cut(rest, "\t")
		if !ok || id == "" || name == "" {
			continue
		}
		game := gameInfo{id, name}
		if key, ok := strings.CutPrefix(path, "steam:"); ok {
			if app, e := strconv.ParseUint(key, 10, 32); e == nil && app != 0 {
				steam[uint32(app)] = game
			}
			continue
		}
		base := filepath.Base(path)
		rules = append(rules, rule{path, game, db[base]})
		db[base] = &rules[len(rules)-1]
	}
	return db, steam
}
func match(rules *rule, path string) gameInfo {
	path = strings.ToLower(filepath.ToSlash(path))
	var best gameInfo
	size := 0
	for r := rules; r != nil; r = r.next {
		if len(r.suffix) > size && (path == r.suffix || strings.HasSuffix(path, "/"+r.suffix)) {
			best = r.game
			size = len(r.suffix)
		}
	}
	return best
}
func inspect(pid uint32, rules *rule) playing {
	h, e := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if e != nil {
		return playing{}
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_PATH)
	n := uint32(len(buf))
	err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n)
	if errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) {
		buf = make([]uint16, 32768)
		n = uint32(len(buf))
		err = windows.QueryFullProcessImageName(h, 0, &buf[0], &n)
	}
	if err != nil {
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

// Avoid allocating two strings for every unrelated process in a snapshot.
// The slow path retains Windows Unicode decoding and case handling.
func (db index) lookup(exe *[windows.MAX_PATH]uint16) *rule {
	var lower [windows.MAX_PATH]byte
	for i, c := range exe {
		if c == 0 {
			return db[string(lower[:i])]
		}
		if c > 127 {
			return db[strings.ToLower(windows.UTF16ToString(exe[:]))]
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		lower[i] = byte(c)
	}
	return db[string(lower[:])]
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
		rules := db.lookup(&p.ExeFile)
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
func (d *detector) shouldScan() bool {
	d.Lock()
	defer d.Unlock()
	return !d.disabled && d.native == 0
}
func (d *detector) run(h *hosts, cfg *tls.Config) {
	dir := bridgeDir()
	data, updates := catalog.Start(dir)
	var db index
	var steam map[uint32]gameInfo
	var session steamSession

	var next time.Time
	for {
		time.Sleep(3 * time.Second)
		select {
		case data = <-updates:
			db = nil
			steam = nil
			updates = nil
		default:
		}
		if !d.shouldScan() {
			next = time.Time{}
			continue
		}
		if db == nil {
			db, steam = parseIndex(data)
			log.Printf("Game detection ready (%d executable names, %d Steam AppIDs)", len(db), len(steam))
		}
		g, e := db.scan()
		if e != nil {
			continue
		}
		g = session.detect(dir, steam, g)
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
