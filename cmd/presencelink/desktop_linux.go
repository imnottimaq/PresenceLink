package main

import (
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

func linuxServer(noTray bool) error {
	path := filepath.Join(configDir, "host-key")
	b, e := os.ReadFile(path)
	if os.IsNotExist(e) {
		b = make([]byte, 16)
		rand.Read(b)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		_, e = f.Write(b)
		f.Close()
	}
	if e != nil {
		return e
	}
	if len(b) != 16 {
		return errors.New("invalid host key")
	}
	if st, e := os.Stdout.Stat(); e == nil && st.Mode()&os.ModeCharDevice != 0 {
		fmt.Println("Private pairing code:", enc.EncodeToString(b))
	}
	return runHost(b, configDir, "", noTray)
}
func hostTray(dir string, quit func()) { linuxTray(nil, dir, true, quit) }
func discordDial(path string) (net.Conn, error) {
	root := filepath.Dir(socketPath())
	paths := []string{socketPath()}
	for _, id := range []string{"com.discordapp.Discord", "dev.vencord.Vesktop"} {
		paths = append(paths, filepath.Join(root, "app", id, "discord-ipc-0"), filepath.Join(root, ".flatpak", id, "xdg-run", "discord-ipc-0"))
	}
	if path != "" {
		paths = []string{path}
	}
	for _, p := range paths {
		if info, e := os.Stat(p); e == nil && ownedSocket(info) {
			if c, e := net.DialTimeout("unix", p, time.Second); e == nil {
				return c, nil
			}
		}
	}
	return nil, errors.New("no active Discord or Vesktop socket for this user")
}
func openWindow(url string) {
	if err := exec.Command("xdg-open", url).Run(); err != nil {
		log.Print("Cannot open browser. Use the settings URL printed in the terminal.")
	}
}
func desktopNotify(msg string) {
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" && os.Getenv("XDG_RUNTIME_DIR") == "" {
		return
	}
	bus, e := dbus.SessionBus()
	if e != nil {
		return
	}
	bus.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications").Call("org.freedesktop.Notifications.Notify", dbus.FlagNoReplyExpected, "PresenceLink", uint32(0), "network-transmit-receive", "PresenceLink", msg, []string{}, map[string]dbus.Variant{}, int32(4500))
}
func startupEnabled() bool {
	return exec.Command("systemctl", "--user", "is-enabled", "--quiet", "presencelink.service").Run() == nil
}
func setStartup(enabled bool) error {
	action := "disable"
	if enabled {
		action = "enable"
	}
	out, e := exec.Command("systemctl", "--user", action, "presencelink.service").CombinedOutput()
	if e != nil {
		return fmt.Errorf("install the user service first. %s", strings.TrimSpace(string(out)))
	}
	return nil
}
func saveFallback(dir, addr string) error {
	_, _, e := readPair(filepath.Join(dir, "pairing"), false, addr)
	return e
}
func serviceMatches(host bool) bool {
	base, e := os.UserConfigDir()
	if e != nil {
		return false
	}
	b, e := os.ReadFile(filepath.Join(base, "systemd/user/presencelink.service"))
	return e == nil && strings.Contains(string(b), " --server") == host
}
func binaryName() string { return "presencelink" }
