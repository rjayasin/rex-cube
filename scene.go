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
	"sync/atomic"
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
	swing    struct {  // a move of the view that pose.Swing is partway through
		Swing
		started  time.Time
		duration time.Duration
		fresh    bool
	}
	rate string // how the last motion went, for the i key

	wake  chan struct{}
	image int    // the Kitty image ID now showing the 3D cube: 1 or 2
	net   int    // the one showing the net: 3 or 4
	drawn Size   // the panel's size when it was last drawn
	flat  string // what the net showed when it was last drawn

	still   Canvas // the cube at rest
	showing bool   // whether the image now showing is still
	frame   buffers
	out     *bytes.Buffer
	fresh   bool // pose.Move hasn't been drawn yet

	flatCols int // the net's width

	netAt struct{ col, pitch int } // the net's first column, and a face's width in pixels
}

// footer is how many rows are below the 3D cube, for the text and the net.
func (s Size) footer() int { return min(max(s.Rows/5, 5), 9) }

func NewScene(size Size) *Scene {
	return &Scene{
		pose: Pose{Cube: NewCube(), Camera: defaultCamera}, camera: defaultCamera, size: size,
		solved: true, wake: make(chan struct{}, 1), image: 1, net: 3,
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
	s.update(func() { s.pose.Move, s.pose.Progress, s.started, s.duration, s.fresh = &m, 0, time.Now(), d, true })
}

func (s *Scene) Settle(c Cube) {
	s.update(func() { s.pose.Move, s.pose.Cube, s.solved = nil, c, c.Solved() })
}

// Orbit turns the view by a number of pixels, as dragged.
func (s *Scene) Orbit(dx, dy int) {
	s.update(func() {
		c := &s.camera
		c.Yaw += float64(dx) * 0.008
		c.Pitch = min(max(c.Pitch+float64(dy)*0.008, -1.5), 1.5)
	})
}

// cell returns the size of a character, in pixels.
func (s *Scene) cell() (w, h int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return max(s.size.CellW, 1), max(s.size.CellH, 1)
}

// viewport is the cube's area, in cells.
func (s Size) viewport() (cols, rows int) {
	return max(1, s.Columns), max(1, s.Rows-s.footer())
}

// Rate says how smoothly the last motion was drawn.
func (s *Scene) Rate() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rate
}

// Pick returns the sticker at a pixel, or -1, and the side of the cube there.
func (s *Scene) Pick(x, y int) (id int, side Vec) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cols, rows := s.size.viewport()
	return s.pose.Pick(float64(x)+0.5, float64(y)+0.5, cols*s.size.CellW, rows*s.size.CellH)
}

// FaceAt returns the face at a pixel, on the 3D cube or the unfolded one, or -1.
// Like the number keys, it names a face by its center.
func (s *Scene) FaceAt(x, y int) int {
	s.mu.Lock()
	size, net := s.size, s.netAt
	s.mu.Unlock()
	if top := (size.Rows - size.footer()) * size.CellH; y >= top {
		x, y := x-net.col*size.CellW, y-top
		for face, at := range netPlace {
			if net.pitch > 0 && x >= 0 && at == [2]int{x / net.pitch, y / net.pitch} {
				return face
			}
		}
		return -1
	}
	_, side := s.Pick(x, y) // the lines between the stickers count too
	s.mu.Lock()
	defer s.mu.Unlock()
	for face := range 6 {
		if s.pose.Cube[face*9+4].Normal == side {
			return face
		}
	}
	return -1
}

// Visible reports which stickers can be seen now, and whether the cube is moving.
func (s *Scene) Visible() (ids [54]bool, hidden, moving bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, q := range s.pose.quads() {
		if q.id >= 0 {
			ids[q.id] = true
		}
	}
	return ids, s.hidden, time.Since(s.moved) < restDelay
}

// Moving reports whether the cube or the view is moving.
func (s *Scene) Moving() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pose.Move != nil || s.pose.Swing.Angle != 0 || time.Since(s.moved) < restDelay/2
}

// ResetView goes back to the starting view, at speed seconds for a quarter turn.
func (s *Scene) ResetView(speed float64) {
	s.update(func() { s.swingFrom(s.pose.view(), speed) })
}

