package main

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const steamDiscordID = "1441992353979170936"
const steamKey = "Software\\Valve\\Steam"

func steamEnabled(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "steam.off"))
	return os.IsNotExist(err)
}
func toggleSteam(dir string) error {
	path := filepath.Join(dir, "steam.off")
	if steamEnabled(dir) {
		return os.WriteFile(path, nil, 0600)
	}
	return os.Remove(path)
}

func steamApp() (uint32, string) {
	key, e := registry.OpenKey(registry.CURRENT_USER, steamKey, registry.QUERY_VALUE)
	if e != nil {
		return 0, ""
	}
	defer key.Close()
	id, _, e := key.GetIntegerValue("RunningAppID")
	if e != nil || id == 0 || id > 0xffffffff {
		return 0, ""
	}
	// Ignore stale state after Steam crashes or another Windows session signs in.
	active, e := registry.OpenKey(registry.CURRENT_USER, steamKey+"\\ActiveProcess", registry.QUERY_VALUE)
	if e != nil {
		return 0, ""
	}
	defer active.Close()
	pid, _, e := active.GetIntegerValue("pid")
	if e != nil || pid == 0 {
		return 0, ""
	}
	var session, other uint32
	if windows.ProcessIdToSessionId(uint32(os.Getpid()), &session) != nil || windows.ProcessIdToSessionId(uint32(pid), &other) != nil || session != other {
		return 0, ""
	}
	h, e := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if e != nil {
		return 0, ""
	}
	defer windows.CloseHandle(h)
	var buf [1024]uint16
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) != nil || !strings.EqualFold(filepath.Base(windows.UTF16ToString(buf[:n])), "steam.exe") {
		return 0, ""
	}
	root, _, _ := key.GetStringValue("SteamPath")
	return uint32(id), root
}

// Steam's libraryfolders.vdf and appmanifest files use quoted KeyValues.
// Only read the library paths, app ID and title. Never access account data.
var steamField = regexp.MustCompile("(?i)^\\s*\"(path|appid|name)\"\\s+\"((?:[^\"\\\\]|\\\\.)*)\"\\s*$")

func steamFields(path string) map[string][]string {
	out := map[string][]string{}
	f, e := os.Open(path)
	if e != nil {
		return out
	}
	defer f.Close()
	scanner := bufio.NewScanner(io.LimitReader(f, 4<<20))
	for scanner.Scan() {
		m := steamField.FindStringSubmatch(scanner.Text())
		if m == nil {
			continue
		}
		k := strings.ToLower(m[1])
		v := strings.NewReplacer("\\\\", "\\", "\\\"", "\"").Replace(m[2])
		out[k] = append(out[k], v)
	}
	return out
}
func localLibrary(p string) bool {
	return filepath.IsAbs(p) && len(filepath.VolumeName(p)) == 2
}
func manifestName(root string, id uint32) string {
	if !localLibrary(root) {
		return ""
	}
	libs := steamFields(filepath.Join(root, "steamapps", "libraryfolders.vdf"))["path"]
	app := strconv.FormatUint(uint64(id), 10)
	for _, lib := range append([]string{root}, libs...) {
		if !localLibrary(lib) {
			continue
		}
		data := steamFields(filepath.Join(lib, "steamapps", "appmanifest_"+app+".acf"))
		if len(data["appid"]) == 0 || data["appid"][0] != app || len(data["name"]) == 0 {
			continue
		}
		title := strings.Join(strings.Fields(data["name"][0]), " ")
		if title != "" && utf8.ValidString(title) && !strings.ContainsRune(title, 0) {
			return title
		}
	}
	return ""
}

type steamSession struct {
	id      uint32
	started int64
	title   string
}

func (s *steamSession) choose(id uint32, root string, games map[uint32]gameInfo, exe playing, now int64) playing {
	if id == 0 {
		*s = steamSession{}
		return exe
	}
	if id != s.id {
		*s = steamSession{id: id, started: now}
		if games[id].id == "" {
			s.title = manifestName(root, id)
		}
	}
	game := games[id]
	if game.id == "" {
		if exe.id != "" || s.title == "" {
			return exe
		}
		game = gameInfo{steamDiscordID, s.title}
	}
	if exe.id == game.id {
		return exe
	}
	return playing{game, uint32(os.Getpid()), s.started}
}
func (s *steamSession) detect(dir string, games map[uint32]gameInfo, exe playing) playing {
	if !steamEnabled(dir) {
		*s = steamSession{}
		return exe
	}
	id, root := steamApp()
	return s.choose(id, root, games, exe, time.Now().Unix())
}

func activityBody(g playing) []byte {
	a := map[string]any{"type": 0, "timestamps": map[string]int64{"start": g.started}}
	if g.id == steamDiscordID {
		title := g.name
		for len(title) > 128 {
			_, size := utf8.DecodeLastRuneInString(title)
			title = title[:len(title)-size]
		}
		if len(title) < 2 {
			title = "Steam: " + title
		}
		a["details"] = title
	}
	data, _ := json.Marshal(map[string]any{"cmd": "SET_ACTIVITY", "args": map[string]any{"pid": g.pid, "activity": a}, "nonce": "auto"})
	return data
}
