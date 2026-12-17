package main

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"testing"
)

func testPose(t testing.TB) *Pose {
	g, err := NewGlyphs()
	if err != nil {
		t.Fatal(err)
	}
	p := &Pose{Cube: NewCube(), Camera: defaultCamera}
	for id := range 54 {
		screen := fmt.Sprintf("\x1b[0m\x1b[38;5;0m\x1b[48;5;4m ~/src/cube \x1b[0m\x1b[38;5;4m\ue0b0\x1b[0m\r\n$ echo %c%d\r\n%c%d\r\n", faceNames[id/9], id%9+1, faceNames[id/9], id%9+1)
		for n := range 16 {
			screen += fmt.Sprintf("\x1b[38;5;%dmcolor %d\x1b[0m the quick brown 日本 fox\r\n", n, n)
		}
		p.Textures[id] = g.Draw(parseScreen(screen+"\x1b[1m$\x1b[0m ", 44, 22, &themes[id/9]), 44, 22)
	}
	return p
}

// Set REXCUBE_PNG to a directory to look at the frames.
func savePNG(t *testing.T, name string, pix []uint8, w, h int) {
	dir := os.Getenv("REXCUBE_PNG")
	if dir == "" {
		return
	}
	f, err := os.Create(dir + "/" + name + ".png")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	png.Encode(f, &image.NRGBA{Pix: pix, Stride: w * 4, Rect: image.Rect(0, 0, w, h)})
}

func TestRender(t *testing.T) {
	const w, h = 900, 900
	p := testPose(t)
	savePNG(t, "rest", p.Render(w, h), w, h)

	turned := *p
	ms, _ := ParseMoves("R")
	turned.Move, turned.Progress = &ms[0], 0.4
	savePNG(t, "turning", turned.Render(w, h), w, h)

	mixed := *p
	ms, _ = ParseMoves("R U R' U' F2 L D'")
	for _, m := range ms {
		mixed.Cube.Apply(m)
	}
	savePNG(t, "mixed", mixed.Render(w, h), w, h)

	// Head on, the squares are where the front panes are.
	p.Camera, p.Textures = Camera{}, [54]*Texture{}
	pix := p.Render(w, h)
	for i, id := range p.Cube.Front() {
		x, y := w/2+(i%3-1)*200, h/2+(i/3-1)*200
		if got := p.Pick(float64(x), float64(y), w, h); got != id {
			t.Errorf("square %d is sticker %d, want %d", i, got, id)
		}
		if px := pix[(y*w+x)*4:]; px[1] < 100 || px[0] > 20 {
			t.Errorf("square %d is %v, want green", i, px[:4])
		}
	}
	if pix[3] != 0 {
		t.Error("the corner of the image should be transparent")
	}
}

func TestParseScreen(t *testing.T) {
	th := &themes[0]
	c := parseScreen("old\r\na\x1b[1;38;5;1mb\x1b[0m\x1b[48;2;1;2;3m日x\r\n", 5, 2, th)
	if c[0].r != 'a' || c[1].r != 'b' || !c[1].bold || c[1].fg != th.Palette[1] {
		t.Errorf("colors: %+v", c[:2])
	}
	if c[2].r != '日' || c[2].bg != (RGB{1, 2, 3}) || c[4].r != 'x' {
		t.Errorf("wide characters: %+v", c[2:5])
	}
}

func BenchmarkRender(b *testing.B) {
	p := testPose(b)
	for b.Loop() {
		p.Render(640, 640)
	}
}
