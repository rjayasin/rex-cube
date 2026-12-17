package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestEffects(t *testing.T) {
	th := &themes[0]
	for name, effect := range effects {
		for _, size := range [][2]int{{50, 23}, {16, 8}, {1, 1}, {120, 50}} {
			draw := effect()
			for frame := range 60 {
				c := newCanvas(size[0], size[1])
				draw(c, frame)
				if frame == 59 && size[0] == 50 {
					if strings.TrimSpace(string(c.chars)) == "" {
						t.Errorf("%s draws nothing", name)
					}
					g, _ := NewGlyphs(17, 38)
					text := strings.NewReplacer("\x1b[?2026h\x1b[H", "", "\x1b[?2026l", "").Replace(c.String())
					l := g.Draw(parseScreen(text, 50, 23, 0, th), 50, 23, Cursor{}, th)
					rgba := make([]uint8, l.w*l.h*4)
					for i := range l.w * l.h {
						copy(rgba[i*4:], l.pix[i*3:i*3+3])
						rgba[i*4+3] = 255
					}
					savePNG(t, "effect-"+name, rgba, l.w, l.h)
				}
			}
		}
	}
}

func TestDemoRuns(t *testing.T) {
	if len(demoRuns) != 27 {
		t.Errorf("the demo fills %d terminals, want 27", len(demoRuns))
	}
	for id := range 54 {
		delete(demoRuns, stickerName(id))
	}
	if len(demoRuns) > 0 {
		t.Error("no such stickers: ", fmt.Sprint(demoRuns))
	}
}