// Present shows the cube held another way, as c, in the starting view. Turned is how
// it was turned to get there. The view and the cube go there together in one turn, the
// shortest there is from what is on the screen now. Present returns how long that
// takes, and which way the front moves, if it does.
func (s *Scene) Present(c Cube, turned mat3, speed float64) (d time.Duration, flow Vec) {
	s.update(func() {
		// Hold the cube the new way at once, and look at it from where it seems not
		// to have turned yet.
		from := s.pose.view().mul(turned.transpose())
		s.pose.Cube, s.pose.Move = c, nil
		s.swingFrom(from, speed)
		d = s.swing.duration
		// The angle shrinks to nothing, so the motion is the other way about the axis.
		dx, dy := -s.swing.Axis[1]*s.swing.Angle, s.swing.Axis[0]*s.swing.Angle
		switch {
		case max(math.Abs(dx), math.Abs(dy)) < 0.01:
		case math.Abs(dx) > math.Abs(dy):
			flow[0] = int(math.Copysign(1, dx))
		default:
			flow[1] = int(math.Copysign(1, dy))
		}
	})
	return d, flow
}

// swingFrom starts to move the view from a rotation to the starting view.
func (s *Scene) swingFrom(from mat3, speed float64) {
	s.camera, s.pose.Camera = defaultCamera, defaultCamera
	s.swing.Swing = from.mul(defaultCamera.matrix().transpose()).swing()
	s.pose.Swing = s.swing.Swing
	quarters := math.Abs(s.swing.Angle) / (math.Pi / 2)
	s.swing.started, s.swing.fresh = time.Now(), true
	s.swing.duration = time.Duration(speed * (0.7 + 0.5*quarters) * float64(time.Second))
}

// ease returns how far a motion has gone, from 0 to 1, with a gentle start and end.
func ease(since, duration time.Duration) float64 {
	t := min(max(float64(since)/float64(max(duration, 1)), 0), 1)
	return t * t * (3 - 2*t)
}

// step moves everything on by dt and reports whether anything is still moving.
func (s *Scene) step(now time.Time, dt time.Duration) bool {
	moving := false
	// Frames are drawn ahead of time, so the first one of a motion is for some time after
	// it began. Start from there, rather than skipping a part.
	if from := now.Add(-dt); s.fresh && from.After(s.started) {
		s.duration -= from.Sub(s.started) // but a move still ends when the panes are done
		s.started = from
	}
	if from := now.Add(-dt); s.swing.fresh && from.After(s.swing.started) {
		s.swing.started = from
	}
	s.fresh, s.swing.fresh = false, false
	if s.pose.Move != nil {
		s.pose.Progress = ease(now.Sub(s.started), s.duration)
		moving = true
	}
	if s.pose.Swing.Angle != 0 {
		s.pose.Swing.Angle = s.swing.Angle * (1 - ease(now.Sub(s.swing.started), s.swing.duration))
		moving = true
	}
	// Reports of the mouse don't keep time with the frames, so follow it smoothly.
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
	lead      = 2 * frameTime          // how long before a frame is shown to start drawing it
	restDelay = 120 * time.Millisecond // how long after a motion to sharpen the view

	// The image's shorter side, in pixels. In motion it is what this machine can draw
	// in time. It stays the same from start to end, because text shimmers when it
	// changes.
	restDetail      = 1400.0
	minMotionDetail = 360.0
	maxMotionDetail = 900.0
	maxTurnDetail   = 680.0 // a turn is too quick to see more, and smaller frames get there in time
)

// pace chooses how detailed a motion is.
type pace struct {
	detail float64
	frames int
	took   time.Duration // by all the frames of this motion together
	late   int           // frames in a row that weren't ready in time
}

func (p *pace) frame(took time.Duration) {
	p.frames++
	p.took += took
	if took < frameTime {
		p.late = 0
	} else if p.late++; p.late == 4 { // too slow to wait for the end
		p.detail = max(p.detail*0.8, minMotionDetail)
		p.frames, p.took, p.late = 0, 0, 0
	}
}

