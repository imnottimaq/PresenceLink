package main

import (
	"testing"

	"golang.org/x/sys/windows"
)

func TestProcessLookup(t *testing.T) {
	db, _ := parseIndex("bin/game.exe\t1\tGame\n????.exe\t2\tUnicode\n")
	for name, want := range map[string]string{"GAME.ExE": "1", "????.EXE": "2", "other.exe": ""} {
		var buf [windows.MAX_PATH]uint16
		copy(buf[:], windows.StringToUTF16(name))
		r := db.lookup(&buf)
		if r == nil && want != "" || r != nil && r.game.id != want {
			t.Fatal(name)
		}
	}
}
