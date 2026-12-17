package main

import (
	"bytes"
	"compress/flate"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"hash/adler32"
	"math"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// Scene is the panel: the 3D cube, drawn with the Kitty graphics protocol, and
// a few lines of text below it. Any goroutine may change it, and Run draws it.
type Scene struct {
	mu       sync.Mutex
	pose     Pose
	started  time.Time
	duration time.Duration
	history  string
	solved   bool
	message  string
	expires  time.Time
	hidden   bool // another tab is showing
	size     Size
	camera   Camera    // where the view is headed; pose.Camera glides there
	moved    time.Time // when something last moved
	rate     string    // how the last motion went, for the i key

	wake  chan struct{}
	image int  // the Kitty image ID now showing
	drawn Size // the panel's size when it was last drawn
}

const textRows = 5

func NewScene(size Size) *Scene {
	return &Scene{
		pose: Pose{Cube: NewCube(), Camera: defaultCamera}, camera: defaultCamera, size: size,
		solved: true, wake: make(chan struct{}, 1), image: 1,
	}
}

func (s *Scene) update(fn func()) {
	s.mu.Lock()
	fn()
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Scene) Say(msg string) {
	s.update(func() { s.message, s.expires = msg, time.Now().Add(6*time.Second) })
	time.AfterFunc(6100*time.Millisecond, func() { s.update(func() {}) })
}

// Record shows the moves made so far, apart from turns of the whole cube.
func (s *Scene) Record(h []Move) { s.update(func() { s.history = formatMoves(faceTurns(h)) }) }

func (s *Scene) Animate(m Move, d time.Duration) {
	s.update(func() { s.pose.Move, s.pose.Progress, s.started, s.duration = &m, 0, time.Now(), d })
}

func (s *Scene) Settle(c Cube) {
	s.update(func() { s.pose.Move, s.pose.Cube, s.solved = nil, c, c.Solved() })
}

// Orbit turns the view by a number of cells, as dragged.
func (s *Scene) Orbit(dx, dy int) {
	s.update(func() {
		c := &s.camera
		c.Yaw += float64(dx*s.size.CellW) * 0.008
		c.Pitch = min(max(c.Pitch+float64(dy*s.size.CellH)*0.008, -1.5), 1.5)
	})
}

// viewport is the cube's area, in cells.
func (s Size) viewport() (cols, rows int) {
	return max(1, s.Columns), max(1, s.Rows-textRows)
}

// Rate says how smoothly the last motion was drawn.
func (s *Scene) Rate() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rate
}

// Pick returns the sticker under a cell, or -1.
func (s *Scene) Pick(col, row int) (id int, sticker Sticker) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cols, rows := s.size.viewport()
	id = s.pose.Pick((float64(col)+0.5)*float64(s.size.CellW), (float64(row)+0.5)*float64(s.size.CellH), cols*s.size.CellW, rows*s.size.CellH)
	if id >= 0 {
		sticker = s.pose.Cube[id]
	}
	return id, sticker
}

// Visible reports which stickers can be seen now.
func (s *Scene) Visible() (ids [54]bool, hidden bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, q := range s.pose.quads() {
		if q.id >= 0 {
			ids[q.id] = true
		}
	}
	return ids, s.hidden
}

// ResetView goes back to the starting view, by the shorter way round.
func (s *Scene) ResetView() {
	s.update(func() {
		turns := math.Round((s.camera.Yaw - defaultCamera.Yaw) / (2 * math.Pi))
		s.camera = Camera{Yaw: defaultCamera.Yaw + turns*2*math.Pi, Pitch: defaultCamera.Pitch}
	})
}

// step moves everything on by dt and reports whether anything is still moving.
func (s *Scene) step(now time.Time, dt time.Duration) bool {
	moving := false
	if s.pose.Move != nil {
		t := min(float64(now.Sub(s.started))/float64(max(s.duration, 1)), 1)
		s.pose.Progress = t * t * (3 - 2*t)
		moving = true
	}
	// The mouse is reported a whole character at a time, so follow it smoothly.
	c, to := &s.pose.Camera, s.camera
	if dy, dp := to.Yaw-c.Yaw, to.Pitch-c.Pitch; math.Abs(dy)+math.Abs(dp) > 0.002 {
		k := 1 - math.Exp(-dt.Seconds()*22)
		c.Yaw, c.Pitch = c.Yaw+dy*k, c.Pitch+dp*k
		moving = true
	} else {
		*c = to
	}
	if moving {
		s.moved = now
	}
	return moving
}

