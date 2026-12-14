package main

import (
	"os"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

type testWatcher chan string

func (w testWatcher) RegisterStatusNotifierItem(sender dbus.Sender, path string) *dbus.Error {
	w <- string(sender)
	return nil
}

func TestLinuxTray(t *testing.T) {
	if os.Getenv("PRESENCELINK_TEST_TRAY") != "1" {
		t.Skip("requires a private dbus-run-session")
	}
	bus, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	const watcher = "org.kde.StatusNotifierWatcher"
	registered := make(testWatcher, 1)
	if err = bus.Export(registered, "/StatusNotifierWatcher", watcher); err != nil {
		t.Fatal(err)
	}
	reply, err := bus.RequestName(watcher, dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatal("cannot start test watcher", reply, err)
	}
	done := make(chan struct{})
	dir := t.TempDir()
	go linuxTray(&hosts{}, dir, false, func() { close(done) })
	var name string
	select {
	case name = <-registered:
	case <-time.After(4 * time.Second):
		t.Fatal("tray did not register")
	}
	item := bus.Object(name, "/StatusNotifierItem")
	property := func(key string) dbus.Variant {
		v, e := item.GetProperty("org.kde.StatusNotifierItem." + key)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	dot := func() [4]byte {
		var pixels []struct {
			Width, Height int32
			Data          []byte
		}
		if err := property("IconPixmap").Store(&pixels); err != nil || len(pixels) != 1 || len(pixels[0].Data) != 64*64*4 {
			t.Fatal("invalid icon", err)
		}
		// StatusNotifierItem pixels are ARGB. Sample the center of the status dot.
		const offset = (49*64 + 14) * 4
		return [4]byte(pixels[0].Data[offset:])
	}
	if dot() != [4]byte{255, 255, 181, 47} {
		t.Fatal("expected amber dot")
	}
	active.Add(1)
	defer active.Add(-1)
	deadline := time.Now().Add(4 * time.Second)
	for dot() != [4]byte{255, 54, 231, 140} {
		if time.Now().After(deadline) {
			t.Fatal("icon did not turn green")
		}
		time.Sleep(50 * time.Millisecond)
	}
	menu := bus.Object(name, property("Menu").Value().(dbus.ObjectPath))
	const iface = "com.canonical.dbusmenu."
	type node struct {
		ID       int32
		Props    map[string]dbus.Variant
		Children []dbus.Variant
	}
	var root node
	var rev uint32
	if err := menu.Call(iface+"GetLayout", 0, int32(0), int32(-1), []string{}).Store(&rev, &root); err != nil {
		t.Fatal(err)
	}
	click := func(title string) {
		for _, child := range root.Children {
			var n node
			if err := child.Store(&n); err != nil {
				t.Fatal(err)
			}
			if n.Props["label"].Value() == title {
				if err := menu.Call(iface+"Event", 0, n.ID, "clicked", dbus.MakeVariant(int32(0)), uint32(0)).Err; err != nil {
					t.Fatal(err)
				}
				return
			}
		}
		t.Fatalf("missing menu item %q", title)
	}
	click("Steam integration")
	for steamEnabled(dir) {
		if time.Now().After(deadline) {
			t.Fatal("preference not saved")
		}
		time.Sleep(20 * time.Millisecond)
	}
	click("Quit PresenceLink")
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("quit ignored")
	}
}
