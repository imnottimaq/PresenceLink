package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func hostTray(dir string, quit func()) { tray(nil, dir) }
func openWindow(url string) {
	p := wide(url)
	shell32.NewProc("ShellExecuteW").Call(0, 0, uintptr(unsafe.Pointer(p)), 0, 0, 1)
	runtime.KeepAlive(p)
}

var balloons = make(chan string, 4)

func desktopNotify(msg string) {
	select {
	case balloons <- msg:
	default:
	}
}
func showBalloon(n notification, msg string) {
	n.flags = 16
	copy(n.title[:], windows.StringToUTF16("PresenceLink"))
	copy(n.info[:], windows.StringToUTF16(msg))
	n.infoFlags = 1
	notify.Call(1, uintptr(unsafe.Pointer(&n)))
}
func saveFallback(dir, addr string) error {
	p := filepath.Join(dir, "Game.txt")
	b, e := os.ReadFile(p)
	if e != nil {
		return e
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return errors.New("missing pairing")
	}
	if addr == "auto" {
		addr = ""
	}
	return writePrivate(p, []byte(strings.TrimSpace(addr+" "+f[len(f)-1])))
}
func serviceMatches(host bool) bool { return true }
func binaryName() string {
	if role == "Host" {
		return "DiscordPC.exe"
	}
	return "GamingPC.exe"
}
