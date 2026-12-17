package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

// Rex can't rotate a pane. So a sticker that is turned on the front face is shown
// by a stand-in: a pane with a live picture of the sticker's terminal, which stays
// hidden and gets everything typed in the pane.
//
// The stand-in's own program, `rexcube stand`, only sets its terminal up and
// waits. This program draws on that terminal and reads from it, through its tty.

type Stand struct {
	block string
	tty   *os.File
	id    int // the sticker it shows, or -1
	turns int // quarter turns clockwise

	image   int
	drawn   string // what the picture shows now
	modes   string // the terminal modes copied from the sticker's terminal
	scroll  int    // lines scrolled back
	focused bool
	rough   bool // the picture now is a quick one
	due     time.Time
	typed   time.Time

	// How the picture was last laid out, to find what is under the mouse.
	pane         Size
	cellW, cellH int
	screen       Size
	mouse, sgr   bool // what the sticker's terminal wants to hear
	alt, appKeys bool
	wantsFocus   bool
}

type Stands struct {
	rex   *Rex
	block func(id int) string // a sticker's terminal
	busy  func() bool         // whether the 3D cube is moving

	mu     sync.Mutex
	all    []*Stand
	glyphs map[[2]int]*Glyphs
	hidden bool
	wake   chan struct{}
}

func NewStands(rex *Rex, block func(int) string, busy func() bool) *Stands {
	return &Stands{rex: rex, block: block, busy: busy, glyphs: map[[2]int]*Glyphs{}, wake: make(chan struct{}, 1)}
}

// Make creates a stand-in and leaves it hidden. created is called with its block
// as soon as there is one.
func (s *Stands) Make(size Size, created func(string)) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	var r struct {
		BlockID string `json:"block_id"`
	}
	err = s.rex.Call("session.new_block", args{
		"flavor": shellFlavor, "label": "cube",
		"options": args{"command": []string{self, "stand"}, "shell": "none"},
	}, &r)
	if err != nil {
		return err
	}
	created(r.BlockID)
	fit(s.rex, r.BlockID, size)
	s.rex.Call("session.disown_block", args{"block_ids": []string{r.BlockID}}, nil)
	path, err := ttyOf(s.rex, r.BlockID)
	if err != nil {
		return err
	}
	// Opened without Go's poller, which doesn't support every tty.
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		return err
	}
	for range 100 { // until its program has set the terminal up
		if t, err := unix.IoctlGetTermios(fd, unix.TIOCGETA); err == nil && t.Lflag&unix.ICANON == 0 {
			st := &Stand{block: r.BlockID, tty: os.NewFile(uintptr(fd), path), id: -1, image: 1}
			s.mu.Lock()
			s.all = append(s.all, st)
			s.mu.Unlock()
			go s.read(st)
			return nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	unix.Close(fd)
	return errors.New("a stand-in pane didn't start")
}

// standMain is the program in a stand-in's pane.
func standMain() error {
	if _, err := rawMode(int(os.Stdin.Fd())); err != nil {
		return err
	}
	// The alternate screen, no cursor, focus reports, and the wheel as itself
	// rather than as arrow keys.
	os.Stdout.WriteString("\x1b[?1049h\x1b[?25l\x1b[?1004h\x1b[?1007l")
	for { // until Rex ends it, when the pane closes
		time.Sleep(time.Hour)
	}
}

// Show puts a sticker on a stand-in, and returns its block. It uses the one whose
// block is now if there is one, where it is. Otherwise it takes one that is free, drawn
// and ready to place in a pane of a size. While the 3D cube moves, the picture is a
// rough one, so that up to nine of them don't hold up the motion.
func (s *Stands) Show(now string, id, turns int, size Size) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.all, func(st *Stand) bool { return st.block == now })
	if i < 0 {
		i = slices.IndexFunc(s.all, func(st *Stand) bool { return st.id < 0 })
		if i < 0 {
			return "", errNoStand
		}
		s.all[i].focused = false
		fit(s.rex, s.all[i].block, size)
	}
	st := s.all[i]
	if st.id != id {
		st.id, st.scroll = id, 0
		s.rex.Call("session.set_block_label", args{"block_id": st.block, "label": stickerName(id)}, nil)
	}
	st.turns = turns
	st.drawn = ""
	return st.block, s.draw(st, s.busy())
}

var errNoStand = errors.New("no stand-in pane is free")

// Keep frees all stand-ins but these, and draws those again once the 3D cube is still:
// the pictures may be rough, or the app may have missed one that was drawn before it
// showed the pane.
func (s *Stands) Keep(blocks []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, st := range s.all {
		if !slices.Contains(blocks, st.block) {
			st.id = -1
		}
		st.drawn = ""
		st.due = time.Now().Add(60 * time.Millisecond)
	}
}

