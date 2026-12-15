package main

import (
	"crypto/tls"
	"errors"
	"log"
	"net"
	"time"
)

func serve(c *tls.Conn, path string) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	if c.Handshake() != nil {
		return
	}
	switch c.ConnectionState().NegotiatedProtocol {
	case pairProtocol:
		acceptPair(c)
		return
	case probeProtocol:
		d, e := discordDial(path)
		if e != nil {
			c.Write([]byte{0})
		} else {
			d.Close()
			c.Write([]byte{1})
		}
		return
	}
	first, err := read(c)
	if err != nil {
		return
	}
	first, err = filter(first, true)
	if err != nil {
		return
	}
	d, err := discordDial(path)
	if err != nil {
		log.Print("Waiting for Discord desktop")
		return
	}
	defer d.Close()
	c.SetDeadline(time.Time{})
	if first.send(d) != nil {
		return
	}
	active.Add(1)
	defer active.Add(-1)
	log.Print("Connected to Discord")
	go func() {
		defer c.Close()
		for {
			f, e := read(d)
			if e != nil || f.send(c) != nil {
				return
			}
		}
	}()
	for {
		f, e := read(c)
		if e != nil {
			return
		}
		f, e = filter(f, false)
		if e != nil || f.send(d) != nil {
			return
		}
	}
}

func runHost(seed []byte, dir, path string, noTray bool) error {
	cfg := serverTLS(seed)
	l, e := net.Listen("tcp4", ":"+port)
	if e != nil {
		return e
	}
	defer l.Close()
	startControls(nil, cfg, dir, path, false)
	if !noTray {
		go hostTray(dir, func() { l.Close() })
	}
	go announce(seed)
	log.Print("Broadcasting on UDP 47836")
	log.Print("Waiting for games on TCP " + port)
	for {
		c, e := l.Accept()
		if errors.Is(e, net.ErrClosed) {
			return nil
		}
		if e != nil {
			return e
		}
		if !c.RemoteAddr().(*net.TCPAddr).IP.IsPrivate() {
			c.Close()
			continue
		}
		go serve(tls.Server(c, cfg), path)
	}
}