const (
	frameTime = time.Second / 60
	restDelay = 120 * time.Millisecond // how long after a motion to sharpen the view

	// The image's shorter side, in pixels. In motion it varies, to use the time
	// there is for a frame on this machine without running over it.
	restDetail      = 1400.0
	minMotionDetail = 360.0
	maxMotionDetail = 900.0
)

func (s *Scene) Run() {
	detail := 640.0
	var first time.Time // when the current motion began
	frames := 0
	for range s.wake {
		next, last := time.Now(), time.Now().Add(-frameTime)
		for {
			now := time.Now()
			s.mu.Lock()
			moving := s.step(now, now.Sub(last))
			pose, size, hidden := s.pose, s.size, s.hidden
			resting := now.Sub(s.moved) > restDelay
			if resting && frames > 0 {
				s.rate = fmt.Sprintf("%.0f frames a second at %.0f pixels", float64(frames)/s.moved.Sub(first).Seconds(), detail)
				frames = 0
			}
			s.mu.Unlock()
			last = now

			limit := detail
			if resting {
				limit = restDetail
			}
			if !hidden {
				s.draw(&pose, size, limit)
			}
			if !moving {
				if !resting { // another turn may follow at once, so sharpen later
					time.AfterFunc(restDelay, func() { s.update(func() {}) })
				} else {
					time.Sleep(15 * time.Millisecond) // gather changes that come together
				}
				break
			}
			if frames == 0 {
				first = now
			}
			frames++
			switch took := time.Since(now); {
			case took > frameTime*85/100:
				detail = max(detail*0.93, minMotionDetail)
			case took < frameTime*60/100:
				detail = min(detail*1.02, maxMotionDetail)
			}
			if next = next.Add(frameTime); time.Now().After(next) {
				next = time.Now() // late, so don't rush the next ones to catch up
			}
			time.Sleep(time.Until(next))
		}
	}
}

// deflate compresses an image as zlib, with a share of it for each core. Each
// share ends on a byte boundary, so together they are one valid stream.
func deflate(pix []byte) []byte {
	n := runtime.NumCPU()
	parts := make([]bytes.Buffer, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			w, _ := flate.NewWriter(&parts[i], flate.BestSpeed)
			w.Write(pix[len(pix)*i/n : len(pix)*(i+1)/n])
			if i < n-1 {
				w.Flush()
			} else {
				w.Close()
			}
		})
	}
	out := []byte{0x78, 0x01}
	sum := adler32.Checksum(pix)
	wg.Wait()
	for i := range parts {
		out = append(out, parts[i].Bytes()...)
	}
	return binary.BigEndian.AppendUint32(out, sum)
}

// putImage writes an image of w by h pixels, RGB or RGBA, that fills cols by rows
// cells from the top left, with the Kitty graphics protocol. It replaces the image
// whose ID is last, and returns its own.
func putImage(out *bytes.Buffer, pix []byte, w, h, cols, rows, last int) int {
	data := base64.StdEncoding.EncodeToString(deflate(pix))
	next := 3 - last
	head := fmt.Sprintf("a=T,f=%d,o=z,s=%d,v=%d,i=%d,p=1,c=%d,r=%d,C=1,q=2,", len(pix)/(w*h)*8, w, h, next, cols, rows)
	out.WriteString("\x1b[H")
	for data != "" {
		n := min(4096, len(data))
		more := 0
		if n < len(data) {
			more = 1
		}
		fmt.Fprintf(out, "\x1b_G%sm=%d;%s\x1b\\", head, more, data[:n])
		data, head = data[n:], "q=2,"
	}
	fmt.Fprintf(out, "\x1b_Ga=d,d=I,i=%d,q=2\x1b\\", last)
	return next
}

// draw shows p, with the image's shorter side at most limit pixels.
func (s *Scene) draw(p *Pose, size Size, limit float64) {
	cols, rows := size.viewport()
	w, h := cols*size.CellW, rows*size.CellH
	if m := float64(min(w, h)); m > limit {
		w, h = int(float64(w)*limit/m), int(float64(h)*limit/m)
	}
	pix := p.Render(w, h)

	var out bytes.Buffer
	out.WriteString("\x1b[?2026h") // show the whole frame at once
	if size != s.drawn {
		// The text below the cube moves with the panel's bottom edge, and the cube's
		// background is transparent, so erase what was drawn at the old size.
		out.WriteString("\x1b[0m\x1b[2J")
		s.drawn = size
	}
	s.image = putImage(&out, pix, w, h, cols, rows, s.image)
	s.drawText(&out, size)
	out.WriteString("\x1b[?2026l")
	os.Stdout.Write(out.Bytes())
}

