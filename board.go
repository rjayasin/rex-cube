package main

import (
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const shellFlavor = "com.superlogical.terminal.shell"

// Board keeps the window's 3x3 panes showing the cube's front face. Only its
// Run goroutine touches Rex's layout, so turns never overlap.
//
// The 45 stickers that aren't in front are detached blocks: they belong to no
// window and keep running.
type Board struct {
	rex   *Rex
	state *State
	view  *Scene
	cwd   string
	speed float64 // seconds per quarter turn
	jobs  chan func()

	stands  *Stands
	shown   [9]square // what is in the panes, in reading order
	sizes   [9]Size   // the panes' sizes when they last came to rest
	upright bool      // show every sticker the right way up, whatever its turn

	cube    Cube
	history []Move
	split   Split
	total   [2]int // the window's size in pixels when its panes were last squared

	holding sync.Mutex
	held    map[string]*time.Timer // terminals that just arrived, until the app gets them

	mu      sync.Mutex // guards state.Blocks, which Feed reads
	running sync.Mutex // held while a job runs
	closing atomic.Bool
}

// square is a pane of the grid.
type square struct {
	id    int    // the sticker it shows
	turns int    // how far it is turned: 0, or quarter turns clockwise
	block string // the sticker's terminal, or a stand-in if it is turned
}

func (b *Board) block(id int) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.state.Blocks[id]
}

func (b *Board) blocks() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.state.Blocks)
}

