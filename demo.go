package main

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// demoRuns says what the demo runs in which stickers: 31 of the 54, spread over
// all faces. A name in effects is an animation, and the rest are shell commands, in
// which % is this repository's directory.
var demoRuns = map[string]string{
	"F1": "rain", "F2": `cowsay "I'm on a cube"`, "F3": "clock", "F5": "donut", "F7": "life", "F9": "htop",
	"R2": "fire", "R4": "maze", "R5": "cmatrix", "R6": "ls -la %", "R8": "waves",
	"U1": "plasma", "U2": "git -C % log -p", "U3": "stars", "U5": "life", "U7": "git -C % log --oneline --graph | head -20", "U9": "equalizer",
	"B2": "vim -R %/cube.go", "B4": "rain", "B6": "cal", "B7": "PERL5OPT=-I%\\ -MTerminalBackground asciiquarium", "B9": "stars",
	"L1": "equalizer", "L3": "maze", "L5": "fire", "L7": "stars", "L9": "less %/README.md",
	"D2": "waves", "D4": "clock", "D6": "plasma", "D8": "rain",
}

func demo() error {
	if err := start(); err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	dir := filepath.Dir(filepath.Dir(self)) // from bin/rexcube
	var st *State
	for range 150 { // until every terminal has started
		time.Sleep(200 * time.Millisecond)
		if st, err = LoadState(); err == nil && !slices.Contains(st.Blocks, "") && len(st.Stands) > 0 {
			break
		}
	}
	if err != nil || slices.Contains(st.Blocks, "") {
		return errors.New("the cube didn't finish starting")
	}
	time.Sleep(time.Second) // for the shells to show their prompts
	rex, err := Dial(st.Rex, st.Session)
	if err != nil {
		return err
	}
	defer rex.Close()
	for id, block := range st.Blocks {
		run, ok := demoRuns[stickerName(id)]
		if !ok {
			continue
		}
		if _, ok := effects[run]; ok {
			run = quote(self) + " show " + run
		}
		run = strings.ReplaceAll(run, "%", quote(dir))
		// Starting with a space keeps it out of the history of shells set up for that.
		if err := rex.Term(block, "write", args{"data": " clear; " + run + "\r"}, nil); err != nil {
			return err
		}
	}
	fmt.Printf("Started something in %d of the 54 terminals. Press q in one to stop an animation.\n", len(demoRuns))
	return nil
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// canvas is a screen of characters, each in a style: 0 normal, 1 bold, 2 dim. The
// effects leave colors alone, so that a sticker keeps its own.
type canvas struct {
	w, h  int
	chars []rune
	looks []uint8
}

func newCanvas(w, h int) *canvas {
	return &canvas{w, h, []rune(strings.Repeat(" ", w*h)), make([]uint8, w*h)}
}

func (c *canvas) set(x, y int, r rune, look uint8) {
	if x >= 0 && x < c.w && y >= 0 && y < c.h {
		c.chars[y*c.w+x], c.looks[y*c.w+x] = r, look
	}
}

func (c *canvas) String() string {
	var b strings.Builder
	b.WriteString("\x1b[?2026h\x1b[H")
	look := uint8(0)
	for i, r := range c.chars {
		if i > 0 && i%c.w == 0 {
			b.WriteString("\r\n")
		}
		if l := c.looks[i]; l != look {
			b.WriteString([]string{"\x1b[0m", "\x1b[0;1m", "\x1b[0;2m"}[l])
			look = l
		}
		b.WriteRune(r)
	}
	b.WriteString("\x1b[0m\x1b[?2026l")
	return b.String()
}

// shade draws a brightness from 0 to 1.
func (c *canvas) shade(x, y int, v float64) {
	c.set(x, y, []rune(" ░▒▓█")[min(max(int(v*5), 0), 4)], 0)
}

// An effect returns a function that draws frame t. Effects that keep state start
// over if the size changes.
var effects = map[string]func() func(c *canvas, t int){
	"rain": func() func(*canvas, int) {
		const glyphs = "abcdefghijklmnopqrstuvwxyz0123456789@#$%&*+=<>"
		return func(c *canvas, t int) {
			for x := 0; x < c.w; x += 2 {
				r := rand.New(rand.NewPCG(uint64(x), 7))
				length, speed := 5+r.IntN(c.h), 1+r.IntN(2)
				head := (t*speed/2 + r.IntN(1000)) % (c.h + length)
				for i := range length {
					look := uint8(0)
					if i == 0 {
						look = 1
					} else if i > length/2 {
						look = 2
					}
					c.set(x, head-i, rune(glyphs[rand.New(rand.NewPCG(uint64(x), uint64(head-i+t/8))).IntN(len(glyphs))]), look)
				}
			}
		}
	},
	"life": func() func(*canvas, int) {
		var cells []bool
		var w, h int
		return func(c *canvas, t int) {
			if w != c.w || h != c.h || t%400 == 0 {
				w, h = c.w, c.h
				cells = make([]bool, w*h*2) // two to a character
				for i := range cells {
					cells[i] = rand.IntN(4) == 0
				}
			}
			rows, next := h*2, make([]bool, len(cells))
			for y := range rows {
				for x := range w {
					n := 0
					for d := range 9 {
						if d != 4 && cells[(y+d/3-1+rows)%rows*w+(x+d%3-1+w)%w] {
							n++
						}
					}
					next[y*w+x] = n == 3 || n == 2 && cells[y*w+x]
				}
			}
			cells = next
			for y := range h {
				for x := range w {
					up, down := cells[2*y*w+x], cells[(2*y+1)*w+x]
					switch {
					case up && down:
						c.set(x, y, '█', 0)
					case up:
						c.set(x, y, '▀', 0)
					case down:
						c.set(x, y, '▄', 0)
					}
				}
			}
		}
	},
	"donut": func() func(*canvas, int) {
		return func(c *canvas, t int) {
			depth := make([]float64, c.w*c.h)
			sa, ca := math.Sincos(float64(t) * 0.07)
			sb, cb := math.Sincos(float64(t) * 0.03)
			size := min(float64(c.w)*0.32, float64(c.h)*0.64)
			for a := 0.0; a < 2*math.Pi; a += 0.07 {
				for b := 0.0; b < 2*math.Pi; b += 0.03 {
					st, ct := math.Sincos(a)
					sp, cp := math.Sincos(b)
					ring := ct + 2
					x := ring*(cb*cp+sa*sb*sp) - st*ca*sb
					y := ring*(sb*cp-sa*cb*sp) + st*ca*cb
					near := 1 / (5 + ca*ring*sp + st*sa)
					px, py := int(float64(c.w)/2+2*size*near*x), int(float64(c.h)/2-size*near*y)
					if px < 0 || px >= c.w || py < 0 || py >= c.h || near <= depth[py*c.w+px] {
						continue
					}
					depth[py*c.w+px] = near
					light := cp*ct*sb - ca*ct*sp - sa*st + cb*(ca*st-ct*sa*sp)
					c.set(px, py, []rune(".,-~:;=!*#$@")[min(max(int(light*8), 0), 11)], 0)
				}
			}
		}
	},
	"fire": func() func(*canvas, int) {
		var heat []float64
		var w, h int
		return func(c *canvas, t int) {
			if w != c.w || h != c.h {
				w, h = c.w, c.h
				heat = make([]float64, w*(h+2))
			}
			for x := range w {
				heat[(h+1)*w+x] = float64(rand.IntN(2)) * 1.6
			}
			for y := range h + 1 {
				for x := range w {
					below := (y + 1) * w
					v := heat[below+(x-1+w)%w] + heat[below+x]*2 + heat[below+(x+1)%w]
					heat[y*w+x] = max(0, v/4-rand.Float64()*1.6/float64(h))
				}
			}
			for i := range w * h {
				c.shade(i%w, i/w, heat[i]*1.2)
			}
		}
	},
	"maze": func() func(*canvas, int) {
		return func(c *canvas, t int) {
			first := max(0, t*8/c.w-c.h+1) // scroll once it is full
			for y := range c.h {
				r := rand.New(rand.NewPCG(uint64(first+y), 3))
				for x := range c.w {
					if slash := r.IntN(2); (first+y)*c.w+x < t*8 {
						c.set(x, y, []rune("╱╲")[slash], 0)
					}
				}
			}
		}
	},
	"waves": func() func(*canvas, int) {
		return func(c *canvas, t int) {
			for x := range c.w {
				a, b := float64(x)*0.12+float64(t)*0.12, float64(x)*0.07-float64(t)*0.09
				level := (math.Sin(a)+math.Sin(b)+2.4)/4.8*float64(c.h)*0.9 + 0.5
				c.bar(x, level)
			}
		}
	},
	"equalizer": func() func(*canvas, int) {
		var bars []float64
		return func(c *canvas, t int) {
			if n := c.w/3 + 1; len(bars) != n {
				bars = make([]float64, n)
			}
			for i := range bars {
				beat := math.Abs(math.Sin(float64(t)*0.2+float64(i*i))) * (0.4 + 0.6*rand.Float64())
				bars[i] = max(bars[i]-0.07, beat)
				for x := range 2 {
					c.bar(i*3+x, bars[i]*float64(c.h)*0.95)
				}
			}
		}
	},
	"plasma": func() func(*canvas, int) {
		return func(c *canvas, t int) {
			s := float64(t) * 0.1
			for y := range c.h {
				for x := range c.w {
					fx, fy := float64(x)*0.11, float64(y)*0.22
					v := math.Sin(fx+s) + math.Sin(fy-s*0.7) + math.Sin((fx+fy)*0.7+s*0.5) + math.Sin(math.Hypot(fx-3, fy-3)-s)
					c.shade(x, y, v/6+0.42)
				}
			}
		}
	},
	"stars": func() func(*canvas, int) {
		return func(c *canvas, t int) {
			for i := range 140 {
				r := rand.New(rand.NewPCG(uint64(i), 5))
				x, y := r.Float64()*2-1, r.Float64()*2-1
				z := 1 - math.Mod(r.Float64()+float64(t)*0.012, 1)
				look, char := uint8(2), '·'
				if z < 0.3 {
					look, char = 1, '✦'
				} else if z < 0.6 {
					look, char = 0, '•'
				}
				c.set(int((x/z*0.3+0.5)*float64(c.w)), int((y/z*0.3+0.5)*float64(c.h)), char, look)
			}
		}
	},
	"clock": func() func(*canvas, int) {
		digits := [11]string{"████ ██ ██ ████", " █ ██  █  █ ███", "███  █████  ███", "███  ████  ████", "█ ██ ████  █  █",
			"████  ███  ████", "████  ████ ████", "███  █  █  █  █", "████ █████ ████", "████ ████  ████", "    █     █    "}
		return func(c *canvas, t int) {
			now := time.Now()
			text := now.Format("15:04:05")
			wide := 1 // each block's width
			if c.w >= 8*7 {
				wide = 2
			} else if c.w < 8*4 {
				text = now.Format("15:04")
			}
			x0, y0 := (c.w-(len(text)*(3*wide+1)-1))/2, c.h/2-3
			for i, d := range text {
				n := 10
				if d != ':' {
					n = int(d - '0')
				}
				for j, r := range []rune(digits[n]) {
					for k := range wide {
						c.set(x0+i*(3*wide+1)+j%3*wide+k, y0+j/3, r, 0)
					}
				}
			}
			for i, r := range now.Format("Monday, January 2") {
				c.set((c.w-len(now.Format("Monday, January 2")))/2+i, y0+7, r, 2)
			}
		}
	},
}

// bar draws a column up from the bottom, to an eighth of a character.
func (c *canvas) bar(x int, level float64) {
	for y := range c.h {
		if v := level - float64(c.h-1-y); v >= 1 {
			c.set(x, y, '█', 0)
		} else if v > 0.1 {
			c.set(x, y, '▁'+rune(v*7.99), 0)
		}
	}
}

// show plays an effect until q or ctrl+c.
func show(a []string) error {
	if len(a) != 1 || effects[a[0]] == nil {
		return errors.New("no such effect")
	}
	draw := effects[a[0]]()
	restore, err := rawMode(int(os.Stdin.Fd()))
	if err != nil {
		return err
	}
	os.Stdout.WriteString("\x1b[?1049h\x1b[?25l\x1b[?7l")
	defer func() {
		os.Stdout.WriteString("\x1b[?7h\x1b[?25h\x1b[?1049l")
		restore()
	}()
	stop := make(chan os.Signal, 2)
	signal.Notify(stop, syscall.SIGHUP, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		b := make([]byte, 16)
		for {
			n, err := os.Stdin.Read(b)
			if err != nil || strings.ContainsAny(string(b[:n]), "q\x03") {
				stop <- syscall.SIGINT
				return
			}
		}
	}()
	for t := 0; ; t++ {
		size := terminalSize()
		c := newCanvas(size.Columns, size.Rows)
		draw(c, t)
		if _, err := os.Stdout.WriteString(c.String()); err != nil {
			return nil
		}
		select {
		case <-stop:
			return nil
		case <-time.After(100 * time.Millisecond):
		}
	}
}
