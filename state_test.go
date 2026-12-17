package main

import "testing"

func TestLoaderRoundTrip(t *testing.T) {
	for _, text := range []string{"", "a\n", "a", "a\nb\n\n", "a\nb"} {
		with := withLoader(text, "/x/keys.lua")
		if with == text {
			t.Errorf("%q: loader not added", text)
		}
		if got := withoutLoader(with); got != text {
			t.Errorf("%q came back as %q", text, got)
		}
		if again := withLoader(with, "/x/keys.lua"); again != with {
			t.Errorf("%q: adding twice gave %q", text, again)
		}
		// An edit made while rexcube runs survives.
		if got := withoutLoader(with + "-- mine\n"); text != "" && text[len(text)-1] == '\n' && got != text+"-- mine\n" {
			t.Errorf("%q: lost an edit: %q", text, got)
		}
	}
}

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
