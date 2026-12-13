package main

import (
	"golang.org/x/sys/windows"
	"lanbridge/internal/catalog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLiveProcessScan(t *testing.T) {
	dir := t.TempDir()
	if err := catalog.ToggleUpdates(dir); err != nil {
		t.Fatal(err)
	}
	data, _ := catalog.Start(dir)
	db, steam := parseIndex(data)
	if steam[730].name != "Counter-Strike 2" || len(steam) < 10000 {
		t.Fatal("Steam catalog")
	}
	if len(db) < 5000 {
		t.Fatal("missing catalog")
	}
	if g := match(db["cs2.exe"], "C:/games/WIN64/CS2.EXE"); g.name != "Counter-Strike 2" {
		t.Fatal(g)
	}
	if g := match(db["cs2.exe"], "C:/games/notwin64/cs2.exe"); g.id != "" {
		t.Fatal(g)
	}
	if g := match(db["javaw.exe"], "C:/java/bin/javaw.exe"); g.id != "" {
		t.Fatal(g)
	}
	// Use the test process as a synthetic catalog entry, without publishing.
	path, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	name := strings.ToLower(filepath.Base(path))
	entry := gameInfo{"123", "Test Game"}
	mock := index{name: {suffix: name, game: entry}}
	g, e := mock.scan()
	if e != nil || g.pid != uint32(os.Getpid()) || g.gameInfo != entry || g.started > time.Now().Unix() || g.started < time.Now().Unix()-60 {
		t.Fatal(g, e)
	}
}
func TestAutomaticPresence(t *testing.T) {
	c, peer := net.Pipe()
	defer peer.Close()
	peer.SetDeadline(time.Now().Add(4 * time.Second))
	game := playing{gameInfo{"123", "Example"}, 97, 1712345678}
	d := &detector{current: game, conn: c}
	go d.publish(c, game)
	f, e := read(peer)
	if e != nil || f.op != 0 || !strings.Contains(string(f.data), "123") {
		t.Fatal(f, e)
	}
	(frame{1, []byte("{\"evt\":\"READY\"}")}).send(peer)
	f, e = read(peer)
	if e != nil || !activity(f) || !nativePresence(f) || !strings.Contains(string(f.data), "1712345678") {
		t.Fatal(f, e)
	}
	(frame{1, []byte("{\"cmd\":\"SET_ACTIVITY\",\"nonce\":\"auto\"}")}).send(peer)
	(frame{3, []byte("ping")}).send(peer)
	f, e = read(peer)
	if e != nil || f.op != 4 {
		t.Fatal(e)
	}
	if _, s := d.status(); s != "Example" {
		t.Fatal(s)
	}
	d.nativeChange(1)
	if _, e = read(peer); e == nil {
		t.Fatal("native did not close fallback")
	}
	if d.eligible(game) {
		t.Fatal("native priority")
	}
	d.nativeChange(-1)
	if !d.eligible(game) {
		t.Fatal("automatic presence did not resume")
	}
	dir := t.TempDir()
	d.toggle(dir)
	if enabled, _ := d.status(); enabled {
		t.Fatal("toggle off")
	}
	if _, e = os.Stat(filepath.Join(dir, "detection.off")); e != nil {
		t.Fatal(e)
	}
	d.toggle(dir)
	if enabled, _ := d.status(); !enabled {
		t.Fatal("toggle on")
	}
}

func TestRuleCollision(t *testing.T) {
	for _, data := range []string{
		"game.exe\t1\tGeneric\nbin/game.exe\t2\tSpecific\n",
		"bin/game.exe\t2\tSpecific\ngame.exe\t1\tGeneric\n",
	} {
		db, _ := parseIndex(data)
		if match(db["game.exe"], "C:/test/bin/game.exe").id != "2" || match(db["game.exe"], "C:/test/notbin/game.exe").id != "1" {
			t.Fatal("expected longest matching path component")
		}
	}
}

func TestProcessLookup(t *testing.T) {
	db, _ := parseIndex("bin/game.exe\t1\tGame\n????.exe\t2\tUnicode\n")
	for name, want := range map[string]string{"GAME.ExE": "1", "????.EXE": "2", "other.exe": ""} {
		var buf [windows.MAX_PATH]uint16
		copy(buf[:], windows.StringToUTF16(name))
		r := db.lookup(&buf)
		if r == nil && want != "" || r != nil && r.game.id != want {
			t.Fatal(name)
		}
	}
}
func TestNativePausesScan(t *testing.T) {
	var d detector
	d.nativeChange(1)
	d.nativeChange(1)
	d.nativeChange(-1)
	if d.shouldScan() {
		t.Fatal("scanning while native RPC is active")
	}
	d.nativeChange(-1)
	if !d.shouldScan() {
		t.Fatal("detection did not resume")
	}
	d.disabled = true
	if d.shouldScan() {
		t.Fatal("detection disabled")
	}
}