// Close stops all changes to the layout. It waits for the current job, but not
// for long, because Rex may be about to end the process.
func (b *Board) Close() {
	b.closing.Store(true)
	for range 50 {
		if b.running.TryLock() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Start opens the front face around the panel, then the hidden stickers.
func (b *Board) Start(panel Size) {
	split := splitFor(panel.Columns*panel.CellW, panel.Rows*panel.CellH)
	w, h := float64(panel.Columns)/3, float64(panel.Rows)/3
	if split.Below {
		h *= split.Ratio
	} else {
		w *= split.Ratio
	}
	tile := Size{Columns: max(10, int(w)), Rows: max(4, int(h)), CellW: panel.CellW, CellH: panel.CellH}
	for id := range 54 { // the front face is 0 to 8
		if b.closing.Load() {
			return
		}
		if err := b.spawn(id, tile); err != nil {
			b.view.Say("couldn't start a terminal: " + err.Error())
			return
		}
		if id == 8 {
			b.arrange(split)
			b.focus(b.state.Panel) // where moves are typed
		}
	}
	for range 18 { // enough for the panes that arrive and those that leave
		if b.closing.Load() {
			return
		}
		if err := b.makeStand(); err != nil {
			b.view.Say("couldn't start a stand-in pane: " + err.Error())
			break
		}
	}
	// Rex sizes the panes once it has drawn them. Pane borders and headers make
	// the first estimate slightly off.
	time.Sleep(400 * time.Millisecond)
	b.Square()
	time.Sleep(400 * time.Millisecond)
	b.fitHidden()
}

func (b *Board) spawn(id int, size Size) error {
	var r struct {
		BlockID string `json:"block_id"`
	}
	err := b.rex.Call("session.new_block", args{
		"flavor":  shellFlavor,
		"label":   stickerName(id),
		"options": args{"cwd": b.cwd},
	}, &r)
	if err != nil {
		return err
	}
	b.mu.Lock()
	b.state.Blocks[id] = r.BlockID
	b.state.Save()
	b.mu.Unlock()
	fit(b.rex, r.BlockID, size)
	// Creating a block makes this program its owner, whose size it keeps. Give that
	// up, so that the app can size it once it shows it.
	b.rex.Call("session.disown_block", args{"block_ids": []string{r.BlockID}}, nil)
	b.paint(id)
	return nil
}

func (b *Board) makeStand() error {
	return b.stands.Make(b.tile(), func(block string) {
		b.mu.Lock()
		b.state.Stands = append(b.state.Stands, block)
		b.state.Save()
		b.mu.Unlock()
	})
}

// tile is the size of a pane, at rest if possible.
func (b *Board) tile() Size {
	if s := b.sizes[4]; s.Columns > 0 {
		return s
	}
	s, _ := b.rex.Size(b.shown[4].block)
	return s
}

func stickerName(id int) string { return fmt.Sprintf("%c%d", faceNames[id/9], id%9+1) }

// paint colors a sticker's terminal. The app replaces any theme set through the
// API with its own, so this sends the standard color sequences to the terminal,
// which win over a theme and leave the shell alone.
func (b *Board) paint(id int) {
	path, err := ttyOf(b.rex, b.block(id))
	if err != nil {
		return
	}
	if f, err := os.OpenFile(path, os.O_WRONLY, 0); err == nil {
		f.WriteString(themes[id/9].osc())
		f.Close()
	}
}

// ttyOf returns the path of a terminal's tty, once its program has started.
func ttyOf(rex *Rex, block string) (string, error) {
	for range 40 {
		var p struct{ Child *struct{ Pid int } }
		if rex.Term(block, "process", args{}, &p) == nil && p.Child != nil {
			out, err := exec.Command("ps", "-o", "tty=", "-p", fmt.Sprint(p.Child.Pid)).Output()
			if tty := strings.TrimSpace(string(out)); err == nil && strings.HasPrefix(tty, "tty") {
				return "/dev/" + tty, nil
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	return "", errors.New("can't find the terminal's tty")
}

func (b *Board) place(block, beside, direction, side string, ratio float64) error {
	return b.rex.Call("session.move_block", args{
		"block_id": block, "anchor_block_id": beside,
		"direction": direction, "side": side, "ratio": ratio,
	}, nil)
}

func (b *Board) detach(block string) error {
	return b.rex.Call("session.detach_block", args{"block_id": block}, nil)
}

func (b *Board) focus(block string) {
	b.rex.Call("session.focus_block", args{"block_id": block}, nil)
}

// fit asks for a terminal size. It takes effect while this program owns the block,
// or no one does. The app owns the blocks that it has shown.
func fit(rex *Rex, block string, s Size) {
	if s.Columns > 0 && s.Rows > 0 {
		rex.Term(block, "resize", args{"columns": s.Columns, "rows": s.Rows, "cell_width_px": s.CellW, "cell_height_px": s.CellH}, nil)
	}
}

// keep takes a hidden terminal over from the app, and gives it a size. The size
// comes first, because a new owner's last request takes effect at once.
func (b *Board) keep(block string, s Size) {
	fit(b.rex, block, s)
	b.rex.Call("session.own_block", args{"block_ids": []string{block}, "mode": "take"}, nil)
}

const settleTime = 400 * time.Millisecond // for the app to lay out and animate panes

// hold gives a terminal that is arriving or leaving a size, and keeps the app from
// changing it. While one pane replaces another, both are open for a moment, and the
// app would squeeze their terminals to fit, so that shells wrapped their prompts.
func (b *Board) hold(block string, s Size) {
	b.holding.Lock()
	defer b.holding.Unlock()
	if t := b.held[block]; t != nil {
		t.Stop()
		delete(b.held, block)
	}
	b.keep(block, s)
}

// release lets the app size a terminal again, once its pane has settled.
func (b *Board) release(block string) {
	b.holding.Lock()
	defer b.holding.Unlock()
	if b.held == nil {
		b.held = map[string]*time.Timer{}
	}
	if t := b.held[block]; t != nil {
		t.Stop()
	}
	var t *time.Timer
	t = time.AfterFunc(settleTime, func() {
		b.holding.Lock()
		defer b.holding.Unlock()
		if b.held[block] == t { // it hasn't left since
			delete(b.held, block)
			b.rex.Call("session.disown_block", args{"block_ids": []string{block}}, nil)
		}
	})
	b.held[block] = t
}

// prepare gets a sticker ready for a pane of a size, and returns the square. A
// sticker that is the right way up is shown by its own terminal, unless only a picture
// of it is wanted. Others are shown by a stand-in: the one in the pane now, if there is
// one, or else a hidden one.
func (b *Board) prepare(id int, size Size, now string, picture bool) (square, error) {
	q := square{id: id, turns: b.turnsOf(id), block: b.block(id)}
	if q.turns == 0 && !picture {
		if size.Columns > 0 { // not when the cube opens, as the app knows the size first
			b.hold(q.block, size) // so that it arrives already laid out
			b.release(q.block)
		}
		return q, nil
	}
	// A picture fits a pane of about the same size, so leave the terminal alone then.
	if s, err := b.rex.Size(q.block); err == nil && s.near(size) {
		b.keep(q.block, s)
	} else {
		b.keep(q.block, size)
	}
	var err error
	q.block, err = b.stands.Show(now, id, q.turns, size)
	if errors.Is(err, errNoStand) {
		if err = b.makeStand(); err == nil {
			q.block, err = b.stands.Show(now, id, q.turns, size)
		}
	}
	if err == nil && size.Columns > 0 && q.block != now {
		b.hold(q.block, size)
		b.release(q.block)
	}
	return q, err
}

// turnsOf returns how many quarter turns clockwise a front sticker is turned.
func (b *Board) turnsOf(id int) int {
	if b.upright {
		return 0
	}
	return b.cube.FrontTurns(id)
}

// arrange builds the grid from scratch, beside or above the panel.
func (b *Board) arrange(split Split) error {
	b.split = split
	size := b.tile()
	var want [9]square
	for i, id := range b.cube.Front() {
		q, err := b.prepare(id, size, "", false)
		if err != nil { // better the wrong way up than not at all
			q = square{id: id, block: b.block(id)}
		}
		want[i] = q
	}
	for _, q := range append(b.shown[:], want[:]...) {
		if q.block != "" {
			b.detach(q.block)
		}
	}
	b.shown = want
	err := b.place(want[0].block, b.state.Panel, split.direction(), "before", split.Ratio)
	for _, p := range []struct {
		tile, beside int
		direction    string
		ratio        float64
	}{
		{1, 0, "horizontal", 1. / 3}, {2, 1, "horizontal", 1. / 2},
		{3, 0, "vertical", 1. / 3}, {6, 3, "vertical", 1. / 2},
		{4, 1, "vertical", 1. / 3}, {7, 4, "vertical", 1. / 2},
		{5, 2, "vertical", 1. / 3}, {8, 5, "vertical", 1. / 2},
	} {
		if err == nil {
			err = b.place(want[p.tile].block, want[p.beside].block, p.direction, "after", p.ratio)
		}
	}
	b.keepStands()
	if err == nil {
		err = b.settle()
	}
	return err
}

// settle puts the dividers of a new grid where they belong, until they stay there.
// The app's Autobalance setting moves them shortly after each pane opens.
func (b *Board) settle() error {
	dividers := [9]struct { // in the order that they are in the layout
		before, after int // the squares on either side
		direction     string
		ratio         float64
	}{
		{8, -1, b.split.direction(), b.split.Ratio}, // the panel's
		{0, 1, "horizontal", 1. / 3}, {0, 3, "vertical", 1. / 3}, {3, 6, "vertical", 1. / 2},
		{1, 2, "horizontal", 1. / 2}, {1, 4, "vertical", 1. / 3}, {4, 7, "vertical", 1. / 2},
		{2, 5, "vertical", 1. / 3}, {5, 8, "vertical", 1. / 2},
	}
	start := time.Now()
	for moved := start; time.Since(moved) < 250*time.Millisecond && time.Since(start) < 2*time.Second; time.Sleep(20 * time.Millisecond) {
		v, err := b.rex.View()
		if err != nil {
			return err
		}
		win := v.Window(b.state.Window)
		if win == nil {
			return fmt.Errorf("the cube's tab is gone")
		}
		at := win.Ratios()
		if len(at) != len(dividers) {
			return nil // a pane was added or closed, so this isn't the grid any more
		}
		for i, d := range dividers {
			if math.Abs(at[i]-d.ratio) < 0.001 {
				continue
			}
			after := b.state.Panel
			if d.after >= 0 {
				after = b.shown[d.after].block
			}
			if err := b.divide(b.shown[d.before].block, after, d.direction, d.ratio); err != nil {
				return err
			}
			moved = time.Now()
		}
	}
	return nil
}

// divide moves the divider between two panes.
func (b *Board) divide(before, after, direction string, ratio float64) error {
	return b.rex.Call("session.resize_pane", args{
		"before_block_id": before, "after_block_id": after, "direction": direction, "ratio": ratio,
	}, nil)
}

func (b *Board) keepStands() {
	var blocks []string
	for _, q := range b.shown {
		blocks = append(blocks, q.block)
	}
	b.stands.Keep(blocks)
}

// Split is how the window is divided between the panes and the panel.
type Split struct {
	Below bool    // the panel is below the panes, not to their right
	Ratio float64 // the panes' share of the window
}

func (s Split) direction() string {
	if s.Below {
		return "vertical"
	}
	return "horizontal"
}

// splitFor makes the 3x3 grid as square as it can be in a window of this size,
// leaving the panel enough room to be useful.
func splitFor(w, h int) Split {
	if w <= 0 || h <= 0 {
		return Split{Ratio: 0.6}
	}
	short, long := float64(min(w, h)), float64(max(w, h))
	return Split{Below: h > w, Ratio: min(max(short/long, 0.35), 0.72)}
}

// windowSize adds up the panes' sizes in pixels.
func (b *Board) windowSize() (w, h int) {
	for i := range 3 {
		row, _ := b.rex.Size(b.shown[i].block)
		col, _ := b.rex.Size(b.shown[i*3].block)
		w += row.Columns * row.CellW
		h += col.Rows * col.CellH
	}
	s, _ := b.rex.Size(b.state.Panel)
	if b.split.Below {
		return w, h + s.Rows*s.CellH
	}
	return w + s.Columns*s.CellW, h
}

// Square makes the panes square, moving the panel if the window's shape calls
// for it.
func (b *Board) Square() error {
	w, h := b.windowSize()
	b.total = [2]int{w, h}
	split := splitFor(w, h)
	if split.Below != b.split.Below {
		return b.arrange(split)
	}
	b.split = split
	// Any pane beside the panel's border will do: the last one always is.
	return b.divide(b.shown[8].block, b.state.Panel, split.direction(), split.Ratio)
}

// Resized squares the panes again if the whole window changed size, but leaves
// them alone if only a border was dragged.
func (b *Board) Resized() {
	if v, err := b.rex.View(); err != nil || v.Window(b.state.Window) == nil || v.Window(b.state.Window).Zoomed != "" {
		return
	}
	w, h := b.windowSize()
	changed := func(a, b int) bool { return max(a-b, b-a)*100 > 4*b }
	if b.total[0] > 0 && (changed(w, b.total[0]) || changed(h, b.total[1])) {
		b.Square()
		time.Sleep(400 * time.Millisecond)
	}
	b.fitHidden()
}

// fitHidden gives the hidden terminals the size of the panes that they are likely
// to take the place of, so that their shells redraw now, out of sight, and not as
// they arrive.
func (b *Board) fitHidden() {
	at := map[int]int{} // the square where each sticker in front is
	for i, q := range b.shown {
		b.sizes[i], _ = b.rex.Size(q.block)
		at[q.id] = i
	}
	for id, block := range b.blocks() {
		i, front := at[id]
		if block == "" || front && b.shown[i].block == block {
			continue // the app sizes the ones it shows
		}
		if !front {
			// Most turns bring a sticker to the same square of the front face as it has
			// on its own.
			i = id % 9
		}
		if s, err := b.rex.Size(block); err == nil && s != b.sizes[i] && !(front && s.near(b.sizes[i])) {
			b.keep(block, b.sizes[i])
		}
	}
}

func (b *Board) ToggleView() error {
	v, err := b.rex.View()
	if err != nil {
		return err
	}
	w := v.Window(b.state.Window)
	if w == nil {
		return fmt.Errorf("the cube's tab is gone")
	}
	zoom := w.Zoomed != b.state.Panel
	err = b.rex.Call("session.zoom_block", args{"block_id": b.state.Panel, "zoom": zoom}, nil)
	if zoom && v.Active == b.state.Window {
		b.focus(b.state.Panel)
	}
	return err
}

// Turn makes one move: it animates the 3D cube, and meanwhile changes the panes.
// It hurries if there are many moves left to make.
func (b *Board) Turn(m Move, left int) {
	dur := b.pace(left)
	if m.Turns == 2 {
		dur *= 1.4
	}
	d := time.Duration(dur * float64(time.Second))
	b.cube.Apply(m)
	start := time.Now()
	b.view.Animate(m, d)
	b.follow(m.Flow(), start, d)
	b.view.Settle(b.cube)
}

// pace returns how many seconds a quarter turn takes with some moves left to make.
func (b *Board) pace(left int) float64 {
	if left > 2 {
		return b.speed * max(0.35, 1-float64(left)*0.08)
	}
	return b.speed
}

// follow changes the panes in step with a motion of the 3D cube that takes a time d,
// and waits for that to end.
func (b *Board) follow(flow Vec, start time.Time, d time.Duration) {
	if err := b.swap(flow, start, d); err != nil {
		b.view.Say("rearranging panes: " + err.Error())
		if err := b.arrange(b.split); err != nil {
			b.view.Say("couldn't rearrange the panes: " + err.Error())
		}
	}
	time.Sleep(time.Until(start.Add(d)))
}

// swap changes the panes to show the front face as it is now, over a time d.
func (b *Board) swap(flow Vec, start time.Time, d time.Duration) error {
	v, err := b.rex.View()
	if err != nil {
		return err
	}
	win := v.Window(b.state.Window)
	if win == nil {
		return fmt.Errorf("the cube's tab is gone")
	}
	tiled := win.Tiled()
	for _, q := range b.shown {
		if _, ok := tiled[q.block]; !ok {
			return fmt.Errorf("a pane was moved out of the grid")
		}
	}
	front := b.cube.Front()
	defer b.keepStands()

	// replace shows a sticker in pane i. The new pane opens beside the one it
	// replaces, and that one leaves at once. The app then only ever sees a full-size
	// pane. If it saw a half-open one, it would size the terminal to match, and the
	// shell would wrap its prompt to fit.
	//
	// It has to open to the side. The app's Autobalance setting evens out the splits
	// in line with a new one. The panes of a column are above each other, so a pane
	// that opened below would have the whole column resized to fit four.
	focused := win.Focused
	replace := func(i, id int, picture bool) error {
		old := b.shown[i]
		size := b.sizes[i] // not its size now, because the app may still be animating it
		if size.Columns == 0 {
			size, _ = b.rex.Size(old.block)
		}
		q, err := b.prepare(id, size, old.block, picture)
		if err != nil {
			return err
		}
		if q.block != old.block {
			b.hold(old.block, size)
			if err := b.place(q.block, old.block, "horizontal", "after", 0.5); err != nil {
				return err
			}
			if focused == old.block && v.Active == win.ID { // keep the focus in this square
				b.focus(q.block)
				focused = q.block
			}
			if err := b.detach(old.block); err != nil {
				return err
			}
		}
		b.shown[i] = q
		return nil
	}

	stays := true
	for _, id := range front {
		stays = stays && slices.ContainsFunc(b.shown[:], func(q square) bool { return q.id == id })
	}
	if stays {
		// The same stickers, spun around. The app would slide a pane that it has been
		// showing to another square, but not one that has only just arrived. So that
		// they all act alike, no pane goes from one square to another. Stand-ins stay
		// and show another sticker. Terminals that are the right way up before and after
		// leave the grid for a while, with a picture in their new squares.
		was := b.shown
		var pictures []int // the squares
		for i, id := range front {
			if was[i].id == id && was[i].turns == b.turnsOf(id) {
				continue
			}
			elsewhere := slices.ContainsFunc(was[:], func(q square) bool { return q.block == b.block(id) }) && was[i].id != id
			picture := elsewhere && b.turnsOf(id) == 0
			if picture {
				pictures = append(pictures, i)
			}
			if err := replace(i, id, picture); err != nil {
				return err
			}
		}
		if len(pictures) > 0 {
			time.Sleep(time.Until(start.Add(max(d, 200*time.Millisecond))))
		}
		for _, i := range pictures {
			if err := replace(i, front[i], false); err != nil {
				return err
			}
		}
		return nil
	}

	// New stickers arrive a row or a column at a time, in the direction of the turn
	// and in step with it.
	for rank := range 3 {
		time.Sleep(time.Until(start.Add(d * time.Duration(5+35*rank) / 100)))
		for i, id := range front {
			at := 2 - i/3 // rows, from the bottom
			switch flow {
			case Vec{0, -1, 0}:
				at = i / 3
			case Vec{-1, 0, 0}:
				at = 2 - i%3
			case Vec{1, 0, 0}:
				at = i % 3
			}
			if at == rank && b.shown[i].id != id {
				if err := replace(i, id, false); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// SetUpright shows every sticker the right way up, or turned as it is on the cube.
func (b *Board) SetUpright(upright bool) {
	b.jobs <- func() {
		b.upright = upright
		if err := b.swap(Vec{}, time.Now(), 0); err != nil {
			b.view.Say("rearranging panes: " + err.Error())
		}
	}
}

func (b *Board) Do(ms []Move) {
	for _, m := range ms {
		b.jobs <- func() {
			b.history = append(b.history, m)
			b.view.Record(b.history)
			b.Turn(m, len(b.jobs))
		}
	}
}

// ShowFace turns the whole cube to put a face in the panes, and the view back to the
// front, however it was dragged.
func (b *Board) ShowFace(face int) {
	b.jobs <- func() {
		ms := b.cube.FaceMoves(face)
		b.history = append(b.history, ms...)
		b.view.Record(b.history)
		b.present(ms)
	}
}

// present makes turns of the whole cube, if any, and turns the view back to the front.
// They are seen as one motion.
func (b *Board) present(ms []Move) {
	turned := identity
	for _, m := range ms {
		b.cube.Apply(m)
		turned = m.matrix(1).mul(turned)
	}
	start := time.Now()
	d, flow := b.view.Present(b.cube, turned, b.pace(len(b.jobs)))
	if len(ms) > 0 {
		b.follow(flow, start, d)
	}
}

func (b *Board) Undo() {
	b.jobs <- func() {
		n := len(b.history)
		if n == 0 {
			b.view.Say("nothing to undo")
			return
		}
		m := b.history[n-1]
		b.history = b.history[:n-1]
		b.view.Record(b.history)
		b.Turn(m.Inverse(), len(b.jobs))
	}
}

// Solve plays the history backwards, which ends with the green face in front as it was
// at the start. The view turns back to it too.
func (b *Board) Solve() {
	b.jobs <- func() {
		ms := Unwind(b.history)
		b.history = nil
		b.view.Record(nil)
		last := len(ms) // where the whole-cube turns at the end start
		for last > 0 && len(ms[last-1].Layers) == 3 {
			last--
		}
		for i, m := range ms[:last] {
			if b.closing.Load() {
				return
			}
			b.Turn(m, len(ms)-i)
		}
		b.present(ms[last:])
	}
}

// Closed starts a new terminal for a sticker whose shell ended, because a cube
// can't have a hole in it.
func (b *Board) Closed(block string) {
	b.jobs <- func() {
		if v, err := b.rex.View(); err != nil || v.Window(b.state.Window) == nil {
			return // the whole tab was closed
		}
		at := slices.IndexFunc(b.shown[:], func(q square) bool { return q.block == block })
		if id := slices.Index(b.blocks(), block); id >= 0 {
			if err := b.spawn(id, b.tile()); err != nil {
				b.view.Say("couldn't replace a terminal: " + err.Error())
				return
			}
		} else if b.stands.Drop(block) {
			if err := b.makeStand(); err != nil {
				b.view.Say("couldn't replace a pane: " + err.Error())
			}
		}
		if at >= 0 {
			b.arrange(b.split) // the window can't be measured while a pane is missing
			b.focus(b.shown[at].block)
		}
	}
}

// busyPrograms lists the programs, other than idle shells and the demo's
// animations, running in blocks.
func busyPrograms(rex *Rex, blocks []string) (programs []string) {
	for _, block := range blocks {
		var p struct {
			Foreground *struct {
				Name  string
				Argv0 string
			}
		}
		if block == "" || rex.Term(block, "process", args{}, &p) != nil || p.Foreground == nil {
			continue
		}
		f := p.Foreground
		if strings.HasPrefix(f.Argv0, "-") || slices.Contains([]string{"login", "sh", "bash", "zsh", "fish", "nu", "ksh", "tcsh", "xonsh", "elvish", "pwsh", "rexcube"}, f.Name) {
			continue
		}
		programs = append(programs, f.Name)
	}
	return programs
}

func (b *Board) Run() {
	for job := range b.jobs {
		b.running.Lock()
		if !b.closing.Load() {
			job()
		}
		b.running.Unlock()
	}
}
