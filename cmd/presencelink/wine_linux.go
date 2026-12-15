package main

import (
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

var winePipe []byte

func wineBridge(args []string) error {
	if len(winePipe) == 0 {
		return errors.New("Wine helper missing, build with packaging/build-linux.sh")
	}
	if len(args) == 0 {
		for _, name := range []string{"wine", "wine64", "wine64-stable", "wine-stable"} {
			if path, e := exec.LookPath(name); e == nil {
				args = []string{path}
				break
			}
		}
		if len(args) == 0 {
			return errors.New("Wine not found. Specify a runner after --wine")
		}
	}
	path := socketPath()
	info, e := os.Stat(path)
	if e != nil || !ownedSocket(info) {
		return errors.New("start the Linux gaming client first")
	}
	dir, e := os.MkdirTemp("", "presencelink-wine-*")
	if e != nil {
		return e
	}
	defer os.RemoveAll(dir)
	helper := filepath.Join(dir, "winepipe.exe")
	if e = os.WriteFile(helper, winePipe, 0700); e != nil {
		return e
	}
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return e
	}
	defer l.Close()
	b := make([]byte, 32)
	rand.Read(b)
	cookie := fmt.Sprintf("%x", b)
	cmd := exec.Command(args[0], append(args[1:], helper)...)
	cmd.Env = append(os.Environ(), "PL_COOKIE="+cookie, fmt.Sprintf("PL_PORT=%d", l.Addr().(*net.TCPAddr).Port))
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if e = cmd.Start(); e != nil {
		return e
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go wineSession(c, cookie, path)
		}
	}()
	return cmd.Wait()
}
func wineSession(c net.Conn, cookie, path string) {
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(4 * time.Second))
	var header [65]byte
	if _, e := io.ReadFull(c, header[:]); e != nil || subtle.ConstantTimeCompare(header[:64], []byte(cookie)) != 1 {
		return
	}
	c.SetReadDeadline(time.Time{})
	if header[64] == 'C' {
		fmt.Println("Wine helper connected. Launch the game in the same prefix.")
		io.Copy(io.Discard, c)
		return
	}
	if header[64] != 'G' {
		return
	}
	ipc, e := net.DialTimeout("unix", path, 2*time.Second)
	if e != nil {
		return
	}
	defer ipc.Close()
	go func() { io.Copy(ipc, c); ipc.Close() }()
	io.Copy(c, ipc)
}