// Drop forgets a stand-in whose pane was closed, and reports whether it was one.
func (s *Stands) Drop(block string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.all)
	s.all = slices.DeleteFunc(s.all, func(st *Stand) bool { return st.block == block })
	return len(s.all) < n
}

func (s *Stands) Hide(hidden bool) {
	s.mu.Lock()
	s.hidden = hidden
	s.mu.Unlock()
}

// Run keeps the pictures up to date: at once after typing, quickly in the pane
// that has the focus, and a few times a second in the others.
func (s *Stands) Run() {
	tick := time.NewTicker(10 * time.Millisecond)
	for {
		select {
		case <-tick.C:
		case <-s.wake:
			time.Sleep(3 * time.Millisecond) // for the program to answer
		}
		s.mu.Lock()
		for _, st := range s.all {
			now := time.Now()
			typing := now.Sub(st.typed) < 200*time.Millisecond
			if st.id < 0 || s.hidden || now.Before(st.due) || s.busy() && !typing {
				continue
			}
			s.draw(st, false)
			wait := 200 * time.Millisecond
			if st.focused {
				wait = 33 * time.Millisecond
			}
			if typing {
				wait = 0
			}
			// A long scrollback is slower to read, so read it less often.
			st.due = now.Add(max(wait, time.Since(now)*3))
		}
		s.mu.Unlock()
	}
}

// tailPattern matches the cursor's position and the Kitty keyboard flags, which
// come after the screen's contents.
var tailPattern = regexp.MustCompile(`\x1b\[(\d+);(\d+)H(?:\x1b\[=(\d+);1u)?$`)

