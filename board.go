package main

import (
	"fmt"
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

	cube    Cube
	history []Move
	split   Split
	total   [2]int // the window's size in pixels when its panes were last squared

	mu      sync.Mutex // guards state.Blocks, which Feed reads
	running sync.Mutex // held while a job runs
	closing atomic.Bool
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
		"label":   fmt.Sprintf("%c%d", faceNames[id/9], id%9+1),
		"options": args{"cwd": b.cwd},
	}, &r)
	if err != nil {
		return err
	}
	b.mu.Lock()
	b.state.Blocks[id] = r.BlockID
	b.state.Save()
	b.mu.Unlock()
	b.resize(r.BlockID, size)
	// Creating a block makes this program its owner, whose size it keeps. Give that
	// up, so that the app can size it once it shows it.
	b.rex.Call("session.disown_block", args{"block_ids": []string{r.BlockID}}, nil)
	b.paint(id)
	return nil
}

// paint colors a sticker's terminal. The app replaces any theme set through the
// API with its own, so this sends the standard color sequences to the terminal,
// which win over a theme and leave the shell alone.
func (b *Board) paint(id int) {
	for range 40 {
		var p struct{ Child *struct{ Pid int } }
		if b.rex.Term(b.block(id), "process", args{}, &p) == nil && p.Child != nil {
			out, err := exec.Command("ps", "-o", "tty=", "-p", fmt.Sprint(p.Child.Pid)).Output()
			if tty := strings.TrimSpace(string(out)); err == nil && strings.HasPrefix(tty, "tty") {
				if f, err := os.OpenFile("/dev/"+tty, os.O_WRONLY, 0); err == nil {
					f.WriteString(themes[id/9].osc())
					f.Close()
					return
				}
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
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

// resize asks for a size. It takes effect unless the app has shown the block
// already, because from then on the app sizes it.
func (b *Board) resize(block string, s Size) {
	if s.Columns > 0 && s.Rows > 0 {
		b.rex.Term(block, "resize", args{"columns": s.Columns, "rows": s.Rows, "cell_width_px": s.CellW, "cell_height_px": s.CellH}, nil)
	}
}

// arrange builds the front face from scratch, beside or above the panel.
func (b *Board) arrange(split Split) error {
	b.split = split
	front := b.frontBlocks(b.cube)
	for _, t := range front {
		b.detach(t)
	}
	err := b.place(front[0], b.state.Panel, split.direction(), "before", split.Ratio)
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
			err = b.place(front[p.tile], front[p.beside], p.direction, "after", p.ratio)
		}
	}
	return err
}

func (b *Board) frontBlocks(c Cube) (blocks [9]string) {
	for i, id := range c.Front() {
		blocks[i] = b.block(id)
	}
	return blocks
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
	front := b.frontBlocks(b.cube)
	for _, block := range front[:3] {
		s, _ := b.rex.Size(block)
		w += s.Columns * s.CellW
	}
	for _, block := range []string{front[0], front[3], front[6]} {
		s, _ := b.rex.Size(block)
		h += s.Rows * s.CellH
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
	return b.rex.Call("session.resize_pane", args{
		"direction": split.direction(), "ratio": split.Ratio,
		"before_block_id": b.frontBlocks(b.cube)[8], "after_block_id": b.state.Panel,
	}, nil)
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
	front := b.frontBlocks(b.cube)
	var sizes [9]Size
	for i, block := range front {
		sizes[i], _ = b.rex.Size(block)
	}
	for id, block := range b.blocks() {
		if block == "" || slices.Contains(front[:], block) {
			continue
		}
		// Most turns bring a sticker to the same square of the front face as it has
		// on its own.
		if s, err := b.rex.Size(block); err == nil && s != sizes[id%9] {
			b.resize(block, sizes[id%9])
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
func (b *Board) Turn(m Move, left int) { b.turn(m, left, b.cube, true) }

// turn makes a move. If swap is set, it also changes the panes from the front face
// of shown, which is what they show now, to that of the turned cube.
func (b *Board) turn(m Move, left int, shown Cube, swap bool) {
	dur := b.speed
	if m.Turns == 2 {
		dur *= 1.4
	}
	if left > 2 {
		dur *= max(0.35, 1-float64(left)*0.08)
	}
	d := time.Duration(dur * float64(time.Second))
	b.cube.Apply(m)
	start := time.Now()
	b.view.Animate(m, d)
	if swap {
		if err := b.swap(shown, m, start, d); err != nil {
			b.view.Say("rearranging panes: " + err.Error())
			w, h := b.windowSize()
			if err := b.arrange(splitFor(w, h)); err != nil {
				b.view.Say("couldn't rearrange the panes: " + err.Error())
			}
		}
	}
	time.Sleep(time.Until(start.Add(d)))
	b.view.Settle(b.cube)
}

func (b *Board) swap(before Cube, m Move, start time.Time, d time.Duration) error {
	old, now := b.frontBlocks(before), b.frontBlocks(b.cube)
	if old == now {
		return nil
	}
	v, err := b.rex.View()
	if err != nil {
		return err
	}
	win := v.Window(b.state.Window)
	if win == nil {
		return fmt.Errorf("the cube's tab is gone")
	}
	tiled := win.Tiled()
	for _, t := range old {
		if _, ok := tiled[t]; !ok {
			return fmt.Errorf("a pane was moved out of the grid")
		}
	}
	// Panes that stay in front trade places, and the app glides them there.
	stays := func(t string) bool { return slices.Contains(old[:], t) }
	if !slices.ContainsFunc(now[:], func(t string) bool { return !stays(t) }) {
		at := old
		for i, want := range now {
			if at[i] == want {
				continue
			}
			j := slices.Index(at[:], want)
			if err := b.rex.Call("session.swap_blocks", args{"block_id": at[i], "other_block_id": want}, nil); err != nil {
				return err
			}
			at[i], at[j] = at[j], at[i]
		}
		return nil
	}

	// The others are replaced, a row or a column at a time in the direction of the
	// turn, and in step with it. Each new pane opens beside the one it replaces, and
	// that one leaves at once. The app then only ever sees a full-size pane. If it saw
	// a half-open one, it would size the terminal to match, and the shell would wrap
	// its prompt to fit.
	flow := m.Flow()
	for rank := range 3 {
		time.Sleep(time.Until(start.Add(d * time.Duration(5+35*rank) / 100)))
		for i, from := range old {
			to, at := now[i], 2-i/3 // rows, from the bottom
			switch flow {
			case Vec{0, -1, 0}:
				at = i / 3
			case Vec{-1, 0, 0}:
				at = 2 - i%3
			case Vec{1, 0, 0}:
				at = i % 3
			}
			if from == to || at != rank {
				continue
			}
			if s, err := b.rex.Size(from); err == nil {
				b.resize(to, s) // so that it arrives already laid out
			}
			if err := b.place(to, from, "vertical", "after", 0.5); err != nil {
				return err
			}
			if win.Focused == from && v.Active == win.ID {
				b.focus(to) // keep the focus in the same square
			}
			if err := b.detach(from); err != nil {
				return err
			}
		}
	}
	return nil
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

// ShowFace turns the whole cube to put a face in the panes. If that takes two
// turns, the panes change only during the second, and go straight to the face.
func (b *Board) ShowFace(face int) {
	b.jobs <- func() {
		ms, shown := b.cube.FaceMoves(face), b.cube
		for i, m := range ms {
			b.history = append(b.history, m)
			b.view.Record(b.history)
			b.turn(m, len(b.jobs), shown, i == len(ms)-1)
		}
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

// Solve plays the history backwards.
func (b *Board) Solve() {
	b.jobs <- func() {
		ms := Unwind(b.history)
		b.history = nil
		b.view.Record(nil)
		for i, m := range ms {
			if b.closing.Load() {
				return
			}
			b.Turn(m, len(ms)-i)
		}
	}
}

// Closed starts a new terminal for a sticker whose shell ended, because a cube
// can't have a hole in it.
func (b *Board) Closed(block string) {
	b.jobs <- func() {
		id := slices.Index(b.blocks(), block)
		if id < 0 {
			return
		}
		if v, err := b.rex.View(); err != nil || v.Window(b.state.Window) == nil {
			return // the whole tab was closed
		}
		front := b.cube.Front()
		size, _ := b.rex.Size(b.block(front[0]))
		if size.Columns == 0 {
			size, _ = b.rex.Size(b.block(front[8]))
		}
		if err := b.spawn(id, size); err != nil {
			b.view.Say("couldn't replace a terminal: " + err.Error())
			return
		}
		if i := slices.Index(front[:], id); i >= 0 {
			w, h := b.windowSize()
			b.arrange(splitFor(w, h))
			b.focus(b.block(id))
		}
	}
}

// busyPrograms lists the programs, other than idle shells, running in blocks.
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
		if strings.HasPrefix(f.Argv0, "-") || slices.Contains([]string{"login", "sh", "bash", "zsh", "fish", "nu", "ksh", "tcsh", "xonsh", "elvish", "pwsh"}, f.Name) {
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
