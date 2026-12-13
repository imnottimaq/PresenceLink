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
	"unicode/utf8"
)

const steamDiscordID = "1441992353979170936"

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
