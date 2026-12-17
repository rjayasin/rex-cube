package main

import (
	"testing"
	"time"
)

// cellOf returns the cell where a sticker's middle is drawn, if it can be seen.
func cellOf(s *Scene, id int) (col, row int, ok bool) {
	cols, rows := s.size.viewport()
	w, h := cols*s.size.CellW, rows*s.size.CellH
	for _, q := range s.pose.quads() {
		if q.id == id {
			f := focalLength(w, h)
			x, y := float64(w)/2-f*q.center[0]/q.center[2], float64(h)/2+f*q.center[1]/q.center[2]
			return int(x) / s.size.CellW, int(y) / s.size.CellH, true
		}
	}
	return 0, 0, false
}

func TestFaceAt(t *testing.T) {
	for _, moves := range []string{"R R'", "y", "x' z", "R U M2 E"} {
		s := NewScene(Size{139, 70, 17, 38})
		s.pose.Cube = turn(t, moves)
		for _, view := range []Camera{defaultCamera, {2.6, -0.5}} {
			s.pose.Camera = view
			seen := 0
			for face := range 6 {
				if col, row, ok := cellOf(s, face*9+4); ok {
					seen++
					if got := s.FaceAt(col, row); got != face {
						t.Errorf("%s: face %d is taken for %d", moves, face, got)
					}
				}
			}
			if seen != 3 {
				t.Errorf("%s: %d faces in view, want 3", moves, seen)
			}
		}
	}

	// Everywhere on the cube is on a face, with no gaps between the stickers.
	s := NewScene(Size{139, 70, 4, 4})
	s.pose.Cube = turn(t, "y x")
	for row := range 61 {
		first, last := -1, -1
		for col := range 139 {
			if s.FaceAt(col, row) >= 0 {
				if first < 0 {
					first = col
				}
				last = col
			}
		}
		for col := first; first >= 0 && col <= last; col++ {
			if s.FaceAt(col, row) < 0 {
				t.Fatalf("a gap at %d, %d", col, row)
			}
		}
	}

	s = NewScene(Size{139, 70, 17, 38})
	if got := s.FaceAt(0, 0); got != -1 {
		t.Errorf("a corner of the view is face %d", got)
	}
	_, w, err := drawNet(NewCube(), s.size.footer()*s.size.CellH)
	if err != nil {
		t.Fatal(err)
	}
	s.netAt.col, s.netAt.pitch = 64, w/4
	for face, at := range netPlace {
		col := 64 + (at[0]*2+1)*w/8/17
		row := 70 - s.size.footer() + (at[1]*2+1)*w/8/38
		if got := s.FaceAt(col, row); got != face {
			t.Errorf("the net's face %d is taken for %d", face, got)
		}
	}
	if got := s.FaceAt(64, 69); got != -1 {
		t.Errorf("a blank corner of the net is face %d", got)
	}
}

func TestResetView(t *testing.T) {
	s := NewScene(Size{139, 70, 17, 38})
	for _, drag := range [][2]int{{25, 0}, {-70, 30}, {300, -40}} {
		s.Orbit(drag[0], drag[1])
		now := time.Now()
		for range 200 {
			now = now.Add(frameTime)
			s.step(now, frameTime)
		}
		s.ResetView()
		for range 200 {
			now = now.Add(frameTime)
			s.step(now, frameTime)
		}
		if _, _, ok := cellOf(s, 4); !ok {
			t.Errorf("the front can't be seen after dragging by %v", drag)
		}
	}
}
