package main

import "testing"

func TestSplitFor(t *testing.T) {
	for _, c := range []struct {
		w, h   int
		below  bool
		square bool // whether the window leaves room for exactly square panes
	}{
		{3440, 2090, false, true},
		{1600, 1000, false, true},
		{1000, 1600, true, true},
		{2125, 2660, true, false},
		{1000, 1000, false, false},
	} {
		s := splitFor(c.w, c.h)
		w, h := float64(c.w), float64(c.h)
		if s.Below {
			h *= s.Ratio
		} else {
			w *= s.Ratio
		}
		aspect := max(w/h, h/w)
		if s.Below != c.below || aspect > 1.4 || c.square && aspect > 1.01 {
			t.Errorf("%dx%d: %+v makes panes with aspect %.2f", c.w, c.h, s, aspect)
		}
	}
}
