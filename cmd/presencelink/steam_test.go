package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestSteamSession(t *testing.T) {
	games := map[uint32]gameInfo{730: {"123", "CS2"}, 570: {"234", "Dota 2"}}
	var s steamSession
	first := s.choose(730, "", games, playing{}, 100)
	if first.name != "CS2" || first.started != 100 || first != s.choose(730, "", games, playing{}, 104) {
		t.Fatal("unstable start time")
	}
	if s.choose(570, "", games, playing{}, 110).started != 110 {
		t.Fatal("timer did not restart")
	}
	exe := playing{games[570], 11, 60}
	if s.choose(570, "", games, exe, 111) != exe {
		t.Fatal("lost process start time")
	}
	if s.choose(999, "", games, exe, 120) != exe {
		t.Fatal("missing executable fallback")
	}
	if s.choose(0, "", games, playing{}, 130).id != "" || s.id != 0 {
		t.Fatal("stale session")
	}
	if s.choose(730, "", games, playing{}, 140).started != 140 {
		t.Fatal("relaunch")
	}
}
func TestSteamManifest(t *testing.T) {
	root, lib := t.TempDir(), t.TempDir()
	write := func(base, file, data string) {
		dir := filepath.Join(base, "steamapps")
		if e := os.MkdirAll(dir, 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(filepath.Join(dir, file), []byte(data), 0600); e != nil {
			t.Fatal(e)
		}
	}
	write(root, "libraryfolders.vdf", "\"libraryfolders\"\n{\n\t\"path\"\t"+strconv.Quote(lib)+"\n}\n")
	title := "Example \"Game\""
	write(lib, "appmanifest_42.acf", "\"AppState\"\n{\n \"appid\" \"42\"\n \"name\" "+strconv.Quote(title)+"\n}")
	var s steamSession
	g := s.choose(42, root, nil, playing{}, 180)
	if g.id != steamDiscordID || g.name != title {
		t.Fatal(g)
	}
	var body struct {
		Args struct{ Activity struct{ Details string } }
	}
	if e := json.Unmarshal(activityBody(g), &body); e != nil || body.Args.Activity.Details != title {
		t.Fatal(e, string(activityBody(g)))
	}
	write(lib, "appmanifest_43.acf", "\"appid\" \"44\"\n\"name\" \"Wrong\"")
	if manifestName(root, 43) != "" || localLibrary("\\\\server\\share\\steam") {
		t.Fatal("unexpected library")
	}
	if !steamEnabled(root) || toggleSteam(root) != nil || steamEnabled(root) {
		t.Fatal("disable Steam")
	}
	if g, err := s.scanGames(root, index{}, nil); err != nil || g.id != "" || s.id != 0 {
		t.Fatal("opt out")
	}
	if toggleSteam(root) != nil || !steamEnabled(root) {
		t.Fatal("enable Steam")
	}
}