func (s *Scene) drawText(out *bytes.Buffer, size Size) {
	s.mu.Lock()
	defer s.mu.Unlock()
	status := "solved"
	if !s.solved {
		status = fmt.Sprintf("%d moves", len(strings.Fields(s.history)))
	}
	if s.history != "" {
		status += "  " + s.history
	}
	if len(status) > size.Columns { // keep the latest moves
		status = "…" + status[len(status)-size.Columns+1:]
	}
	show := "show a face "
	for i, t := range themes {
		show += fmt.Sprintf("\x1b[0;38;2;%d;%d;%d;48;2;%d;%d;%dm %d ", t.Fg[0], t.Fg[1], t.Fg[2], t.Bg[0], t.Bg[1], t.Bg[2], i+1)
	}
	hints := [4]string{
		show,
		"r l u d f b turn · shift reverses · arrows turn the whole cube",
		"/ type moves · ⌫ undo · space full view · drag to look around",
		"q quit · ? scramble · = solve · o upright text · 0 reset view",
	}
	if s.message != "" && time.Now().Before(s.expires) {
		hints[0] = "\x1b[0;1m" + s.message
	}
	lines := append([]string{"\x1b[0;1m" + status}, hints[:]...)
	for i, l := range lines {
		// Wrapping is off, so a narrow panel cuts lines short. The most useful keys
		// come first.
		fmt.Fprintf(out, "\x1b[%d;1H\x1b[0;2m\x1b[K%s\x1b[0m", size.Rows-textRows+1+i, l)
	}
}

func terminalSize() Size {
	ws, err := unix.IoctlGetWinsize(int(os.Stdout.Fd()), unix.TIOCGWINSZ)
	if err != nil || ws.Col == 0 {
		return Size{80, 24, 8, 16}
	}
	return sizeOf(ws)
}

func sizeOf(ws *unix.Winsize) Size {
	s := Size{Columns: int(ws.Col), Rows: int(ws.Row), CellW: 8, CellH: 16}
	if ws.Xpixel > 0 && ws.Ypixel > 0 {
		s.CellW, s.CellH = int(ws.Xpixel/ws.Col), int(ws.Ypixel/ws.Row)
	}
	return s
}

const tailBytes = 128 << 10

// Feed keeps the stickers' textures showing what their terminals show. Those in
// view are read several times a second and the rest every few seconds.
func (s *Scene) Feed(rex *Rex, blocks func(id int) string) {
	// Text is drawn larger than it usually appears on the cube, and scaled down.
	glyphs, err := NewGlyphs(8, 16)
	if err != nil {
		s.Say("can't draw text on the cube: " + err.Error())
		return
	}
	var due [54]time.Time
	var seen [54]string
	for {
		visible, hidden := s.Visible()
		for id := 0; id < 54 && !hidden; id++ {
			now := time.Now()
			if soon := now.Add(250 * time.Millisecond); visible[id] && due[id].After(soon) {
				due[id] = soon
			}
			block := blocks(id)
			if block == "" || now.Before(due[id]) {
				continue
			}
			text, size, err := readScreen(rex, block, args{})
			// A long scrollback is slower to read, so read it less often.
			cost := time.Since(now)
			due[id] = now.Add(max(250*time.Millisecond, cost*25))
			if !visible[id] {
				due[id] = now.Add(3 * time.Second)
			}
			key := fmt.Sprint(size.Columns, size.Rows, block, text)
			if err != nil || size.Columns < 1 || size.Rows < 1 || key == seen[id] {
				continue
			}
			seen[id] = key
			size.Columns, size.Rows = min(size.Columns, 200), min(size.Rows, 100)
			th := &themes[id/9]
			tex := newTexture(glyphs.Draw(parseScreen(text, size.Columns, size.Rows, 0, th), size.Columns, size.Rows, Cursor{}, th))
			s.update(func() { s.pose.Textures[id] = tex })
		}
		time.Sleep(60 * time.Millisecond)
	}
}

// readScreen returns the end of a terminal's contents. This server can only
// format the whole scrollback, so a long one is read from its tail.
//
// extra holds more options of the format method.
func readScreen(rex *Rex, block string, extra args) (string, Size, error) {
	size, err := rex.Size(block)
	if err != nil {
		return "", size, err
	}
	var r struct {
		Content string
		ID      int
		Total   int
	}
	extra["format"], extra["max_bytes"] = "vt", tailBytes
	err = rex.Term(block, "format", extra, &r)
	if err != nil || r.ID == 0 {
		return r.Content, size, err
	}
	var tail struct{ Data string }
	err = rex.Term(block, "blob_read", args{"id": r.ID, "offset": max(0, r.Total-tailBytes), "max_bytes": 2 * tailBytes}, &tail)
	_, text, _ := strings.Cut(tail.Data, "\n") // drop the partial first line
	return text, size, err
}
