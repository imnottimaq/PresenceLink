//go:build winehelper

package main

import _ "embed"

//go:embed winepipe.exe
var helperImage []byte

func init() { winePipe = helperImage }
