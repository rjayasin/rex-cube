package main

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os"
	"strings"
	"testing"
)

func testPose(t testing.TB) *Pose {
	g, err := NewGlyphs(8, 16)
	if err != nil {
		t.Fatal(err)
	}
	p := &Pose{Cube: NewCube(), Camera: defaultCamera}
	for id := range 54 {
		screen := fmt.Sprintf("\x1b[0m\x1b[38;5;0m\x1b[48;5;4m ~/src/cube \x1b[0m\x1b[38;5;4m\ue0b0\x1b[0m\r\n$ echo %c%d\r\n%c%d\r\n", faceNames[id/9], id%9+1, faceNames[id/9], id%9+1)
		for n := range 16 {
			screen += fmt.Sprintf("\x1b[38;5;%dmcolor %d\x1b[0m the quick brown 日本 fox\r\n", n, n)
		}
		th := &themes[id/9]
		p.Textures[id] = newTexture(g.Draw(parseScreen(screen+"\x1b[1m$\x1b[0m ", 44, 22, 0, th), 44, 22, Cursor{}, th))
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
		if got, _ := p.Pick(float64(x), float64(y), w, h); got != id {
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
	c := parseScreen("old\r\na\x1b[1;38;5;1mb\x1b[0m\x1b[48;2;1;2;3m日x\r\n", 5, 2, 0, th)
	if c[0].r != 'a' || c[1].r != 'b' || !c[1].bold || c[1].fg != th.Palette[1] {
		t.Errorf("colors: %+v", c[:2])
	}
	if c[2].r != '日' || c[2].bg != (RGB{1, 2, 3}) || c[4].r != 'x' {
		t.Errorf("wide characters: %+v", c[2:5])
	}
}

func TestParseErase(t *testing.T) {
	th := &themes[0]
	// How Rex writes the rest of a colored line: erase it, then skip it.
	c := parseScreen("ab\x1b[48;2;9;9;9m\x1b[3X\x1b[2Cz\x1b[0m\r\nlast", 5, 2, 0, th)
	if c[1].bg != th.Bg || c[2].bg != (RGB{9, 9, 9}) || c[3].bg != (RGB{9, 9, 9}) || c[4].r != 'z' {
		t.Errorf("%+v", c[:5])
	}
	if c := parseScreen("1\r\n2\r\n3\r\n4", 1, 2, 1, th); c[0].r != '2' || c[1].r != '3' {
		t.Errorf("scrolled back by 1: %c %c", c[0].r, c[1].r)
	}
	if c := parseScreen("1\r\n2\r\n3", 1, 2, 99, th); c[0].r != '1' || c[1].r != '2' {
		t.Errorf("scrolled back too far: %c %c", c[0].r, c[1].r)
	}
}

func TestTurned(t *testing.T) {
	// Two pixels side by side, A then B, in an image that fits them exactly.
	l := &level{w: 2, h: 1, pix: []uint8{1, 1, 1, 2, 2, 2}}
	for turns, want := range map[int][2]uint8{0: {1, 2}, 1: {1, 2}, 2: {2, 1}, 3: {2, 1}} {
		w, h := 2, 1
		if turns%2 == 1 {
			w, h = 1, 2 // clockwise, so A is on top; counterclockwise, B is
		}
		if p := l.turned(w, h, turns, RGB{}).pix; p[0] != want[0] || p[3] != want[1] {
			t.Errorf("%d turns: %v, want %v", turns, p, want)
		}
	}
}

// TestStandPicture draws a screen as a rotated pane shows it. See savePNG.
func TestStandPicture(t *testing.T) {
	th := &themes[3]
	screen := "\x1b[48;5;0m me@host \x1b[38;5;0;48;5;4m\ue0b0 ~/src/cube \ue0a0 main \x1b[0;38;5;4m\ue0b0\x1b[0m\r\n$ ls 日本 ✔\r\n╭────┬───╮\r\n│ ab │ █▌│\r\n╰────┴───╯ ▁▂▃▄▅▆▇█ ░▒▓ ▙▟\r\n$ vi"
	g, err := NewGlyphs(874/48, 816/23)
	if err != nil {
		t.Fatal(err)
	}
	l := g.Draw(parseScreen(screen, 48, 23, 0, th), 48, 23, Cursor{4, 5, true, true}, th)
	for turns := range 4 {
		p := l.turned(816, 874, turns, th.Bg).pix
		rgba := make([]uint8, 816*874*4)
		for i := range 816 * 874 {
			copy(rgba[i*4:], p[i*3:i*3+3])
			rgba[i*4+3] = 255
		}
		savePNG(t, fmt.Sprint("stand", turns), rgba, 816, 874)
	}
}

func TestNet(t *testing.T) {
	c := turn(t, "R U F'")
	for face := range 6 {
		if got := c.FaceView(face); got[4] != face*9+4 {
			t.Errorf("face %d shows center %d", face+1, got[4])
		}
	}
	const h = 342
	solved, w, err := drawNet(NewCube(), h)
	if err != nil {
		t.Fatal(err)
	}
	at := func(pix []uint8, face, x, y int) RGB { // the color of a sticker of a face
		size := float64(w) / 4
		px, py := int((float64(netPlace[face][0])+0.17+0.33*float64(x))*size), int((float64(netPlace[face][1])+0.17+0.33*float64(y))*size)
		p := pix[(py*w+px)*4:]
		return RGB{p[0], p[1], p[2]}
	}
	for face := range 6 {
		if got := at(solved, face, 0, 0); got != themes[face].Bg {
			t.Errorf("face %d is %v", face+1, got)
		}
	}
	r := turn(t, "R")
	pix, _, _ := drawNet(r, h)
	if at(pix, 0, 2, 0) != themes[5].Bg || at(pix, 2, 2, 2) != themes[0].Bg || at(pix, 0, 0, 0) != themes[0].Bg {
		t.Error("R should bring yellow to the right of green, and green to the right of white")
	}
	// Holding the cube another way doesn't change the net's colors.
	held := turn(t, "R y x")
	for face := range 6 {
		if held.FaceView(face) != r.FaceView(face) {
			t.Errorf("turning the whole cube changed face %d", face+1)
		}
	}
	pix, w, _ = drawNet(c, h)
	savePNG(t, "net", pix, w, len(pix)/w/4)
}

func BenchmarkRender(b *testing.B) {
	p := testPose(b)
	for b.Loop() {
		p.Render(640, 640)
	}
}

// TestCanvas checks that drawing only what changed gives the same picture as drawing
// everything.
func TestCanvas(t *testing.T) {
	p, other := testPose(t), testPose(t)
	var c Canvas
	if !c.Draw(p, 500, 400) || !bytes.Equal(c.pix, p.Render(500, 400)) {
		t.Fatal("the first picture is wrong")
	}
	if c.Draw(p, 500, 400) {
		t.Error("drew again though nothing changed")
	}
	for round := range 3 {
		for id := round; id < 54; id += 4 {
			p.Textures[id] = other.Textures[(id+9*round+9)%54]
		}
		if !c.Draw(p, 500, 400) || !bytes.Equal(c.pix, p.Render(500, 400)) {
			t.Errorf("round %d: the picture differs", round)
		}
	}
	p.Camera.Yaw += 0.3
	if !c.Draw(p, 500, 400) || !bytes.Equal(c.pix, p.Render(500, 400)) {
		t.Error("the picture is wrong after the view moved")
	}
}

func BenchmarkLive(b *testing.B) {
	p, other := testPose(b), testPose(b)
	var c Canvas
	c.Draw(p, 1400, 1800)
	b.Run("half", func(b *testing.B) {
		for n := 0; b.Loop(); n++ {
			for id := 0; id < 54; id += 2 {
				p.Textures[id] = other.Textures[(id+n)%54]
			}
			c.Draw(p, 1400, 1800)
		}
	})
	b.Run("all", func(b *testing.B) {
		for b.Loop() {
			p.Render(1400, 1800)
		}
	})
	b.Run("text", func(b *testing.B) {
		g, _ := NewGlyphs(8, 16)
		text := strings.Repeat("\x1b[38;5;2mthe quick brown fox \x1b[0mjumps over the lazy dog, twice.\r\n", 23)
		for b.Loop() {
			newTexture(g.Draw(parseScreen(text, 50, 23, 0, &themes[0]), 50, 23, Cursor{}, &themes[0]))
		}
	})
}
