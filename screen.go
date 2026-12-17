package main

import (
	"image"
	"math"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/gomonobold"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	"golang.org/x/text/width"
)

// Cell sizes on a sticker's texture, in pixels. Text is drawn larger than it
// usually appears on the cube, and scaled down smoothly.
const (
	cellW = 8
	cellH = 16
)

type style struct {
	fg, bg               RGB
	bold, dim, inverse   bool
	underline, concealed bool
}

type cell struct {
	r rune
	style
}

// parseScreen reads the last rows lines of a terminal's "vt" format, which is
// plain lines of text with color sequences (SGR) and nothing else.
func parseScreen(text string, cols, rows int, th *Theme) []cell {
	base := style{fg: th.Fg, bg: th.Bg}
	cells := make([]cell, cols*rows)
	for i := range cells {
		cells[i] = cell{' ', base}
	}
	lines := strings.Split(text, "\r\n")
	if len(lines) > rows {
		lines = lines[len(lines)-rows:]
	}
	s := base
	for y, line := range lines {
		for x := 0; line != ""; {
			if line[0] == 0x1b {
				line = escape(line, &s, base, th)
				continue
			}
			r, n := utf8.DecodeRuneInString(line)
			line = line[n:]
			w := runeWidth(r)
			if w == 0 || x+w > cols {
				continue
			}
			for i := range w {
				cells[y*cols+x+i] = cell{' ', s}
			}
			cells[y*cols+x].r = r
			x += w
		}
	}
	return cells
}

// escape consumes the escape sequence at the start of line, and applies it to s
// if it sets colors.
func escape(line string, s *style, base style, th *Theme) string {
	if len(line) < 2 {
		return ""
	}
	if line[1] == ']' { // OSC, such as a hyperlink
		if i := strings.Index(line, "\x1b\\"); i > 0 {
			return line[i+2:]
		}
		return ""
	}
	if line[1] != '[' {
		return line[2:]
	}
	end := strings.IndexFunc(line[2:], func(r rune) bool { return r >= 0x40 && r <= 0x7e })
	if end < 0 {
		return ""
	}
	body, rest := line[2:2+end], line[3+end:]
	if line[2+end] != 'm' {
		return rest
	}
	// A colon separates the parts of one attribute, as in 4:3 for a curly
	// underline. Only colors need them, and 38:2::r:g:b has an extra empty part.
	var p []int
	for _, f := range strings.Split(body, ";") {
		sub := strings.Split(f, ":")
		if len(sub) == 6 {
			sub = append(sub[:2], sub[3:]...)
		}
		if len(sub) > 1 && sub[0] != "38" && sub[0] != "48" {
			sub = sub[:1]
		}
		for _, n := range sub {
			v, _ := strconv.Atoi(n)
			p = append(p, v)
		}
	}
	for i := 0; i < len(p); i++ {
		switch n := p[i]; {
		case n == 0:
			*s = base
		case n == 1:
			s.bold = true
		case n == 2:
			s.dim = true
		case n == 4:
			s.underline = true
		case n == 7:
			s.inverse = true
		case n == 8:
			s.concealed = true
		case n == 22:
			s.bold, s.dim = false, false
		case n == 24:
			s.underline = false
		case n == 27:
			s.inverse = false
		case n == 28:
			s.concealed = false
		case n >= 30 && n <= 37:
			s.fg = th.color(n - 30)
		case n >= 90 && n <= 97:
			s.fg = th.color(n - 90 + 8)
		case n >= 40 && n <= 47:
			s.bg = th.color(n - 40)
		case n >= 100 && n <= 107:
			s.bg = th.color(n - 100 + 8)
		case n == 39:
			s.fg = base.fg
		case n == 49:
			s.bg = base.bg
		case n == 38 || n == 48 || n == 58:
			var c RGB
			switch {
			case i+2 < len(p) && p[i+1] == 5:
				c = th.color(p[i+2] & 255)
				i += 2
			case i+4 < len(p) && p[i+1] == 2:
				c = RGB{uint8(p[i+2]), uint8(p[i+3]), uint8(p[i+4])}
				i += 4
			default:
				return rest
			}
			if n == 38 {
				s.fg = c
			} else if n == 48 {
				s.bg = c
			}
		}
	}
	return rest
}

func runeWidth(r rune) int {
	switch {
	case r < 0x20 || r == 0x7f || r == 0x200d || (r >= 0x300 && r < 0x370) || (r >= 0xfe00 && r <= 0xfe0f):
		return 0
	case r < 0x1100:
		return 1
	case r >= 0x1f300 && r <= 0x1faff:
		return 2
	}
	if k := width.LookupRune(r).Kind(); k == width.EastAsianWide || k == width.EastAsianFullwidth {
		return 2
	}
	return 1
}

// Texture is an image with successively halved copies, for smooth shrinking.
type Texture struct {
	levels []*level
}

type level struct {
	w, h int
	pix  []uint8 // RGB
}

func (l *level) fill(x0, y0, x1, y1 int, c RGB) {
	for y := max(0, y0); y < min(l.h, y1); y++ {
		for x := max(0, x0); x < min(l.w, x1); x++ {
			copy(l.pix[(y*l.w+x)*3:], c[:])
		}
	}
}