// rest picks the detail for the next motion, from how long this one's frames took:
// enough to fill most of the time, with some to spare.
func (p *pace) rest() {
	if p.frames >= 10 {
		mean := p.took / time.Duration(p.frames)
		ideal := p.detail * math.Sqrt(float64(frameTime)*0.6/float64(mean)) // it takes time by area
		p.detail = min(max(ideal, p.detail*0.7, minMotionDetail), p.detail*1.4, maxMotionDetail)
	}
	p.frames, p.took, p.late = 0, 0, 0
}

// picture is a frame, ready to be shown.
type picture struct {
	out *bytes.Buffer
	at  time.Time
}

func (s *Scene) Run() {
	pace := pace{detail: 720}
	var first time.Time // when the current motion began
	frames := 0
	turning := false // whether that is a turn, and not a drag

	// Frames are shown at even intervals, and each is drawn as things will be when it is
	// shown. Drawing starts early enough that a slow frame can take the time of two.
	ready, empty := make(chan picture, 1), make(chan *bytes.Buffer, 3)
	for range cap(empty) {
		empty <- new(bytes.Buffer)
	}
	go func() {
		for p := range ready {
			time.Sleep(time.Until(p.at))
			os.Stdout.Write(p.out.Bytes())
			empty <- p.out
		}
	}()

	for range s.wake {
		show := time.Now().Add(lead)
		for {
			began := time.Now()
			s.mu.Lock()
			moving := s.step(show, frameTime)
			pose, size, hidden := s.pose, s.size, s.hidden
			resting := show.Sub(s.moved) > restDelay
			if resting && frames > 0 {
				s.rate = fmt.Sprintf("%.0f frames a second at %.0f pixels", float64(frames)/s.moved.Sub(first).Seconds(), pace.detail)
				frames = 0
				pace.rest()
			}
			s.mu.Unlock()

			if frames == 0 {
				turning = pose.Move != nil || pose.Swing.Angle != 0
			}
			limit, at := pace.detail, show
			if turning {
				limit = min(limit, maxTurnDetail)
			}
			if resting {
				limit, at = restDetail, time.Time{}
			}
			if !hidden {
				s.out = <-empty
				s.draw(&pose, size, limit, resting)
				if !resting { // at the full detail it would have taken longer, by area
					pace.frame(time.Duration(float64(time.Since(began)) * pace.detail * pace.detail / limit / limit))
				}
				ready <- picture{s.out, at}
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
				first = show
			}
			frames++
			if show = show.Add(frameTime); time.Until(show) < frameTime/2 {
				show = time.Now().Add(lead) // late, so don't rush the next ones to catch up
			}
			time.Sleep(time.Until(show.Add(-lead)))
		}
	}
}

// deflaters are kept, as each needs about a megabyte.
var deflaters = sync.Pool{New: func() any {
	w, _ := flate.NewWriter(nil, flate.BestSpeed)
	return w
}}

// deflate compresses an image as zlib, in parts on every core. Each part ends on a byte
// boundary, so together they are one valid stream.
func deflate(pix []byte) []byte {
	n := runtime.NumCPU() * 2
	parts := make([]bytes.Buffer, n)
	var sum uint32
	parallel(n+1, func(i int) {
		if i == 0 { // first, as it takes longest
			sum = adler32.Checksum(pix)
			return
		}
		i--
		w := deflaters.Get().(*flate.Writer)
		defer deflaters.Put(w)
		w.Reset(&parts[i])
		w.Write(pix[len(pix)*i/n : len(pix)*(i+1)/n])
		if i < n-1 {
			w.Flush()
		} else {
			w.Close()
		}
	})
	out := []byte{0x78, 0x01}
	for i := range parts {
		out = append(out, parts[i].Bytes()...)
	}
	return binary.BigEndian.AppendUint32(out, sum)
}

// putImage writes an image of w by h pixels, RGB or RGBA, that fills cols by rows
// cells with its top left at a cell, with the Kitty graphics protocol. It then
// deletes the image whose ID is last.
func putImage(out *bytes.Buffer, pix []byte, w, h, col, row, cols, rows, id, last int) {
	data := base64.StdEncoding.EncodeToString(deflate(pix))
	head := fmt.Sprintf("a=T,f=%d,o=z,s=%d,v=%d,i=%d,p=1,c=%d,r=%d,C=1,q=2,", len(pix)/(w*h)*8, w, h, id, cols, rows)
	fmt.Fprintf(out, "\x1b[%d;%dH", row+1, col+1)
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
}

