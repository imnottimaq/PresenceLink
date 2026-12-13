package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

func localLibrary(path string) bool { return filepath.IsAbs(path) && !strings.HasPrefix(path, "//") }

// Steam's reaper runs for the lifetime of a SteamLaunch session, including
// Proton games. Only the launcher prefix before "--" identifies the app.
func launchID(path string) uint32 {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 4096))
	if err != nil {
		return 0
	}
	args := bytes.Split(raw, []byte{0})
	if len(args) < 4 || string(args[1]) != "SteamLaunch" {
		return 0
	}
	for _, arg := range args[2:] {
		if string(arg) == "--" {
			break
		}
		if num, ok := strings.CutPrefix(string(arg), "AppId="); ok {
			id, err := strconv.ParseUint(num, 10, 32)
			if err == nil && id > 0 {
				return uint32(id)
			}
		}
	}
	return 0
}

func steamRoot(exe string) string {
	home, _ := os.UserHomeDir()
	for _, root := range []string{filepath.Dir(filepath.Dir(exe)), filepath.Join(home, ".steam/steam"), filepath.Join(home, ".local/share/Steam"), filepath.Join(home, ".var/app/com.valvesoftware.Steam/data/Steam"), filepath.Join(home, "snap/steam/common/.local/share/Steam")} {
		if info, e := os.Stat(filepath.Join(root, "steamapps")); e == nil && info.IsDir() {
			return root
		}
	}
	return ""
}

func bootTime() int64 {
	data, _ := os.ReadFile("/proc/stat")
	for line := range strings.SplitSeq(string(data), "\n") {
		if value, ok := strings.CutPrefix(line, "btime "); ok {
			n, _ := strconv.ParseInt(value, 10, 64)
			return n
		}
	}
	return 0
}

var boot = bootTime()

func processStart(dir string) int64 {
	// /proc/PID/stat field 22 is in USER_HZ ticks (100 on amd64 and arm64).
	data, e := os.ReadFile(filepath.Join(dir, "stat"))
	if e != nil || boot == 0 {
		return 0
	}
	end := bytes.LastIndexByte(data, ')')
	if end < 0 {
		return 0
	}
	fields := bytes.Fields(data[end+1:])
	if len(fields) < 20 {
		return 0
	}
	n, e := strconv.ParseInt(string(fields[19]), 10, 64)
	if e != nil {
		return 0
	}
	return boot + n/100
}

func (s *steamSession) scanGames(dir string, db index, games map[uint32]gameInfo) (playing, error) {
	entries, e := os.ReadDir("/proc")
	if e != nil {
		return playing{}, e
	}
	useSteam := steamEnabled(dir)
	var best playing
	var id uint32
	var started int64
	var launcher string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, e := strconv.ParseUint(entry.Name(), 10, 32)
		if e != nil {
			continue
		}
		proc := filepath.Join("/proc", entry.Name())
		info, e := entry.Info()
		if e != nil || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) {
			continue
		}
		exe, e := os.Readlink(filepath.Join(proc, "exe"))
		if e != nil {
			continue
		}
		base := strings.ToLower(filepath.Base(exe))
		if useSteam && base == "reaper" {
			app := launchID(filepath.Join(proc, "cmdline"))
			if app != 0 {
				if start := processStart(proc); start > started {
					id, started, launcher = app, start, exe
				}
			}
			continue
		}
		if rules := db[base]; rules != nil {
			g := match(rules, exe)
			if g.id != "" {
				if start := processStart(proc); start > best.started {
					best = playing{g, uint32(pid), start}
				}
			}
		}
	}
	root := ""
	if id != 0 && games[id].id == "" && id != s.id {
		root = steamRoot(launcher)
	}
	return s.choose(id, root, games, best, started), nil
}
