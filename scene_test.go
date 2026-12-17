package main

import (
	"math"
	"testing"
	"time"
)

// pixelOf returns where a sticker's middle is drawn, if it can be seen.
func pixelOf(s *Scene, id int) (x, y int, ok bool) {
	cols, rows := s.size.viewport()
	w, h := cols*s.size.CellW, rows*s.size.CellH
	for _, q := range s.pose.quads() {
		if q.id == id {
			f := focalLength(w, h)
			return int(float64(w)/2 - f*q.center[0]/q.center[2]), int(float64(h)/2 + f*q.center[1]/q.center[2]), true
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
				if col, row, ok := pixelOf(s, face*9+4); ok {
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
			if s.FaceAt(col*4, row*4) >= 0 {
				if first < 0 {
					first = col
				}
				last = col
			}
		}
		for col := first; first >= 0 && col <= last; col++ {
			if s.FaceAt(col*4, row*4) < 0 {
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
		col := 64*17 + (at[0]*2+1)*w/8
		row := (70-s.size.footer())*38 + (at[1]*2+1)*w/8
		if got := s.FaceAt(col, row); got != face {
			t.Errorf("the net's face %d is taken for %d", face, got)
		}
	}
	if got := s.FaceAt(64*17+5, 70*38-5); got != -1 {
		t.Errorf("a blank corner of the net is face %d", got)
	}
}

func TestResetView(t *testing.T) {
	s := NewScene(Size{139, 70, 17, 38})
	for _, drag := range [][2]int{{425, 0}, {-1190, 1140}, {5100, -1520}} {
		s.Orbit(drag[0], drag[1])
		now := time.Now()
		for range 200 {
			now = now.Add(frameTime)
			s.step(now, frameTime)
		}
		s.ResetView(0.3)
		now = time.Now()
		for range 200 {
			now = now.Add(frameTime)
			s.step(now, frameTime)
		}
		if _, _, ok := pixelOf(s, 4); !ok {
			t.Errorf("the front can't be seen after dragging by %v", drag)
		}
	}
}

// TestPresent checks that showing a face starts from exactly what is on the screen,
// takes the shortest turn, and ends in the starting view.
func TestPresent(t *testing.T) {
	apart := func(a, b mat3) float64 { return math.Abs(b.mul(a.transpose()).swing().Angle) }
	for _, held := range []string{"R R'", "y", "x' z", "R U M2 E"} {
		for _, view := range []Camera{defaultCamera, {-0.52 - math.Pi/2, 0.44}, {-1.9, 0.1}, {2.6, -0.5}, {9, 1.5}, {0.4, -1.5}} {
			for face := range 6 {
				s := NewScene(Size{139, 70, 17, 38})
				s.pose.Cube = turn(t, held)
				s.pose.Camera, s.camera = view, view
				before := map[int]vec3{}
				for _, q := range s.pose.quads() {
					before[q.id] = q.center
				}

				c, turned := s.pose.Cube, identity
				for _, m := range c.FaceMoves(face) {
					c.Apply(m)
					turned = m.matrix(1).mul(turned)
				}
				shortest := apart(s.pose.view(), defaultCamera.matrix().mul(turned))
				s.Present(c, turned, 0.3)
				for _, q := range s.pose.quads() {
					if d := q.center.add(before[q.id], -1); q.id >= 0 && d.dot(d) > 1e-12 {
						t.Fatalf("%s, %v, face %d: sticker %d jumps", held, view, face, q.id)
					}
				}

				path, last := 0.0, s.pose.view()
				for now := s.swing.started; s.step(now, frameTime); now = now.Add(frameTime) {
					path += apart(last, s.pose.view())
					last = s.pose.view()
				}
				if math.Abs(path-shortest) > 1e-6 || path > math.Pi+1e-6 {
					t.Errorf("%s, %v, face %d: turned by %.3f, want %.3f", held, view, face, path, shortest)
				}
				if s.pose.Cube[face*9+4].Normal != axisF || apart(last, defaultCamera.matrix()) > 1e-6 {
					t.Errorf("%s, %v, face %d: didn't end in front", held, view, face)
				}
			}
		}
	}

	// A face already dragged to where it will be shown doesn't turn at all.
	s := NewScene(Size{139, 70, 17, 38})
	s.pose.Camera.Yaw -= math.Pi / 2
	ms, _ := ParseMoves("y")
	s.Present(turn(t, "y"), ms[0].matrix(1), 0.3)
	if a := math.Abs(s.swing.Angle); a > 1e-6 {
		t.Errorf("turned by %.3f to a face already in view", a)
	}
}

// TestPresentFlow checks that the panes move the same way as the cube.
func TestPresentFlow(t *testing.T) {
	for _, moves := range []string{"x", "x'", "y", "y'"} {
		s := NewScene(Size{139, 70, 17, 38})
		ms, _ := ParseMoves(moves)
		if _, flow := s.Present(turn(t, moves), ms[0].matrix(1), 0.3); flow != ms[0].Flow() {
			t.Errorf("%s: flows %v, want %v", moves, flow, ms[0].Flow())
		}
	}
}

func TestPace(t *testing.T) {
	p := pace{detail: 720}
	run := func(n int, cost float64) { // milliseconds for a frame of 720 pixels
		for range n {
			p.frame(time.Duration(cost * p.detail * p.detail / 720 / 720 * float64(time.Millisecond)))
		}
	}
	run(30, 8)
	if p.detail != 720 {
		t.Error("the detail changed during a motion that was fast enough")
	}
	p.rest()
	if p.detail < 780 {
		t.Errorf("there is time for more than %.0f pixels", p.detail)
	}
	run(12, 30) // much slower now
	if p.detail > 600 {
		t.Errorf("%.0f pixels is too many to keep up", p.detail)
	}
	for range 5 {
		run(30, 30)
		p.rest()
	}
	if took := 30 * p.detail * p.detail / 720 / 720; took > 12 || took < 8 {
		t.Errorf("settled on frames of %.1f ms", took)
	}
}
