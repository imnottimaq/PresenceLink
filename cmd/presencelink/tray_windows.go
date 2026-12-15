package main

import (
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
	"lanbridge/internal/catalog"
)

// Win32 callbacks and all shell operations run on one message-pump thread.

var user32 = windows.NewLazySystemDLL("user32.dll")
var shell32 = windows.NewLazySystemDLL("shell32.dll")
var notify = shell32.NewProc("Shell_NotifyIconW")

var uiProcs sync.Map // fixed Win32 procedure names shared by the tray and scanner

//go:uintptrescapes
func ui(name string, args ...uintptr) uintptr {
	proc, ok := uiProcs.Load(name)
	if !ok {
		proc, _ = uiProcs.LoadOrStore(name, user32.NewProc(name))
	}
	v, _, _ := proc.(*windows.LazyProc).Call(args...)
	return v
}
func wide(s string) *uint16 { p, _ := windows.UTF16PtrFromString(s); return p }

type windowClass struct {
	size, style                        uint32
	proc                               uintptr
	classExtra, windowExtra            int32
	instance, icon, cursor, background uintptr
	menu, name                         *uint16
	smallIcon                          uintptr
}
type point struct{ x, y int32 }
type message struct {
	window  uintptr
	id      uint32
	w, l    uintptr
	stamp   uint32
	pos     point
	private uint32
}
type notification struct {
	size                uint32
	window              uintptr
	id, flags, callback uint32
	icon                uintptr
	tip                 [128]uint16
	state, mask         uint32
	info                [256]uint16
	version             uint32
	title               [64]uint16
	infoFlags           uint32
	guid                windows.GUID
	balloon             uintptr
}

const trayMessage = 0x8001

