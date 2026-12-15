package main

import (
	"crypto/tls"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFlatpakProbe(t *testing.T) {
	for _, sub := range []string{"app/com.discordapp.Discord", ".flatpak/dev.vencord.Vesktop/xdg-run"} {
		dir, e := os.MkdirTemp("", "pl")
		if e != nil {
			t.Fatal(e)
		}
		defer os.RemoveAll(dir)
		t.Setenv("XDG_RUNTIME_DIR", dir)
		root := filepath.Join(dir, sub)
		if err := os.MkdirAll(root, 0700); err != nil {
			t.Fatal(err)
		}
		ipc, e := listenIPC(filepath.Join(root, "discord-ipc-0"))
		if e != nil {
			t.Fatal(e)
		}
		l, e := net.Listen("tcp4", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		seed := make([]byte, 16)
		cfg := serverTLS(seed)
		go func() {
			c, e := l.Accept()
			if e == nil {
				serve(tls.Server(c, cfg), "")
			}
		}()
		p := controls{h: &hosts{manual: l.Addr().String()}, cfg: config(seed, false)}
		msg := p.diagnose()
		ipc.Close()
		l.Close()
		if !strings.Contains(msg, "Connection OK") {
			t.Fatal(msg)
		}
	}
}