func newTexture(l *level) *Texture {
	t := &Texture{levels: []*level{l}}
	for l.w > 32 && l.h > 32 {
		half := &level{w: l.w / 2, h: l.h / 2}
		half.pix = make([]uint8, half.w*half.h*3)
		for y := range half.h {
			for x := range half.w {
				a, b := (2*y*l.w+2*x)*3, ((2*y+1)*l.w+2*x)*3
				for k := range 3 {
					half.pix[(y*half.w+x)*3+k] = uint8((int(l.pix[a+k]) + int(l.pix[a+3+k]) + int(l.pix[b+k]) + int(l.pix[b+3+k]) + 2) / 4)
				}
			}
		}
		t.levels = append(t.levels, half)
		l = half
	}
	return t
}

// sample reads the color at u, v (0 to 1) from a copy of the image, blending the
// four nearest pixels.
func (l *level) sample(u, v float64) (c [3]float64) {
	x, y := u*float64(l.w)-0.5, v*float64(l.h)-0.5
	x, y = min(max(x, 0), float64(l.w-1)), min(max(y, 0), float64(l.h-1))
	x0, y0 := int(x), int(y)
	fx, fy := x-float64(x0), y-float64(y0)
	dx, dy := 3, l.w*3
	if x0 == l.w-1 {
		dx = 0
	}
	if y0 == l.h-1 {
		dy = 0
	}
	i := (y0*l.w + x0) * 3
	for k := range 3 {
		p := l.pix[i+k:]
		top := float64(p[0])*(1-fx) + float64(p[dx])*fx
		bottom := float64(p[dy])*(1-fx) + float64(p[dx+dy])*fx
		c[k] = top*(1-fy) + bottom*fy
	}
	return c
}

// Glyphs draws characters. It isn't safe for concurrent use.
type Glyphs struct {
	faces    [2]font.Face // regular and bold
	baseline int
	cache    map[cell]*image.Alpha
}

func NewGlyphs() (*Glyphs, error) {
	g := &Glyphs{cache: map[cell]*image.Alpha{}}
	fonts := [2]*opentype.Font{}
	// Menlo covers far more of what terminals draw than the built-in Go Mono.
	if b, err := os.ReadFile("/System/Library/Fonts/Menlo.ttc"); err == nil {
		if c, err := opentype.ParseCollection(b); err == nil && c.NumFonts() > 1 {
			fonts[0], _ = c.Font(0)
			fonts[1], _ = c.Font(1)
		}
	}
	if fonts[0] == nil || fonts[1] == nil {
		for i, ttf := range [][]byte{gomono.TTF, gomonobold.TTF} {
			f, err := opentype.Parse(ttf)
			if err != nil {
				return nil, err
			}
			fonts[i] = f
		}
	}
	for i, f := range fonts {
		face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: cellW / 0.602, DPI: 72, Hinting: font.HintingNone})
		if err != nil {
			return nil, err
		}
		g.faces[i] = face
	}
	m := g.faces[0].Metrics()
	g.baseline = (cellH-(m.Ascent+m.Descent).Ceil())/2 + m.Ascent.Round()
	return g, nil
}

func (g *Glyphs) mask(r rune, bold bool) *image.Alpha {
	key := cell{r: r, style: style{bold: bold}}
	if m, ok := g.cache[key]; ok {
		return m
	}
	m := image.NewAlpha(image.Rect(0, 0, cellW*runeWidth(r), cellH))
	g.cache[key] = m
	if r == 0xe0b0 || r == 0xe0b2 { // the solid arrows of powerline prompts
		for y := range cellH {
			n := int(cellW * (1 - math.Abs(float64(y)+0.5-cellH/2)/(cellH/2)))
			for x := range n {
				if r == 0xe0b2 {
					x = cellW - 1 - x
				}
				m.Pix[y*m.Stride+x] = 255
			}
		}
		return m
	}
	face := g.faces[0]
	if bold {
		face = g.faces[1]
	}
	if _, ok := face.GlyphAdvance(r); !ok {
		return m
	}
	d := font.Drawer{Dst: m, Src: image.Opaque, Face: face, Dot: fixed.P(0, g.baseline)}
	d.DrawString(string(r))
	return m
}

// Draw renders a terminal's screen as a sticker.
func (g *Glyphs) Draw(cells []cell, cols, rows int) *Texture {
	l := &level{w: cols * cellW, h: rows * cellH}
	l.pix = make([]uint8, l.w*l.h*3)
	for i, c := range cells {
		x0, y0 := i%cols*cellW, i/cols*cellH
		fg, bg := c.fg, c.bg
		if c.inverse {
			fg, bg = bg, fg
		}
		if c.dim {
			fg = mix(fg, bg, 0.4)
		}
		// A wide character's second half keeps the background it already has.
		if !(i%cols > 0 && runeWidth(cells[i-1].r) == 2) {
			l.fill(x0, y0, x0+cellW*runeWidth(c.r), y0+cellH, bg)
		}
		if c.underline {
			l.fill(x0, y0+cellH-2, x0+cellW, y0+cellH-1, fg)
		}
		if c.r == ' ' || c.concealed {
			continue
		}
		m := g.mask(c.r, c.bold)
		for y := range m.Rect.Dy() {
			for x := range min(m.Rect.Dx(), l.w-x0) {
				if a := int(m.Pix[y*m.Stride+x]); a > 0 {
					p := l.pix[((y0+y)*l.w+x0+x)*3:]
					for k := range 3 {
						p[k] = uint8((int(p[k])*(255-a) + int(fg[k])*a) / 255)
					}
				}
			}
		}
	}
	return newTexture(l)
}