func makeIcon(data []byte) uintptr {
	if len(data) == 0 {
		return 0
	}
	size := ui("GetSystemMetrics", 49)
	icon := ui("CreateIconFromResourceEx", uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), 1, 0x30000, size, size, 0)
	runtime.KeepAlive(data)
	return icon
}
func tray(h *hosts, dir string) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	label, file := "Discord PC", "host.log"
	if h != nil {
		label, file = "Gaming PC", "game.log"
	}
	title := "Discord LAN Bridge - " + label
	var icons [len(trayColors)]uintptr
	for i, dot := range trayColors {
		icons[i] = makeIcon(trayPNG(dot))
	}
	for _, icon := range icons {
		if icon == 0 {
			log.Print("Could not create tray icon")
			return
		}
		defer ui("DestroyIcon", icon)
	}
	var n notification
	n.size = uint32(unsafe.Sizeof(n))
	n.id = 1
	n.flags = 7
	n.callback = trayMessage
	registered := false
	last := ""
	update := func() {
		idx, status := trayStatus(h, active.Load(), pending.Load())
		if registered && status == last {
			return
		}
		n.icon = icons[idx]
		tip, _ := windows.UTF16FromString(title + "\n" + status)
		clear(n.tip[:])
		copy(n.tip[:len(n.tip)-1], tip)
		op := uintptr(0)
		if registered {
			op = 1
		}
		ok, _, _ := notify.Call(op, uintptr(unsafe.Pointer(&n)))
		registered = ok != 0
		if registered && op == 0 {
			log.Print("Tray icon registered for ", label)
		}
		last = status
	}
	open := func(path string) {
		p := wide(path)
		shell32.NewProc("ShellExecuteW").Call(n.window, 0, uintptr(unsafe.Pointer(p)), 0, 0, 1)
		runtime.KeepAlive(p)
	}
	menu := func() {
		m := ui("CreatePopupMenu")
		if m == 0 {
			return
		}
		defer ui("DestroyMenu", m)
		add := func(flags, id uintptr, s string) {
			p := wide(s)
			ui("AppendMenuW", m, flags, id, uintptr(unsafe.Pointer(p)))
			runtime.KeepAlive(p)
		}
		add(1, 0, title)
		add(1, 0, last)
		add(0x800, 0, "")
		path := filepath.Join(dir, file)
		if _, e := os.Stat(path); e == nil {
			add(0, 1, "Open log")
		}
		add(0, 2, "Open bridge folder")
		add(0, 8, "Settings and pairing")
		add(0, 9, "Diagnose connection")
		checked := func(value bool) uintptr {
			if value {
				return 8
			}
			return 0
		}
		add(checked(startupEnabled()), 5, "Start at sign-in")
		if h != nil {
			add(checked(catalog.UpdatesEnabled(dir)), 6, "Update game database at startup")
		}
		if h != nil {
			flags := uintptr(0)
			if enabled, _ := detection.status(); enabled {
				flags = 8
			}
			add(flags, 4, "Automatic game detection")
			add(checked(steamEnabled(dir)), 7, "Steam integration")
		}
		add(0x800, 0, "")
		add(0, 3, "Quit bridge")
		var p point
		ui("GetCursorPos", uintptr(unsafe.Pointer(&p)))
		ui("SetForegroundWindow", n.window)
		cmd := ui("TrackPopupMenu", m, 0x102, uintptr(p.x), uintptr(p.y), 0, n.window, 0)
		ui("PostMessageW", n.window, 0, 0, 0)
		switch cmd {
		case 8:
			go showSettings()
		case 9:
			go diagnoseWindow()
		case 1:
			open(path)
		case 2:
			open(dir)
		case 5, 6, 7:
			var err error
			if cmd == 7 {
				err = toggleSteam(dir)
			} else if cmd == 5 {
				err = setStartup(!startupEnabled())
			} else {
				err = catalog.ToggleUpdates(dir)
			}
			if err != nil {
				log.Print(err)
				ui("MessageBoxW", n.window, uintptr(unsafe.Pointer(wide(err.Error()))), uintptr(unsafe.Pointer(wide(title))), 0x10)
			}
		case 4:
			detection.toggle(dir)
			update()
		case 3:
			notify.Call(2, uintptr(unsafe.Pointer(&n)))
			os.Exit(0)
		}
	}
	taskMsg := wide("TaskbarCreated")
	created := ui("RegisterWindowMessageW", uintptr(unsafe.Pointer(taskMsg)))
	runtime.KeepAlive(taskMsg)
	callback := windows.NewCallback(func(hwnd, msg, w, l uintptr) uintptr {
		switch msg {
		case 0x10:
			notify.Call(2, uintptr(unsafe.Pointer(&n)))
			os.Exit(0)
		case trayMessage:
			if l == 0x205 || l == 0x202 || l == 0x7b {
				menu()
			}
		case 0x113:
			update()
			select {
			case msg := <-balloons:
				showBalloon(n, msg)
			default:
			}
		case created:
			registered = false
			update()
		default:
			return ui("DefWindowProcW", hwnd, msg, w, l)
		}
		return 0
	})
	var inst windows.Handle
	windows.GetModuleHandleEx(0, nil, &inst)
	wc := windowClass{proc: callback, instance: uintptr(inst), name: wide("DiscordLANBridge" + role)}
	wc.size = uint32(unsafe.Sizeof(wc))
	if ui("RegisterClassExW", uintptr(unsafe.Pointer(&wc))) == 0 {
		log.Print("Tray class registration failed")
		return
	}
	n.window = ui("CreateWindowExW", 0, uintptr(unsafe.Pointer(wc.name)), uintptr(unsafe.Pointer(wc.name)), 0, 0, 0, 0, 0, 0, 0, wc.instance, 0)
	runtime.KeepAlive(wc)
	if n.window == 0 {
		log.Print("Tray window creation failed")
		return
	}
	update()
	ui("SetTimer", n.window, 1, 1000, 0)
	var msg message
	for int32(ui("GetMessageW", uintptr(unsafe.Pointer(&msg)), 0, 0, 0)) > 0 {
		ui("TranslateMessage", uintptr(unsafe.Pointer(&msg)))
		ui("DispatchMessageW", uintptr(unsafe.Pointer(&msg)))
	}
}
