package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

var configDir string

func bridgeDir() string { return configDir }

func socketPath() string {
	for _, key := range []string{"XDG_RUNTIME_DIR", "TMPDIR", "TMP", "TEMP"} {
		if dir := os.Getenv(key); filepath.IsAbs(dir) {
			return filepath.Join(dir, "discord-ipc-0")
		}
	}
	return "/tmp/discord-ipc-0"
}

func ownedSocket(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(os.Getuid()) && info.Mode()&os.ModeSocket != 0
}

func listenIPC(path string) (*net.UnixListener, error) {
	// Recover only an abandoned socket owned by this user. An active Discord
	// client, symlink, regular file or foreign socket must never be replaced.
	if info, err := os.Lstat(path); err == nil {
		if !ownedSocket(info) {
			return nil, fmt.Errorf("refusing to replace %s", path)
		}
		c, e := net.DialTimeout("unix", path, time.Second)
		if e == nil {
			c.Close()
			return nil, fmt.Errorf("%s is active, quit Discord or the other bridge", path)
		}
		if !errors.Is(e, unix.ECONNREFUSED) {
			return nil, e
		}
		again, e := os.Lstat(path)
		if e != nil || !os.SameFile(info, again) {
			return nil, fmt.Errorf("socket changed at %s", path)
		}
		if e = os.Remove(path); e != nil {
			return nil, e
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	if err = os.Chmod(path, 0600); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

func readPair(path string, pair bool, host string) ([]byte, string, error) {
	var code, addr string
	if !pair {
		b, e := os.ReadFile(path)
		if e != nil && !os.IsNotExist(e) {
			return nil, "", e
		}
		fields := strings.Fields(string(b))
		if len(fields) > 2 {
			return nil, "", errors.New("invalid pairing file, run presencelink --pair")
		}
		if len(fields) > 0 {
			code = fields[0]
		}
		if len(fields) > 1 {
			addr = fields[1]
		}
	}
	save := code == "" || host != ""
	if code == "" {
		code = strings.ToUpper(ask("Discord PC pairing code (Enter to discover): "))
		if code == "" {
			var err error
			code, err = discoverPair(host)
			if err != nil {
				return nil, "", err
			}
		}
	}
	seed, e := enc.DecodeString(code)
	if e != nil || len(seed) != 16 || enc.EncodeToString(seed) != code {
		return nil, "", errors.New("missing or invalid pairing code, run presencelink --pair")
	}
	if host != "" {
		addr = host
	}
	if addr == "auto" {
		addr = ""
	}
	if addr != "" {
		ip := net.ParseIP(addr)
		if ip.To4() == nil || !ip.IsPrivate() {
			return nil, "", errors.New("--host must be a private IPv4 address or auto")
		}
	}
	if save {
		f, e := os.CreateTemp(filepath.Dir(path), "pair-*")
		if e != nil {
			return nil, "", e
		}
		defer os.Remove(f.Name())
		_, e = f.WriteString(strings.TrimSpace(code+" "+addr) + "\n")
		closeErr := f.Close()
		if e != nil {
			return nil, "", e
		}
		if closeErr != nil {
			return nil, "", closeErr
		}
		if e = os.Rename(f.Name(), path); e != nil {
			return nil, "", e
		}
	}
	return seed, addr, nil
}

func runLinux() error {
	pair := flag.Bool("pair", false, "save a new pairing code and exit")
	host := flag.String("host", "", "save a fallback private IPv4 address (auto clears it)")
	nativeOnly := flag.Bool("native-only", false, "forward native RPC only, without scanning processes")
	noTray := flag.Bool("no-tray", false, "disable the desktop tray icon")
	server := flag.Bool("server", false, "receive activity on this Discord or Vesktop desktop")
	wine := flag.Bool("wine", false, "run the Wine/Proton pipe bridge for this prefix")
	flag.Parse()
	if *wine {
		return wineBridge(flag.Args())
	}
	if flag.NArg() != 0 {
		return errors.New("unexpected arguments, use --help")
	}
	unix.Umask(0077)
	base, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	configDir = filepath.Join(base, "presencelink")
	if err = os.MkdirAll(configDir, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(configDir, "client.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return fmt.Errorf("cannot lock PresenceLink, check for a running instance: %w", err)
	}
	if *server {
		return linuxServer(*noTray)
	}
	seed, addr, err := readPair(filepath.Join(configDir, "pairing"), *pair, *host)
	if err != nil {
		return err
	}
	if *pair {
		log.Print("Pairing saved. Start presencelink to connect.")
		return nil
	}
	l, err := listenIPC(socketPath())
	if err != nil {
		return err
	}
	defer l.Close()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(stop)
	go func() { <-stop; l.Close() }()
	h := &hosts{}
	if addr != "" {
		h.manual = net.JoinHostPort(addr, port)
	}
	cfg := config(seed, false)
	go h.listen(seed)
	if !*nativeOnly {
		_, err := os.Stat(filepath.Join(configDir, "detection.off"))
		detection.disabled = !os.IsNotExist(err)
		go detection.run(h, cfg)
	}
	startControls(h, cfg, configDir, "", *nativeOnly)
	if !*noTray {
		go linuxTray(h, configDir, *nativeOnly, func() { l.Close() })
	}
	log.Printf("PresenceLink listening at %s", l.Addr())
	for {
		c, e := l.AcceptUnix()
		if errors.Is(e, net.ErrClosed) {
			return nil
		}
		if e != nil {
			return e
		}
		go relay(c, h, cfg)
	}
}
func main() {
	if err := runLinux(); err != nil {
		log.Fatal(err)
	}
}
