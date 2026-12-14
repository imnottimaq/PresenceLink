package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"time"
)

var trayColors = [...]color.RGBA{{65, 188, 255, 255}, {54, 231, 140, 255}, {255, 181, 47, 255}}

// Render a pair of linked displays at high resolution for the shell to scale.
func trayPNG(dot color.RGBA) []byte {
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
		return nil
	}
	return b.Bytes()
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
		return 2, "Searching LAN - fallback " + strings.TrimSuffix(manual, ":"+port)
	}
	return 2, "Searching for paired host"
}
