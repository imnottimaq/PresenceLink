package main

import (
	"log"
	"os"
	"path/filepath"
	"time"

	"fyne.io/systray"
	"lanbridge/internal/catalog"
)

func linuxTray(h *hosts, dir string, nativeOnly bool, quit func()) {
	// Avoid launching a private bus on machines without a desktop session.
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
		if !filepath.IsAbs(runtimeDir) {
			return
		}
		if info, err := os.Stat(filepath.Join(runtimeDir, "bus")); err != nil || info.Mode()&os.ModeSocket == 0 {
			return
		}
	}
	systray.SetTitle("PresenceLink")
	index, status := trayStatus(h, active.Load(), pending.Load())
	var icons [len(trayColors)][]byte
	for i, dot := range trayColors {
		icons[i] = trayPNG(dot)
	}
	systray.SetIcon(icons[index])
	systray.SetTooltip("PresenceLink - " + status)
	label := systray.AddMenuItem(status, "")
	label.Disable()
	systray.AddSeparator()
	// Nil click channels disable these select cases in native-only mode.
	games, steam, updates := new(systray.MenuItem), new(systray.MenuItem), new(systray.MenuItem)
	if h != nil && !nativeOnly {
		enabled, _ := detection.status()
		games = systray.AddMenuItemCheckbox("Detect games", "", enabled)
		steam = systray.AddMenuItemCheckbox("Steam integration", "", steamEnabled(dir))
		updates = systray.AddMenuItemCheckbox("Update game database on startup", "", catalog.UpdatesEnabled(dir))
		systray.AddSeparator()
	}
	settings := systray.AddMenuItem("Settings and pairing", "")
	diagnostic := systray.AddMenuItem("Diagnose connection", "")
	exit := systray.AddMenuItem("Quit PresenceLink", "")
	// systray sends clicks without blocking. Queue a click while a status
	// update or preference write is in progress, before exporting the menu.
	for _, item := range []*systray.MenuItem{games, steam, updates, settings, diagnostic, exit} {
		if item.ClickedCh != nil {
			item.ClickedCh = make(chan struct{}, 1)
		}
	}
	start, _ := systray.RunWithExternalLoop(nil, nil)
	start()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if games.ClickedCh != nil {
				enabled, _ := detection.status()
				setChecked(games, enabled)
				setChecked(steam, steamEnabled(dir))
				setChecked(updates, catalog.UpdatesEnabled(dir))
			}
			next, msg := trayStatus(h, active.Load(), pending.Load())
			if next != index {
				index = next
				systray.SetIcon(icons[index])
			}
			if msg != status {
				status = msg
				label.SetTitle(status)
				systray.SetTooltip("PresenceLink - " + status)
			}
		case <-games.ClickedCh:
			detection.toggle(dir)
			enabled, _ := detection.status()
			setChecked(games, enabled)
		case <-steam.ClickedCh:
			if err := toggleSteam(dir); err != nil {
				log.Print("Steam preference: ", err)
			}
			setChecked(steam, steamEnabled(dir))
		case <-updates.ClickedCh:
			if err := catalog.ToggleUpdates(dir); err != nil {
				log.Print("Database preference: ", err)
			}
			setChecked(updates, catalog.UpdatesEnabled(dir))
		case <-settings.ClickedCh:
			go showSettings()
		case <-diagnostic.ClickedCh:
			go diagnoseWindow()
		case <-exit.ClickedCh:
			quit()
			return
		}
	}
}

func setChecked(item *systray.MenuItem, enabled bool) {
	if item.Checked() == enabled {
		return
	}
	if enabled {
		item.Check()
	} else {
		item.Uncheck()
	}
}
