package main

import (
	"fmt"
	"math"
	"strings"
)

type RGB [3]uint8

func (c RGB) hex() string { return fmt.Sprintf("#%02x%02x%02x", c[0], c[1], c[2]) }

// Theme is one sticker color, with text and ANSI colors that stay readable on it.
type Theme struct {
	Bg, Fg  RGB
	Palette [16]RGB
}

// themes is in the order of faceNames: green in front, white on top.
var themes = [6]Theme{
	newTheme(RGB{0x00, 0x9b, 0x48}), // F green
	newTheme(RGB{0xb7, 0x12, 0x34}), // R red
	newTheme(RGB{0xf4, 0xf4, 0xf0}), // U white
	newTheme(RGB{0x00, 0x46, 0xad}), // B blue
	newTheme(RGB{0xff, 0x58, 0x00}), // L orange
	newTheme(RGB{0xff, 0xd5, 0x00}), // D yellow
}

var ansi = [16]RGB{
	{0x1d, 0x1f, 0x21}, {0xcc, 0x66, 0x66}, {0xb5, 0xbd, 0x68}, {0xf0, 0xc6, 0x74},
	{0x81, 0xa2, 0xbe}, {0xb2, 0x94, 0xbb}, {0x8a, 0xbe, 0xb7}, {0xc5, 0xc8, 0xc6},
	{0x66, 0x66, 0x66}, {0xd5, 0x4e, 0x53}, {0xb9, 0xca, 0x4a}, {0xe7, 0xc5, 0x47},
	{0x7a, 0xa6, 0xda}, {0xc3, 0x97, 0xd8}, {0x70, 0xc0, 0xb1}, {0xea, 0xea, 0xea},
}

var black, white = RGB{0x0a, 0x0a, 0x0a}, RGB{0xff, 0xff, 0xff}

func newTheme(bg RGB) Theme {
	t := Theme{Bg: bg, Fg: white}
	if contrast(black, bg) > contrast(white, bg) {
		t.Fg = black
	}
	for i, c := range ansi {
		for step := 0.0; contrast(c, bg) < 3.5 && step < 1; step += 0.1 {
			c = mix(ansi[i], t.Fg, step+0.1)
		}
		t.Palette[i] = c
	}
	// Color 0 is mostly used in colored blocks, as in a powerline prompt: as text
	// on one of the colors above, or behind the default text. Both need it to be
	// the opposite of the text color.
	t.Palette[0] = ansi[0]
	if t.Fg == black {
		t.Palette[0] = mix(bg, white, 0.65)
		if contrast(white, bg) < 1.2 {
			t.Palette[0] = mix(bg, black, 0.04)
		}
	}
	return t
}

// osc returns the escape sequences that recolor a terminal. They change only the
// terminal's defaults, so programs that set their own colors still do.
func (t *Theme) osc() string {
	var b strings.Builder
	fmt.Fprintf(&b, "\x1b]10;%s\x1b\\\x1b]11;%s\x1b\\\x1b]12;%s\x1b\\", t.Fg.hex(), t.Bg.hex(), t.Fg.hex())
	for i, c := range t.Palette {
		fmt.Fprintf(&b, "\x1b]4;%d;%s\x1b\\", i, c.hex())
	}
	return b.String()
}

// color returns entry n of the 256-color palette.
func (t *Theme) color(n int) RGB {
	switch {
	case n < 16:
		return t.Palette[n]
	case n < 232:
		level := func(v int) uint8 {
			if v == 0 {
				return 0
			}
			return uint8(55 + v*40)
		}
		n -= 16
		return RGB{level(n / 36), level(n / 6 % 6), level(n % 6)}
	}
	g := uint8(8 + (n-232)*10)
	return RGB{g, g, g}
}

func mix(a, b RGB, t float64) RGB {
	var c RGB
	for i := range c {
		c[i] = uint8(float64(a[i])*(1-t) + float64(b[i])*t + 0.5)
	}
	return c
}

func luminance(c RGB) float64 {
	l := 0.0
	for i, w := range [3]float64{0.2126, 0.7152, 0.0722} {
		v := float64(c[i]) / 255
		if v <= 0.04045 {
			v /= 12.92
		} else {
			v = math.Pow((v+0.055)/1.055, 2.4)
		}
		l += w * v
	}
	return l
}

func contrast(a, b RGB) float64 {
	x, y := luminance(a)+0.05, luminance(b)+0.05
	return max(x/y, y/x)
}
