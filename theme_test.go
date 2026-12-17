package main

import "testing"

func TestThemesReadable(t *testing.T) {
	for i, th := range themes {
		if c := contrast(th.Fg, th.Bg); c < 3.5 {
			t.Errorf("%c: text contrast is only %.1f", faceNames[i], c)
		}
		if c := contrast(th.Fg, th.Palette[0]); c < 3.5 {
			t.Errorf("%c: text on color 0 has contrast %.1f", faceNames[i], c)
		}
		for n, p := range th.Palette[1:] {
			if c := contrast(p, th.Bg); c < 3 {
				t.Errorf("%c: ANSI color %d has contrast %.1f", faceNames[i], n+1, c)
			}
			if c := contrast(p, th.Palette[0]); c < 3 {
				t.Errorf("%c: color 0 on color %d has contrast %.1f", faceNames[i], n+1, c)
			}
		}
	}
}
