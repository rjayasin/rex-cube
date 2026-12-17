package main

import "testing"

func turn(t *testing.T, s string) Cube {
	t.Helper()
	ms, err := ParseMoves(s)
	if err != nil {
		t.Fatal(err)
	}
	c := NewCube()
	for _, m := range ms {
		c.Apply(m)
	}
	return c
}

// front spells the front face's colors in reading order.
func front(c Cube) string {
	s := ""
	for _, id := range c.Front() {
		s += string(faceNames[id/9])
	}
	return s
}

func TestFrontFace(t *testing.T) {
	for moves, want := range map[string]string{
		"R":  "FFDFFDFFD", // the down face comes up the right column
		"R'": "FFUFFUFFU",
		"L":  "UFFUFFUFF",
		"U":  "RRRFFFFFF",
		"U'": "LLLFFFFFF",
		"D":  "FFFFFFLLL",
		"R2": "FFBFFBFFB",
		"F":  "FFFFFFFFF",
		"B":  "FFFFFFFFF",
		"M":  "FUFFUFFUF",
		"E":  "FFFLLLFFF",
		"r":  "FDDFDDFDD",
		"x":  "DDDDDDDDD",
		"y":  "RRRRRRRRR",
		"x'": "UUUUUUUUU",
		"y2": "BBBBBBBBB",
	} {
		if got := front(turn(t, moves)); got != want {
			t.Errorf("%s: front is %s, want %s", moves, got, want)
		}
	}
}

func TestFrontSpinsClockwise(t *testing.T) {
	c := turn(t, "F")
	if got, want := c.Front(), [9]int{6, 3, 0, 7, 4, 1, 8, 5, 2}; got != want {
		t.Errorf("F: got %v, want %v", got, want)
	}
}

func TestIdentities(t *testing.T) {
	solved := NewCube()
	for _, s := range []string{"R R'", "RRRR", "U2U2", "R M' L' x'", "(R U R' U')" + "RUR'U'RUR'U'RUR'U'RUR'U'RUR'U'", "Rw L'x'", "z F' S' B"} {
		if got := turn(t, s); got != solved {
			t.Errorf("%s should do nothing", s)
		}
	}
	if c := turn(t, "R U"); c.Solved() {
		t.Error("R U should not be solved")
	}
	if c := turn(t, "x y'"); !c.Solved() {
		t.Error("a whole-cube rotation should stay solved")
	}
}

func TestFaceMoves(t *testing.T) {
	for face := range 6 {
		home := NewCube()
		for _, m := range home.FaceMoves(face) {
			home.Apply(m)
		}
		for i, id := range home.Front() {
			if id != face*9+i {
				t.Fatalf("face %c: square %d is sticker %d of face %c", faceNames[face], i, id%9, faceNames[id/9])
			}
		}
		// However the cube is turned, a face shows the same squares.
		for range 50 {
			c := turn(t, formatMoves(Scramble(12))+" M E' S2")
			var want [9]int
			for i, how := range []string{"", "x", "y'", "z2 x", "x' y z"} {
				held := c
				if how != "" {
					ms, _ := ParseMoves(how)
					for _, m := range ms {
						held.Apply(m)
					}
				}
				ms := held.FaceMoves(face)
				if len(ms) > 2 {
					t.Fatalf("%c takes %d turns", faceNames[face], len(ms))
				}
				for _, m := range ms {
					held.Apply(m)
				}
				got := held.Front()
				if got[4] != face*9+4 {
					t.Fatalf("%c: center is sticker %d", faceNames[face], got[4])
				}
				if i == 0 {
					want = got
				} else if got != want {
					t.Fatalf("%c: held %q, front is %v, want %v", faceNames[face], how, got, want)
				}
			}
		}
	}
}

func TestUnwind(t *testing.T) {
	c := NewCube()
	h := append(Scramble(40), Scramble(5)...)
	for _, m := range append(h, Unwind(h)...) {
		c.Apply(m)
	}
	if c != NewCube() {
		t.Error("Unwind didn't restore the cube")
	}
	rr, _ := ParseMoves("R R U U' R")
	if got := formatMoves(Unwind(rr)); got != "R" {
		t.Errorf("Unwind(R R U U' R) = %q, want R", got)
	}
}

func TestFaceTurns(t *testing.T) {
	ms, _ := ParseMoves("R y U2 x' Rw z2 M F'")
	if got, want := formatMoves(faceTurns(ms)), "R U2 Rw M F'"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestFlow(t *testing.T) {
	for s, want := range map[string]Vec{"R": {0, 1, 0}, "L": {0, -1, 0}, "U": {-1, 0, 0}, "D'": {-1, 0, 0}, "F": {}} {
		ms, _ := ParseMoves(s)
		if got := ms[0].Flow(); got != want {
			t.Errorf("%s flows %v, want %v", s, got, want)
		}
	}
}

func TestParseErrors(t *testing.T) {
	for _, s := range []string{"", "Q", "R U foo", "2R"} {
		if _, err := ParseMoves(s); err == nil {
			t.Errorf("ParseMoves(%q) should fail", s)
		}
	}
}
