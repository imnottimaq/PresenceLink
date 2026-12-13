package main

import (
	"crypto/tls"
	"fmt"
	"github.com/Microsoft/go-winio"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

func TestBridge(t *testing.T) {
	path := fmt.Sprintf("\\\\.\\pipe\\bridge-test-%d", os.Getpid())
	d, e := winio.ListenPipe(path, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	seed := make([]byte, 16)
	srv := config(seed, true)
	go func() {
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			go serve(tls.Server(c, srv), path)
		}
	}()
	if bad, e := tls.Dial("tcp4", l.Addr().String(), config([]byte("wrong"), false)); e == nil {
		bad.Close()
		t.Fatal("wrong key accepted")
	}
	game, e := winio.ListenPipe(path+"-game", nil)
	if e != nil {
		t.Fatal(e)
	}
	defer game.Close()
	go func() {
		c, e := game.Accept()
		if e == nil {
			relay(c, &hosts{manual: l.Addr().String()}, config(seed, false))
		}
	}()
	g, e := winio.DialPipe(path+"-game", nil)
	if e != nil {
		t.Fatal(e)
	}
	defer g.Close()
	send := func(c net.Conn, op uint32, s string) {
		if e := (frame{op, []byte(s)}).send(c); e != nil {
			t.Fatal(e)
		}
	}
	expect := func(c net.Conn, s string) {
		c.SetReadDeadline(time.Now().Add(5 * time.Second))
		f, e := read(c)
		if e != nil || !strings.Contains(string(f.data), s) {
			t.Fatalf("expected %s got %s %v", s, f.data, e)
		}
	}
	send(g, 0, "{\"v\":1,\"client_id\":\"123\"}")
	for i := 0; i < 2; i++ {
		c, e := d.Accept()
		if e != nil {
			t.Fatal(e)
		}
		expect(c, "\"v\":1")
		send(c, 1, "{\"evt\":\"READY\"}")
		if i == 0 {
			expect(g, "READY")
			send(g, 1, "{\"cmd\":\"SET_ACTIVITY\",\"args\":{\"pid\":9,\"activity\":{\"details\":\"hello\"}}}")
		}
		expect(c, "hello")
		send(c, 1, "{\"nonce\":\"ok\"}")
		expect(g, "ok")
		c.Close()
	}
	if _, e := filter(frame{1, []byte("{\"cmd\":\"AUTHORIZE\"}")}, false); e == nil {
		t.Fatal("unexpected command accepted")
	}
}
func TestDiscovery(t *testing.T) {
	seed := []byte("test")
	ip := net.ParseIP("10.20.30.40")
	b := beacon(seed, ip, 1000)
	if !valid(seed, ip, b, 1001) || valid([]byte("other"), ip, b, 1000) || valid(seed, ip, b, 1121) || valid(seed, net.ParseIP("10.20.30.41"), b, 1000) || valid(seed, ip, b[:10], 1000) {
		t.Fatal("beacon validation")
	}
	now := time.Now()
	h := hosts{manual: "saved", found: "new", seen: now}
	if a, m := h.targets(now); a != "new" || m != "saved" {
		t.Fatal("order")
	}
	if a, m := h.targets(now.Add(7 * time.Second)); a != "" || m != "saved" {
		t.Fatal("expired")
	}
	h.manual = h.found
	if a, m := h.targets(now); a != "new" || m != "" {
		t.Fatal("duplicate")
	}
}
func TestTrayStatus(t *testing.T) {
	h := &hosts{}
	if i, _ := trayStatus(nil, 0, 0); i != 0 {
		t.Fatal("host not idle")
	}
	if i, _ := trayStatus(h, 0, 0); i != 2 {
		t.Fatal("should search")
	}
	h.seen = time.Now()
	h.found = "10.20.30.40:47835"
	if i, s := trayStatus(h, 0, 0); i != 0 || !strings.Contains(s, "10.20.30.40") {
		t.Fatal(s)
	}
	if i, _ := trayStatus(h, 1, 0); i != 1 {
		t.Fatal("active connection")
	}
}