// draw puts in s.out what shows p, with the image's shorter side at most limit pixels. If p is resting,
// only what has changed is drawn.
func (s *Scene) draw(p *Pose, size Size, limit float64, resting bool) {
	cols, rows := size.viewport()
	w, h := cols*size.CellW, rows*size.CellH
	if m := float64(min(w, h)); m > limit {
		w, h = int(float64(w)*limit/m), int(float64(h)*limit/m)
	}
	var pix []uint8
	if resting = resting && p.Move == nil; !resting {
		pix = s.frame.render(p, w, h)
	} else if s.still.Draw(p, w, h) || !s.showing || size != s.drawn {
		pix = s.still.pix
	}

	out := s.out
	out.Reset()
	out.WriteString("\x1b[?2026h") // show the whole frame at once
	if size != s.drawn {
		// The text below the cube moves with the panel's bottom edge, and the cube's
		// background is transparent, so erase what was drawn at the old size.
		out.WriteString("\x1b[0m\x1b[2J")
		s.drawn, s.flat = size, ""
	}
	if pix != nil {
		putImage(out, pix, w, h, 0, 0, cols, rows, 3-s.image, s.image)
		s.image, s.showing = 3-s.image, resting
	}
	s.drawText(out, size, s.drawNet(out, &p.Cube, size))
	out.WriteString("\x1b[?2026l")
}

const hintColumns = 64 // what the hints need

// drawNet draws the unfolded cube to the right of the text, if it has changed, and
// returns how many columns that leaves for the text.
func (s *Scene) drawNet(out *bytes.Buffer, c *Cube, size Size) int {
	rows := size.footer()
	pix, w, err := []uint8(nil), 0, error(nil)
	if key := fmt.Sprint(*c); key != s.flat {
		pix, w, err = drawNet(*c, rows*size.CellH)
		if err != nil {
			return size.Columns
		}
		s.flat, s.flatCols = key, (w+size.CellW-1)/size.CellW
	}
	col := min(hintColumns, max(0, size.Columns-s.flatCols))
	if pix != nil {
		s.mu.Lock()
		s.netAt.col, s.netAt.pitch = col, w/4
		s.mu.Unlock()
	}
	if pix != nil {
		// Fill whole cells, so that the squares stay square.
		full := make([]uint8, s.flatCols*size.CellW*rows*size.CellH*4)
		for y := range len(pix) / (w * 4) {
			copy(full[y*s.flatCols*size.CellW*4:], pix[y*w*4:(y+1)*w*4])
		}
		putImage(out, full, s.flatCols*size.CellW, rows*size.CellH, col, size.Rows-rows, s.flatCols, rows, 7-s.net, s.net)
		s.net = 7 - s.net
	}
	return max(0, col-2)
}

