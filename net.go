package main

import "fmt"

// The net is the cube unfolded flat, as colors only, with the number key that shows
// each face on its center.

// netPlace is the column and row of each face in the net, in the order of faceNames.
var netPlace = [6][2]int{{1, 1}, {2, 1}, {1, 0}, {3, 1}, {0, 1}, {1, 2}}

// FaceView returns the stickers of a face as its number key would show them in the
// panes, in reading order.
func (c Cube) FaceView(face int) [9]int {
	for _, m := range c.FaceMoves(face) {
		c.Apply(m)
	}
	return c.Front()
}

// drawNet draws the net as RGBA on a transparent background. It is h pixels high,
// and a third wider than that.
func drawNet(c Cube, h int) (pix []uint8, w int, err error) {
	gap := max(1, h/170)               // between stickers
	ring := max(2, h/85)               // around a face, to mark the one in the panes
	cell := (h/3 - 2*ring - 4*gap) / 3 // a sticker
	pitch := 3*cell + 4*gap + 2*ring   // from one face to the next
	w, h = 4*pitch, 3*pitch            // exactly what is drawn
	if cell < 2 {
		return nil, 0, fmt.Errorf("no room for the unfolded cube")
	}
	g, err := NewGlyphs(max(3, cell*6/10), cell)
	if err != nil {
		return nil, 0, err
	}
	pix = make([]uint8, w*h*4)
	put := func(x, y int, c RGB, a int) {
		p := pix[(y*w+x)*4:]
		for k := range 3 {
			p[k] = uint8((int(p[k])*(255-a) + int(c[k])*a) / 255)
		}
		p[3] = 255
	}
	fill := func(x0, y0, size int, c RGB) {
		for y := y0; y < y0+size; y++ {
			for x := x0; x < x0+size; x++ {
				put(x, y, c, 255)
			}
		}
	}
	for f, at := range netPlace {
		x0, y0 := at[0]*pitch, at[1]*pitch
		if c[f*9+4].Normal == axisF {
			fill(x0, y0, pitch, RGB{0x12, 0x12, 0x14}) // an edge, to show on a light theme
			fill(x0+1, y0+1, pitch-2, RGB{0xff, 0xff, 0xff})
		}
		x0, y0 = x0+ring, y0+ring
		fill(x0, y0, pitch-2*ring, RGB{0x12, 0x12, 0x14})
		for i, id := range c.FaceView(f) {
			x, y := x0+gap+i%3*(cell+gap), y0+gap+i/3*(cell+gap)
			th := &themes[id/9]
			fill(x, y, cell, th.Bg)
			if i != 4 {
				continue
			}
			m := g.mask(rune('1'+f), true)
			for my := range m.Rect.Dy() {
				for mx := range m.Rect.Dx() {
					if a := int(m.Pix[my*m.Stride+mx]); a > 0 {
						put(x+(cell-g.w)/2+mx, y+my, th.Fg, a)
					}
				}
			}
		}
	}
	return pix, w, nil
}
