package main

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const steamKey = "Software\\Valve\\Steam"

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

func localLibrary(p string) bool {
	return filepath.IsAbs(p) && len(filepath.VolumeName(p)) == 2
}

func (s *steamSession) scanGames(dir string, db index, games map[uint32]gameInfo) (playing, error) {
	g, e := db.scan()
	if e != nil {
		return playing{}, e
	}
	return s.detect(dir, games, g), nil
}
func (s *steamSession) detect(dir string, games map[uint32]gameInfo, exe playing) playing {
	if !steamEnabled(dir) {
		*s = steamSession{}
		return exe
	}
	id, root := steamApp()
	return s.choose(id, root, games, exe, time.Now().Unix())
}
