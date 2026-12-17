package main

import (
	"image"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/gomonobold"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	"golang.org/x/text/width"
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

// parseScreen reads the last rows lines of a terminal's "vt" format, or those
// back lines before them. The format is lines of text with color sequences (SGR),
// and sequences to erase and to skip cells.
func parseScreen(text string, cols, rows, back int, th *Theme) []cell {
	base := style{fg: th.Fg, bg: th.Bg}
	cells := make([]cell, cols*rows)
	for i := range cells {
		cells[i] = cell{' ', base}
	}
	lines := strings.Split(text, "\r\n")
	lines = lines[:max(len(lines)-back, min(rows, len(lines)))]
	lines = lines[max(len(lines)-rows, 0):]
	s := base
	for y, line := range lines {
		for x := 0; line != ""; {
			if line[0] == 0x1b {
				if n, final, rest := csiNumber(line); final == 'X' { // erase n cells
					for i := x; i < min(x+n, cols); i++ {
						cells[y*cols+i] = cell{' ', s}
					}
					line = rest
				} else if final == 'C' { // skip n cells
					x += n
					line = rest
				} else {
					line = escape(line, &s, base, th)
				}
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

// csiNumber splits off a control sequence with at most one number, such as
// ESC [ 80 X. Its final byte is 0 if line starts with anything else.
func csiNumber(line string) (n int, final byte, rest string) {
	i := 2
	for ; i < len(line) && line[i] >= '0' && line[i] <= '9'; i++ {
		n = n*10 + int(line[i]-'0')
	}
	if i >= len(line) || line[1] != '[' || n > 10000 {
		return 0, 0, ""
	}
	return max(n, 1), line[i], line[i+1:]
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

// Glyphs draws characters in cells of one size. It isn't safe for concurrent use.
type Glyphs struct {
	w, h     int
	fonts    []*opentype.Font // regular, bold, then others for missing characters
	faces    []font.Face
	baseline int
	cache    map[cell]*image.Alpha
}

// loadFonts finds the fonts to draw with. Menlo covers most of what terminals
// draw, and Go Mono is built in for when there is no Menlo. The rest fill in prompt
// symbols and other scripts.
var loadFonts = sync.OnceValues(func() ([]*opentype.Font, error) {
	var fonts []*opentype.Font
	if b, err := os.ReadFile("/System/Library/Fonts/Menlo.ttc"); err == nil {
		if c, err := opentype.ParseCollection(b); err == nil && c.NumFonts() > 1 {
			regular, err0 := c.Font(0)
			bold, err1 := c.Font(1)
			if err0 == nil && err1 == nil {
				fonts = []*opentype.Font{regular, bold}
			}
		}
	}
	if fonts == nil {
		for _, ttf := range [][]byte{gomono.TTF, gomonobold.TTF} {
			f, err := opentype.Parse(ttf)
			if err != nil {
				return nil, err
			}
			fonts = append(fonts, f)
		}
	}
	var extra []string
	for _, pattern := range []string{"*Nerd*Regular*.ttf", "*Powerline*.ttf", "*Powerline*.otf"} {
		m, _ := filepath.Glob(filepath.Join(os.Getenv("HOME"), "Library/Fonts", pattern))
		extra = append(extra, m[:min(1, len(m))]...)
	}
	extra = append(extra, "/System/Library/Fonts/Apple Symbols.ttf", "/System/Library/Fonts/Supplemental/Arial Unicode.ttf")
	for _, path := range extra {
		if b, err := os.ReadFile(path); err == nil {
			if f, err := opentype.Parse(b); err == nil {
				fonts = append(fonts, f)
			}
		}
	}
	return fonts, nil
})

func NewGlyphs(w, h int) (*Glyphs, error) {
	fonts, err := loadFonts()
	if err != nil {
		return nil, err
	}
	g := &Glyphs{w: w, h: h, fonts: fonts, cache: map[cell]*image.Alpha{}}
	for _, f := range fonts {
		// A character of Menlo is 0.602 as wide as its size. Short cells need smaller
		// text than their width allows.
		size := min(float64(w)/0.602, float64(h)/1.12)
		face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
		if err != nil {
			return nil, err
		}
		g.faces = append(g.faces, face)
	}
	m := g.faces[0].Metrics()
	g.baseline = (h-(m.Ascent+m.Descent).Ceil())/2 + m.Ascent.Round()
	return g, nil
}

func (g *Glyphs) mask(r rune, bold bool) *image.Alpha {
	key := cell{r: r, style: style{bold: bold}}
	if m, ok := g.cache[key]; ok {
		return m
	}
	m := image.NewAlpha(image.Rect(0, 0, g.w*runeWidth(r), g.h))
	g.cache[key] = m
	if drawShape(m, r) {
		return m
	}
	var buf sfnt.Buffer
	for i, f := range g.fonts {
		if bold && i == 0 {
			i, f = 1, g.fonts[1]
		}
		if n, err := f.GlyphIndex(&buf, r); err == nil && n != 0 {
			d := font.Drawer{Dst: m, Src: image.Opaque, Face: g.faces[i], Dot: fixed.P(0, g.baseline)}
			if i > 1 { // center it, because its width is another font's
				d.Dot.X = max(0, (fixed.I(m.Rect.Dx())-d.MeasureString(string(r)))/2)
			}
			d.DrawString(string(r))
			break
		}
	}
	return m
}

// lines maps line-drawing characters to the arms that meet in the middle of the
// cell: 1 up, 2 right, 4 down, 8 left.
var lines = map[rune]int{
	'─': 10, '━': 10, '│': 5, '┃': 5, '┌': 6, '┐': 12, '└': 3, '┘': 9,
	'├': 7, '┤': 13, '┬': 14, '┴': 11, '┼': 15, '╭': 6, '╮': 12, '╰': 3, '╯': 9,
	'┏': 6, '┓': 12, '┗': 3, '┛': 9, '┣': 7, '┫': 13, '┳': 14, '┻': 11, '╋': 15,
	'═': 10, '║': 5, '╔': 6, '╗': 12, '╚': 3, '╝': 9,
	'╴': 8, '╵': 1, '╶': 2, '╷': 4,
}

// drawShape draws the characters that have to fill their cell exactly to join up
// with their neighbors, which a font's versions wouldn't at every size.
func drawShape(m *image.Alpha, r rune) bool {
	w, h := m.Rect.Dx(), m.Rect.Dy()
	fill := func(x0, y0, x1, y1 int, a uint8) {
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				m.Pix[y*m.Stride+x] = a
			}
		}
	}
	if arms, ok := lines[r]; ok {
		t := max(1, w/8)
		x, y := (w-t)/2, (h-t)/2
		for i, box := range [4][4]int{{x, 0, x + t, y + t}, {x, y, w, y + t}, {x, y, x + t, h}, {0, y, x + t, y + t}} {
			if arms>>i&1 == 1 {
				fill(box[0], box[1], box[2], box[3], 255)
			}
		}
		return true
	}
	switch {
	case r == '▀':
		fill(0, 0, w, h/2, 255)
	case r >= '▁' && r <= '█': // lower eighths
		fill(0, h-h*int(r-'▁'+1)/8, w, h, 255)
	case r >= '▉' && r <= '▏': // left eighths
		fill(0, 0, max(1, w*int('▏'-r+1)/8), h, 255)
	case r == '▐':
		fill(w/2, 0, w, h, 255)
	case r >= '░' && r <= '▓':
		fill(0, 0, w, h, uint8(64*(r-'░'+1)))
	case r >= '▖' && r <= '▟': // quadrants: 1 top left, 2 top right, 4 bottom left, 8 bottom right
		q := [...]int{4, 8, 1, 13, 9, 7, 11, 2, 6, 14}[r-'▖']
		for i, box := range [4][4]int{{0, 0, w / 2, h / 2}, {w / 2, 0, w, h / 2}, {0, h / 2, w / 2, h}, {w / 2, h / 2, w, h}} {
			if q>>i&1 == 1 {
				fill(box[0], box[1], box[2], box[3], 255)
			}
		}
	case r == 0xe0b0 || r == 0xe0b2: // the solid arrows of powerline prompts
		for y := range h {
			n := int(float64(w)*(1-math.Abs(float64(y)+0.5-float64(h)/2)/(float64(h)/2)) + 0.5)
			if r == 0xe0b0 {
				fill(0, y, n, y+1, 255)
			} else {
				fill(w-n, y, w, y+1, 255)
			}
		}
	default:
		return false
	}
	return true
}

// Cursor is where a terminal's cursor is, and whether the terminal has the focus.
type Cursor struct {
	Col, Row int
	Shown    bool
	Focused  bool
}

// Draw renders a terminal's screen.
func (g *Glyphs) Draw(cells []cell, cols, rows int, cur Cursor, th *Theme) *level {
	l := &level{w: cols * g.w, h: rows * g.h}
	l.pix = make([]uint8, l.w*l.h*3)
	at := -1
	if cur.Shown && cur.Col < cols && cur.Row < rows {
		at = cur.Row*cols + cur.Col
	}
	for i, c := range cells {
		x0, y0 := i%cols*g.w, i/cols*g.h
		fg, bg := c.fg, c.bg
		if c.inverse {
			fg, bg = bg, fg
		}
		if c.dim {
			fg = mix(fg, bg, 0.4)
		}
		if i == at && cur.Focused {
			fg, bg = th.Bg, th.Fg
		}
		// A wide character's second half keeps the background it already has.
		if !(i%cols > 0 && runeWidth(cells[i-1].r) == 2) {
			l.fill(x0, y0, x0+g.w*runeWidth(c.r), y0+g.h, bg)
		}
		if c.underline {
			l.fill(x0, y0+g.h-g.h/8, x0+g.w, y0+g.h-g.h/8+max(1, g.h/16), fg)
		}
		if c.r != ' ' && !c.concealed {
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
	}
	if at >= 0 && !cur.Focused { // an outline, as terminals draw it
		x, y, t := cur.Col*g.w, cur.Row*g.h, max(1, g.w/8)
		l.fill(x, y, x+g.w, y+t, th.Fg)
		l.fill(x, y+g.h-t, x+g.w, y+g.h, th.Fg)
		l.fill(x, y, x+t, y+g.h, th.Fg)
		l.fill(x+g.w-t, y, x+g.w, y+g.h, th.Fg)
	}
	return l
}

// unturn converts a point in a w by h image that shows something turned clockwise
// by quarter turns into the point of the original that is there.
func unturn(x, y, w, h, turns int) (int, int) {
	switch turns {
	case 1:
		return y, w - 1 - x
	case 2:
		return w - 1 - x, h - 1 - y
	case 3:
		return h - 1 - y, x
	}
	return x, y
}

// turned returns an image of w by h pixels that shows l turned clockwise, on bg.
func (l *level) turned(w, h, turns int, bg RGB) *level {
	out := &level{w: w, h: h, pix: make([]uint8, w*h*3)}
	for y := range h {
		for x := range w {
			c := bg[:]
			if u, v := unturn(x, y, w, h, turns); u < l.w && v < l.h {
				c = l.pix[(v*l.w+u)*3:][:3]
			}
			copy(out.pix[(y*w+x)*3:], c)
		}
	}
	return out
}
