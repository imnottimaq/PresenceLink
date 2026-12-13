package main

import (
	"errors"
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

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
