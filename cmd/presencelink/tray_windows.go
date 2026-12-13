package main

import (
	"bytes"
	"golang.org/x/sys/windows"
	"image"
	"image/color"
	"image/png"
	"lanbridge/internal/catalog"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

// Win32 callbacks and all shell operations run on one message-pump thread.
var active, pending atomic.Int32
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

// Render a pair of linked displays at high resolution for the shell to scale.
func makeIcon(dot color.RGBA) uintptr {
	im := image.NewRGBA(image.Rect(0, 0, 64, 64))
	box := func(x, y, w, h, r int, c color.RGBA) {
		for j := 0; j < h; j++ {
			for i := 0; i < w; i++ {
				dx, dy := max(0, r-i, i-w+1+r), max(0, r-j, j-h+1+r)
				if dx*dx+dy*dy <= r*r {
					im.SetRGBA(x+i, y+j, c)
				}
			}
		}
	}
	navy := color.RGBA{20, 24, 53, 255}
	white := color.RGBA{246, 250, 255, 255}
	box(1, 3, 47, 36, 7, white)
	box(6, 8, 37, 26, 3, navy)
	box(14, 19, 49, 38, 8, navy)
	box(17, 22, 43, 32, 6, white)
	box(22, 27, 33, 22, 2, color.RGBA{89, 78, 226, 255})
	box(26, 55, 26, 5, 2, white)
	box(0, 35, 29, 29, 14, navy)
	box(4, 39, 21, 21, 10, dot)
	var b bytes.Buffer
	if png.Encode(&b, im) != nil {
		return 0
	}
	data := b.Bytes()
	size := ui("GetSystemMetrics", 49)
	icon := ui("CreateIconFromResourceEx", uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), 1, 0x30000, size, size, 0)
	runtime.KeepAlive(data)
	return icon
}
func trayStatus(h *hosts, connections, waiting int32) (int, string) {
	if h != nil {
		if _, game := detection.status(); game != "" {
			return 1, "Playing " + game
		}
	}
	if connections > 0 {
		return 1, "Rich Presence connected"
	}
	if h == nil {
		return 0, "Listening for games"
	}
	if waiting > 0 {
		return 2, "Connecting to Discord"
	}
	auto, manual := h.targets(time.Now())
	if auto != "" {
		return 0, "Host found at " + strings.TrimSuffix(auto, ":"+port)
	}
	if manual != "" {
		return 2, "Searching LAN Â· fallback " + strings.TrimSuffix(manual, ":"+port)
	}
	return 2, "Searching for paired host"
}
func tray(h *hosts, dir string) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	label, file := "Discord PC", "host.log"
	if h != nil {
		label, file = "Gaming PC", "game.log"
	}
	title := "Discord LAN Bridge - " + label
	icons := [3]uintptr{makeIcon(color.RGBA{65, 188, 255, 255}), makeIcon(color.RGBA{54, 231, 140, 255}), makeIcon(color.RGBA{255, 181, 47, 255})}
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
