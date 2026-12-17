package main

import (
	"fmt"
	"math/rand/v2"
	"strings"
)

// The cube is modelled as 54 stickers in space rather than as permutation
// tables. Each sticker knows which cubie it is on, which way it faces, and
// which way is up for the text on it. A turn rotates those three vectors, so
// the 2D face, the 3D view and the text orientation all come from one rule.

type Vec [3]int

func (a Vec) Dot(b Vec) int { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
func (a Vec) Neg() Vec      { return Vec{-a[0], -a[1], -a[2]} }
func (a Vec) Cross(b Vec) Vec {
	return Vec{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}

// clockwise rotates v a quarter turn clockwise, as seen looking at the cube
// from the tip of axis.
func (v Vec) clockwise(axis Vec) Vec {
	along := axis.Dot(v)
	c := v.Cross(axis) // a quarter turn by -90° maps v to v×axis (+ the axial part)
	return Vec{c[0] + axis[0]*along, c[1] + axis[1]*along, c[2] + axis[2]*along}
}

var (
	axisR = Vec{1, 0, 0}
	axisU = Vec{0, 1, 0}
	axisF = Vec{0, 0, 1}
)

const faceNames = "FRUBLD"

// faces lists each face's outward normal and the direction its text points up,
// in the order of faceNames.
var faces = [6]struct{ normal, up Vec }{
	{axisF, axisU},
	{axisR, axisU},
	{axisU, axisF.Neg()},
	{axisF.Neg(), axisU},
	{axisR.Neg(), axisU},
	{axisU.Neg(), axisF},
}

type Sticker struct {
	Pos, Normal, Up Vec
}

// Cube maps a sticker's ID to where it is now. ID/9 is the sticker's home face
// and so its color, and ID%9 is its home square, in reading order.
type Cube [54]Sticker

func NewCube() Cube {
	var c Cube
	for f, face := range faces {
		right := face.up.Cross(face.normal)
		for i := range 9 {
			row, col := 1-i/3, i%3-1
			var p Vec
			for k := range 3 {
				p[k] = face.normal[k] + face.up[k]*row + right[k]*col
			}
			c[f*9+i] = Sticker{p, face.normal, face.up}
		}
	}
	return c
}

// Front returns the IDs of the stickers on the front face, in reading order.
func (c *Cube) Front() (ids [9]int) {
	for id, s := range c {
		if s.Normal == axisF {
			ids[(1-s.Pos[1])*3+s.Pos[0]+1] = id
		}
	}
	return ids
}

// FrontTurns returns how many quarter turns clockwise a sticker on the front face
// is from the right way up.
func (c *Cube) FrontTurns(id int) int {
	switch c[id].Up {
	case axisR:
		return 1
	case axisU.Neg():
		return 2
	case axisR.Neg():
		return 3
	}
	return 0
}

// Solved reports whether every face is one color, however the cube is held.
func (c *Cube) Solved() bool {
	color := map[Vec]int{}
	for id, s := range c {
		if f, ok := color[s.Normal]; ok && f != id/9 {
			return false
		}
		color[s.Normal] = id / 9
	}
	return true
}

// Move is a turn of some layers about an axis.
type Move struct {
	Base   string // the letter, such as R, Rw or x
	Axis   Vec
	Layers []int // which layers turn, counted along Axis: 1 is the outer one
	Turns  int   // quarter turns clockwise: 1, 2, or -1
}

func (m Move) String() string {
	return m.Base + map[int]string{1: "", 2: "2", -1: "'"}[m.Turns]
}

func (m Move) Inverse() Move {
	if m.Turns != 2 {
		m.Turns = -m.Turns
	}
	return m
}

// Turning reports whether the cubie at pos is in a layer that m turns.
func (m Move) Turning(pos Vec) bool {
	d := m.Axis.Dot(pos)
	for _, l := range m.Layers {
		if l == d {
			return true
		}
	}
	return false
}

func (c *Cube) Apply(m Move) {
	for i := range c {
		if !m.Turning(c[i].Pos) {
			continue
		}
		s := &c[i]
		for range (m.Turns + 4) % 4 {
			s.Pos, s.Normal, s.Up = s.Pos.clockwise(m.Axis), s.Normal.clockwise(m.Axis), s.Up.clockwise(m.Axis)
		}
	}
}

// Flow returns the direction the front face's stickers travel as m starts, or
// zero if m spins the front face in place or leaves it alone.
func (m Move) Flow() Vec {
	v := axisF.Cross(m.Axis)
	if m.Turns < 0 {
		v = v.Neg()
	}
	return v
}

var moveTable = func() map[string]Move {
	t := map[string]Move{}
	for name, axis := range map[string]Vec{
		"R": axisR, "L": axisR.Neg(), "U": axisU, "D": axisU.Neg(), "F": axisF, "B": axisF.Neg(),
	} {
		t[name] = Move{Axis: axis, Layers: []int{1}}
		wide := Move{Axis: axis, Layers: []int{1, 0}}
		t[name+"w"], t[strings.ToLower(name)] = wide, wide
	}
	t["M"] = Move{Axis: axisR.Neg(), Layers: []int{0}}
	t["E"] = Move{Axis: axisU.Neg(), Layers: []int{0}}
	t["S"] = Move{Axis: axisF, Layers: []int{0}}
	all := []int{1, 0, -1}
	t["x"], t["y"], t["z"] = Move{Axis: axisR, Layers: all}, Move{Axis: axisU, Layers: all}, Move{Axis: axisF, Layers: all}
	return t
}()

// FaceMoves returns the fewest whole-cube turns, at most two, that bring a face to
// the front. A face is named by its center, as an index into faceNames. It always
// arrives the same way up, with the same center above it, so its stickers are in
// the same squares however the cube was held.
func (c Cube) FaceMoves(face int) []Move {
	above := 0
	for f := range faces {
		if faces[f].normal == faces[face].up {
			above = f
		}
	}
	there := func(c Cube) bool {
		return c[face*9+4].Normal == axisF && c[above*9+4].Normal == axisU
	}
	if there(c) {
		return nil
	}
	var turns []Move
	for _, name := range []string{"x", "y", "z"} {
		for _, n := range []int{1, -1, 2} {
			m := moveTable[name]
			m.Base, m.Turns = name, n
			turns = append(turns, m)
		}
	}
	var two []Move
	for _, a := range turns {
		once := c
		once.Apply(a)
		if there(once) {
			return []Move{a}
		}
		for _, b := range turns {
			twice := once
			twice.Apply(b)
			if two == nil && there(twice) {
				two = []Move{a, b}
			}
		}
	}
	return two
}

// ParseMoves reads standard notation: R U2 F' Rw r M x, with or without spaces.
func ParseMoves(s string) ([]Move, error) {
	s = strings.NewReplacer("’", "'", "‘", "'", "`", "'", "(", " ", ")", " ", ",", " ").Replace(s)
	var out []Move
	for i := 0; i < len(s); {
		if strings.ContainsRune(" \t\r\n", rune(s[i])) {
			i++
			continue
		}
		start, name := i, s[i:i+1]
		i++
		if i < len(s) && s[i] == 'w' {
			name += "w"
			i++
		}
		m, ok := moveTable[name]
		if !ok {
			return nil, fmt.Errorf("%q isn't a move; use R L U D F B, M E S or x y z, then ' or 2", strings.Fields(s[start:])[0])
		}
		m.Base, m.Turns = name, 1
		if i < len(s) && s[i] == '2' {
			m.Turns = 2
			i++
		}
		if i < len(s) && s[i] == '\'' {
			m = m.Inverse()
			i++
		}
		out = append(out, m)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no moves given")
	}
	return out, nil
}

// Unwind returns the moves that undo history, merging repeated turns.
func Unwind(history []Move) []Move {
	var out []Move
	for i := len(history) - 1; i >= 0; i-- {
		m := history[i].Inverse()
		if n := len(out); n > 0 && out[n-1].Base == m.Base {
			t := ((out[n-1].Turns+m.Turns)%4 + 4) % 4
			out = out[:n-1]
			if t == 0 {
				continue
			}
			if t == 3 {
				t = -1
			}
			m.Turns = t
		}
		out = append(out, m)
	}
	return out
}

func Scramble(n int) []Move {
	var out []Move
	last := ""
	for len(out) < n {
		name := string("RLUDFB"[rand.IntN(6)])
		if name == last {
			continue
		}
		last = name
		m := moveTable[name]
		m.Base, m.Turns = name, []int{1, 2, -1}[rand.IntN(3)]
		out = append(out, m)
	}
	return out
}

func formatMoves(ms []Move) string {
	s := make([]string, len(ms))
	for i, m := range ms {
		s[i] = m.String()
	}
	return strings.Join(s, " ")
}

// faceTurns leaves out the moves that only turn the whole cube.
func faceTurns(ms []Move) (out []Move) {
	for _, m := range ms {
		if len(m.Layers) < 3 {
			out = append(out, m)
		}
	}
	return out
}
