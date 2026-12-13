package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const runKey = "Software\\Microsoft\\Windows\\CurrentVersion\\Run"

func startupName() string { return "DiscordLANBridge" + role }
func startupEnabled() bool {
	k, e := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if e != nil {
		return false
	}
	defer k.Close()
	value, _, e := k.GetStringValue(startupName())
	return e == nil && value != ""
}
func setStartup(on bool) error {
	k, _, e := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if e != nil {
		return e
	}
	defer k.Close()
	if !on {
		e = k.DeleteValue(startupName())
		if errors.Is(e, registry.ErrNotExist) {
			return nil
		}
		return e
	}
	path, e := os.Executable()
	if e != nil {
		return e
	}
	return k.SetStringValue(startupName(), windows.ComposeCommandLine([]string{path, "--background"}))
}
func bridgeDir() string { return filepath.Join(os.Getenv("LOCALAPPDATA"), "DiscordLANBridge") }
func openLog() (*os.File, error) {
	dir := bridgeDir()
	if e := os.MkdirAll(dir, 0700); e != nil {
		return nil, e
	}
	return os.OpenFile(filepath.Join(dir, strings.ToLower(role)+".log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
}
func interactiveConsole() {
	windows.NewLazySystemDLL("kernel32.dll").NewProc("AllocConsole").Call()
	if in, e := os.Open("CONIN$"); e == nil {
		os.Stdin = in
		input = bufio.NewReader(in)
	}
	if out, e := os.OpenFile("CONOUT$", os.O_WRONLY, 0); e == nil {
		os.Stdout = out
		log.SetOutput(io.MultiWriter(log.Writer(), out))
	}
}

// The tray runs in the worker. A clean exit (Quit) always ends supervision.
func supervise(background bool) error {
	path, e := os.Executable()
	if e != nil {
		return e
	}
	mutex, e := windows.CreateMutex(nil, false, wide("Local\\DiscordLANBridgeSupervisor"+role))
	if mutex != 0 {
		defer windows.CloseHandle(mutex)
	}
	if errors.Is(e, windows.ERROR_ALREADY_EXISTS) {
		return nil
	}
	if e != nil {
		return e
	}
	delay := 2 * time.Second
	for {
		arg := "--interactive-worker"
		if background {
			arg = "--worker"
		}
		cmd := exec.Command(path, arg)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: background}
		cmd.Stderr = log.Writer()
		started := time.Now()
		e = cmd.Run()
		if e == nil {
			return nil
		}
		if !background && cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 64 {
			return e
		}
		if time.Since(started) > time.Minute {
			delay = 2 * time.Second
		}
		log.Printf("Bridge exited unexpectedly (%v). Restarting in %v", e, delay)
		time.Sleep(delay)
		delay = min(delay*2, time.Minute)
		background = true
	}
}
func main() {
	arg := ""
	if len(os.Args) > 1 {
		arg = os.Args[1]
	}
	if arg == "--enable-startup" || arg == "--disable-startup" {
		if setStartup(arg == "--enable-startup") != nil {
			os.Exit(1)
		}
		return
	}
	f, e := openLog()
	if e == nil {
		defer f.Close()
		log.SetOutput(f)
	}
	switch arg {
	case "--worker", "--interactive-worker":
		if arg == "--interactive-worker" {
			interactiveConsole()
		}
		if e := run(); e != nil {
			log.Print(e)
			if arg == "--interactive-worker" {
				ask("Press Enter to close.")
				os.Exit(64)
			}
			os.Exit(1)
		}
	case "", "--background":
		if e := supervise(arg == "--background"); e != nil {
			log.Print(fmt.Errorf("supervisor: %w", e))
			os.Exit(1)
		}
	default:
		os.Exit(64)
	}
}