func (s *Scene) drawText(out *bytes.Buffer, size Size, columns int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	status := "solved"
	if !s.solved {
		status = fmt.Sprintf("%d moves", len(strings.Fields(s.history)))
	}
	if s.history != "" {
		status += "  " + s.history
	}
	if len(status) > columns { // keep the latest moves
		status = "…" + status[len(status)-max(columns-1, 0):]
	}
	message := ""
	if time.Now().Before(s.expires) {
		message = s.message
	}
	lines := [5]string{
		status,
		"r l u d f b turn · shift reverses · arrows turn the whole cube",
		"/ type moves · ⌫ undo · o upright · space zoom · drag to look",
		"1–6 or double-click a face · ? scramble · = solve · q quit",
		message,
	}
	first := size.Rows - size.footer() + (size.footer()-len(lines))/2
	for i, l := range lines {
		if r := []rune(l); len(r) > columns {
			l = string(r[:columns])
		}
		look := "2" // dim
		if i == 0 || i == 4 {
			look = "1"
		}
		// Clear only as far as the net.
		fmt.Fprintf(out, "\x1b[%d;1H\x1b[0m%s\x1b[%d;1H\x1b[%sm%s\x1b[0m", first+i+1, strings.Repeat(" ", columns), first+i+1, look, l)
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

const (
	tailBytes = 128 << 10

	// How often terminals are read. One in view whose screen keeps changing is read at
	// liveRate, and slows down to idleRate when nothing happens in it.
	liveRate   = 65 * time.Millisecond
	idleRate   = 120 * time.Millisecond
	motionRate = 200 * time.Millisecond // for all, so that the cube turns smoothly
	hiddenRate = 3 * time.Second
	sizeRate   = time.Second // the app changes sizes, but seldom
)

// feed is what is known about a sticker's terminal.
type feed struct {
	block string
	due   time.Time
	pause time.Duration // until the next time it is read
	size  Size
	sized time.Time // when its size was read
	seen  string    // its contents
}

// Feed keeps the stickers' textures showing what their terminals show. Rex doesn't
// tell when a screen changes, so they have to be read again and again.
func (s *Scene) Feed(rex *Rex, blocks func(id int) string) {
	// Each core draws text with its own glyphs, as they can't be shared. Text is drawn
	// larger than it usually appears on the cube, and scaled down.
	glyphs := make(chan *Glyphs, max(1, runtime.NumCPU()/2))
	for range cap(glyphs) {
		g, err := NewGlyphs(8, 16)
		if err != nil {
			s.Say("can't draw text on the cube: " + err.Error())
			return
		}
		glyphs <- g
	}
	var feeds [54]feed
	for {
		start := time.Now()
		visible, hidden, moving := s.Visible()
		pause := liveRate
		if moving {
			pause = motionRate
		}
		var wg sync.WaitGroup
		var changed atomic.Bool
		for id := 0; id < 54 && !hidden; id++ {
			f, now := &feeds[id], time.Now()
			if soon := now.Add(idleRate); visible[id] && f.due.After(soon) {
				f.due = soon // it has just come into view
			}
			block := blocks(id)
			if block == "" || now.Before(f.due) {
				continue
			}
			if block != f.block {
				*f = feed{block: block}
			}
			text, err := f.read(rex, now)
			// A long scrollback is slower to read, so read it less often.
			cost := time.Since(now)
			if err != nil || f.size.Columns < 1 || f.size.Rows < 1 || text == f.seen {
				f.pause = min(f.pause+liveRate/2, idleRate)
			} else {
				f.pause, f.seen = liveRate, text
				size := f.size
				wg.Go(func() {
					g := <-glyphs
					defer func() { glyphs <- g }()
					size.Columns, size.Rows = min(size.Columns, 200), min(size.Rows, 100)
					th := &themes[id/9]
					tex := newTexture(g.Draw(parseScreen(text, size.Columns, size.Rows, 0, th), size.Columns, size.Rows, Cursor{}, th))
					s.mu.Lock()
					s.pose.Textures[id] = tex
					s.mu.Unlock()
					changed.Store(true)
				})
			}
			f.due = start.Add(max(f.pause, cost*25))
			if !visible[id] {
				f.due = now.Add(hiddenRate)
			}
		}
		wg.Wait()
		// Sending the picture takes far longer than reading a screen, so do it once for
		// all that changed.
		if changed.Load() {
			s.update(func() {})
		}
		time.Sleep(max(time.Until(start.Add(pause)), pause/4))
	}
}

// read returns a terminal's contents, and brings its size up to date now and then.
func (f *feed) read(rex *Rex, now time.Time) (string, error) {
	if now.Sub(f.sized) > sizeRate {
		size, err := rex.Size(f.block)
		if err != nil {
			return "", err
		}
		if size != f.size {
			f.seen = "" // draw it again, even if the text is the same
		}
		f.size, f.sized = size, now
	}
	return readText(rex, f.block, args{})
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
	text, err := readText(rex, block, extra)
	return text, size, err
}

// readText returns the end of a terminal's contents without its size.
func readText(rex *Rex, block string, extra args) (string, error) {
	var r struct {
		Content string
		ID      int
		Total   int
	}
	extra["format"], extra["max_bytes"] = "vt", tailBytes
	err := rex.Term(block, "format", extra, &r)
	if err != nil || r.ID == 0 {
		return r.Content, err
	}
	var tail struct{ Data string }
	err = rex.Term(block, "blob_read", args{"id": r.ID, "offset": max(0, r.Total-tailBytes), "max_bytes": 2 * tailBytes}, &tail)
	_, text, _ := strings.Cut(tail.Data, "\n") // drop the partial first line
	return text, err
}