// draw brings a stand-in's picture up to date. A rough one has half the resolution.
// The caller holds mu.
func (s *Stands) draw(st *Stand, rough bool) error {
	ws, err := unix.IoctlGetWinsize(int(st.tty.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		return err
	}
	pane := sizeOf(ws)
	real := s.block(st.id)
	text, size, err := readScreen(s.rex, real, args{"extra_cursor": true, "extra_kitty_keyboard": true})
	if err != nil || size.Columns < 1 || size.Rows < 1 {
		return err
	}
	var m struct {
		Screen string
		Modes  []struct {
			Number    int
			Ansi, Set bool
		}
	}
	if err := s.rex.Term(real, "modes", args{}, &m); err != nil {
		return err
	}
	set := map[int]bool{}
	for _, mode := range m.Modes {
		if !mode.Ansi && mode.Set {
			set[mode.Number] = true
		}
	}
	cur, flags := Cursor{Shown: set[25], Focused: st.focused}, "0"
	if t := tailPattern.FindStringSubmatch(text); t != nil {
		row, _ := strconv.Atoi(t[1])
		col, _ := strconv.Atoi(t[2])
		cur.Row, cur.Col = row-1, col-1
		if t[3] != "" {
			flags = t[3]
		}
		text = strings.TrimSuffix(text, t[0])
	}
	st.alt, st.appKeys, st.wantsFocus = m.Screen == "alternate", set[1], set[1004]
	st.mouse, st.sgr = set[1000] || set[1002] || set[1003], set[1006]
	st.scroll = min(st.scroll, max(0, strings.Count(text, "\r\n")+1-size.Rows))
	if st.alt {
		st.scroll = 0
	}
	if st.scroll > 0 {
		cur.Shown = false
	}

	var out bytes.Buffer
	// The app encodes keys, pastes and the mouse to suit the modes of the pane they
	// are typed in, so those have to match the modes of the terminal they go to.
	var modes strings.Builder
	for _, n := range []int{1, 66, 1002, 1003, 2004} {
		fmt.Fprintf(&modes, "\x1b[?%d%s", n, map[bool]string{true: "h", false: "l"}[set[n]])
	}
	if !set[1002] && !set[1003] {
		modes.WriteString("\x1b[?1000h") // always, for the wheel
	}
	fmt.Fprintf(&modes, "\x1b[?1006h\x1b[=%s;1u", flags)
	if modes.String() != st.modes {
		st.modes = modes.String()
		out.WriteString(st.modes)
	}

	drawn := fmt.Sprint(st.id, real, st.turns, st.scroll, cur, pane, size, text)
	if drawn != st.drawn || st.rough && !rough {
		th := &themes[st.id/9]
		if pane != st.pane {
			out.WriteString(th.osc() + "\x1b[0m\x1b[2J")
		}
		st.pane, st.screen = pane, size
		w, h := pane.Columns*pane.CellW, pane.Rows*pane.CellH
		along, across := w, h
		if st.turns%2 == 1 {
			along, across = h, w
		}
		st.cellW, st.cellH = max(3, along/size.Columns), max(6, across/size.Rows)
		cellW, cellH := st.cellW, st.cellH
		if rough {
			w, h, cellW, cellH = w/2, h/2, max(3, cellW/2), max(6, cellH/2)
		}
		g, err := s.glyphsFor(cellW, cellH)
		if err != nil {
			return err
		}
		l := g.Draw(parseScreen(text, size.Columns, size.Rows, st.scroll, th), size.Columns, size.Rows, cur, th)
		out.WriteString("\x1b[?2026h" + th.osc())
		putImage(&out, l.turned(w, h, st.turns, th.Bg).pix, w, h, 0, 0, pane.Columns, pane.Rows, 3-st.image, st.image)
		st.image = 3 - st.image
		out.WriteString("\x1b[?2026l")
		st.drawn, st.rough = drawn, rough
	}
	_, err = st.tty.Write(out.Bytes())
	return err
}

func (s *Stands) glyphsFor(w, h int) (*Glyphs, error) {
	key := [2]int{w, h}
	if g := s.glyphs[key]; g != nil {
		return g, nil
	}
	if len(s.glyphs) > 16 { // sizes from before the window was resized
		clear(s.glyphs)
	}
	g, err := NewGlyphs(w, h)
	if err == nil {
		s.glyphs[key] = g
	}
	return g, err
}

// reportPattern matches what a stand-in's terminal sends about the focus and the
// mouse. Everything else it sends is typing.
var reportPattern = regexp.MustCompile(`\x1b\[([IO])|\x1b\[<(\d+);(\d+);(\d+)([Mm])`)

// read passes on what is typed in a stand-in until its pane closes.
func (s *Stands) read(st *Stand) {
	buf := make([]byte, 64<<10)
	var rest []byte
	for {
		n, err := st.tty.Read(buf)
		if err != nil || n == 0 {
			return
		}
		in := append(rest, buf[:n]...)
		rest = nil
		// Keep back a character that was cut off at the end.
		for i := 1; i <= min(3, len(in)); i++ {
			if c := in[len(in)-i:]; utf8.RuneStart(c[0]) {
				if !utf8.FullRune(c) {
					rest = slices.Clone(c)
					in = in[:len(in)-i]
				}
				break
			}
		}
		s.mu.Lock()
		if st.id >= 0 {
			if data := s.translate(st, string(in)); data != "" {
				s.rex.Term(s.block(st.id), "write", args{"data": data}, nil)
			}
			st.typed, st.due = time.Now(), time.Time{}
		}
		s.mu.Unlock()
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
}

// translate turns input to a stand-in into input to the sticker's terminal.
func (s *Stands) translate(st *Stand, in string) string {
	var out strings.Builder
	typed := func(text string) {
		if text != "" {
			st.scroll = 0
			out.WriteString(text)
		}
	}
	at := 0
	for _, m := range reportPattern.FindAllStringSubmatchIndex(in, -1) {
		typed(in[at:m[0]])
		at = m[1]
		if m[2] >= 0 {
			st.focused = in[m[2]] == 'I'
			if st.wantsFocus {
				out.WriteString(in[m[0]:m[1]])
			}
			continue
		}
		button, _ := strconv.Atoi(in[m[4]:m[5]])
		x, _ := strconv.Atoi(in[m[6]:m[7]])
		y, _ := strconv.Atoi(in[m[8]:m[9]])
		out.WriteString(st.mouseInput(button, x-1, y-1, in[m[10]:m[11]]))
	}
	typed(in[at:])
	return out.String()
}

// mouseInput converts a mouse report at a cell of the pane.
func (st *Stand) mouseInput(button, col, row int, final string) string {
	if st.mouse {
		if !st.sgr {
			return "" // an old format, which can't be told from typing
		}
		c, r := st.cellAt(col, row)
		return fmt.Sprintf("\x1b[<%d;%d;%d%s", button, c+1, r+1, final)
	}
	up := button&^28 == 64 // ignoring the modifier keys
	if !up && button&^28 != 65 {
		return ""
	}
	if st.alt { // as terminals do for full-screen programs
		key := map[bool]string{true: "A", false: "B"}[up]
		if st.appKeys {
			return strings.Repeat("\x1bO"+key, 3)
		}
		return strings.Repeat("\x1b["+key, 3)
	}
	if up {
		st.scroll += 3
	} else {
		st.scroll = max(0, st.scroll-3)
	}
	return ""
}

// cellAt returns the cell of the sticker's terminal that is drawn at a cell of the
// pane.
func (st *Stand) cellAt(col, row int) (int, int) {
	p := st.pane
	x, y := unturn(col*p.CellW+p.CellW/2, row*p.CellH+p.CellH/2, p.Columns*p.CellW, p.Rows*p.CellH, st.turns)
	return min(max(x/max(st.cellW, 1), 0), st.screen.Columns-1), min(max(y/max(st.cellH, 1), 0), st.screen.Rows-1)
}
