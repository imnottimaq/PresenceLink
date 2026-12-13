package main

import (
	"bytes"
	"crypto/tls"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLinuxSocket(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)
	path := socketPath()
	if path != filepath.Join(dir, "discord-ipc-0") {
		t.Fatal(path)
	}
	if e := os.WriteFile(path, []byte("keep"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := listenIPC(path); e == nil {
		t.Fatal("replaced regular file")
	}
	if b, _ := os.ReadFile(path); string(b) != "keep" {
		t.Fatal("file altered")
	}
	if e := os.Remove(path); e != nil {
		t.Fatal(e)
	}
	l, e := listenIPC(path)
	if e != nil {
		t.Fatal(e)
	}
	if info, e := os.Stat(path); e != nil || info.Mode().Perm() != 0600 {
		t.Fatal("socket permissions")
	}
	if _, e = listenIPC(path); e == nil {
		t.Fatal("replaced active socket")
	}
	l.SetUnlinkOnClose(false)
	l.Close()
	recovered, e := listenIPC(path)
	if e != nil {
		t.Fatal(e)
	}
	recovered.Close()
	if _, e = os.Lstat(path); !os.IsNotExist(e) {
		t.Fatal("socket not cleaned up")
	}
}
func TestPairing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pairing")
	code := enc.EncodeToString(make([]byte, 16))
	if e := os.WriteFile(path, []byte(code), 0600); e != nil {
		t.Fatal(e)
	}
	if _, _, e := readPair(path, false, "8.8.8.8"); e == nil {
		t.Fatal("public address accepted")
	}
	if _, _, e := readPair(path, false, "10.20.30.40"); e != nil {
		t.Fatal(e)
	}
	if _, addr, e := readPair(path, false, ""); e != nil || addr != "10.20.30.40" {
		t.Fatal(addr, e)
	}
	if _, addr, e := readPair(path, false, "auto"); e != nil || addr != "" {
		t.Fatal(addr, e)
	}
	if info, e := os.Stat(path); e != nil || info.Mode().Perm() != 0600 {
		t.Fatal("pairing permissions")
	}
}
func TestSteamLaunchID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cmdline")
	for raw, want := range map[string]uint32{
		"reaper\x00SteamLaunch\x00AppId=730\x00--\x00game": 730,
		"reaper\x00SteamLaunch\x00--\x00AppId=730":         0,
		"reaper\x00SteamLaunch\x00AppId=bad\x00--":         0,
	} {
		if e := os.WriteFile(path, []byte(raw), 0600); e != nil {
			t.Fatal(e)
		}
		if launchID(path) != want {
			t.Fatal("AppID mismatch")
		}
	}
	db, _ := parseIndex("linux:bin/game\t123\tLinux game\n")
	if match(db["game"], "/game/bin/game").id != "123" {
		t.Fatal("Linux path")
	}
}
func TestLinuxRelay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "discord-ipc-0")
	ipc, e := listenIPC(path)
	if e != nil {
		t.Fatal(e)
	}
	defer ipc.Close()
	seed := make([]byte, 16)
	host, e := tls.Listen("tcp4", "127.0.0.1:0", config(seed, true))
	if e != nil {
		t.Fatal(e)
	}
	defer host.Close()
	game, e := net.Dial("unix", path)
	if e != nil {
		t.Fatal(e)
	}
	defer game.Close()
	game.SetDeadline(time.Now().Add(5 * time.Second))
	in, e := ipc.Accept()
	if e != nil {
		t.Fatal(e)
	}
	go relay(in, &hosts{manual: host.Addr().String()}, config(seed, false))
	hello := frame{0, []byte("{\"v\":1,\"client_id\":\"123\"}")}
	if e = hello.send(game); e != nil {
		t.Fatal(e)
	}
	remote, e := host.Accept()
	if e != nil {
		t.Fatal(e)
	}
	defer remote.Close()
	remote.SetDeadline(time.Now().Add(5 * time.Second))
	f, e := read(remote)
	if e != nil || !bytes.Equal(f.data, hello.data) {
		t.Fatal("handshake", e)
	}
	ready := frame{1, []byte("{\"evt\":\"READY\"}")}
	if e = ready.send(remote); e != nil {
		t.Fatal(e)
	}
	f, e = read(game)
	if e != nil || !strings.Contains(string(f.data), "READY") {
		t.Fatal(e)
	}
	activity := frame{1, []byte("{\"cmd\":\"SET_ACTIVITY\",\"args\":{\"activity\":{\"details\":\"Linux\"}}}")}
	if e = activity.send(game); e != nil {
		t.Fatal(e)
	}
	f, e = read(remote)
	if e != nil || !bytes.Equal(f.data, activity.data) {
		t.Fatal("activity", e)
	}
}
