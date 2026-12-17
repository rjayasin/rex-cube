package main

import (
	"bufio"
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"syscall"
)

//go:embed bridge.lua
var bridgeLua string

type args map[string]any

// Rex is a connection to one session, held open by a `rex do` script.
type Rex struct {
	bin, session string

	mu  sync.Mutex
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
	log bytes.Buffer // what rex do printed to stderr
}

func Dial(bin, session string) (*Rex, error) {
	r := &Rex{bin: bin, session: session}
	r.cmd = exec.Command(bin, "do", "-s", session, "-e", bridgeLua)
	// A process group of its own, so that a signal to rexcube's terminal doesn't
	// cut the connection before rexcube has cleaned up.
	r.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var err error
	if r.in, err = r.cmd.StdinPipe(); err != nil {
		return nil, err
	}
	r.cmd.Stderr = &r.log
	out, err := r.cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	r.out = bufio.NewReaderSize(out, 1<<16)
	if err := r.cmd.Start(); err != nil {
		return nil, err
	}
	var v any
	return r, r.Call("server.version", args{}, &v)
}

func (r *Rex) Close() { r.in.Close(); r.cmd.Wait() }

func (r *Rex) roundTrip(req args, result any) error {
	line, err := json.Marshal(req)
	if err != nil {
		return err
	}
	r.mu.Lock()
	_, err = r.in.Write(append(line, '\n'))
	var reply []byte
	if err == nil {
		reply, err = r.out.ReadBytes('\n')
	}
	r.mu.Unlock()
	if err != nil {
		r.cmd.Wait() // so that the log is complete
		return fmt.Errorf("lost the connection to Rex: %s", strings.TrimSpace(r.log.String()))
	}
	var v struct {
		Result json.RawMessage
		Error  string
	}
	if err := json.Unmarshal(reply, &v); err != nil {
		return fmt.Errorf("unexpected reply from rex do: %s", reply)
	}
	if v.Error != "" {
		return errors.New(v.Error)
	}
	if result != nil && v.Result != nil {
		return json.Unmarshal(v.Result, result)
	}
	return nil
}

// Call calls a server method. A session method gets this session's ID.
func (r *Rex) Call(method string, a args, result any) error {
	if strings.HasPrefix(method, "session.") || strings.HasPrefix(method, "block.") {
		a["session_id"] = r.session
	}
	return r.roundTrip(args{"method": method, "args": a}, result)
}

// Term calls a method on a terminal block.
func (r *Rex) Term(block, method string, a args, result any) error {
	return r.roundTrip(args{"block": block, "method": method, "args": a}, result)
}

type Event struct {
	Type    string
	Payload struct {
		BlockID  string `json:"block_id"`
		WindowID string `json:"window_id"`
	}
}

// Events streams the session's events to fn until Rex goes away.
func (r *Rex) Events(fn func(Event)) error {
	cmd := exec.Command(r.bin, "events", "-s", r.session, "--json")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		defer cmd.Wait()
		dec := json.NewDecoder(out)
		for {
			var e struct{ Payload struct{ Event Event } }
			if dec.Decode(&e) != nil {
				return
			}
			fn(e.Payload.Event)
		}
	}()
	return nil
}

type Size struct {
	Columns, Rows int
	CellW         int `json:"cell_width_px"`
	CellH         int `json:"cell_height_px"`
}

// near reports whether two sizes differ by no more than the rounding of panes to
// whole characters.
func (s Size) near(t Size) bool {
	return max(s.Columns-t.Columns, t.Columns-s.Columns) <= 2 && max(s.Rows-t.Rows, t.Rows-s.Rows) <= 2
}

func (r *Rex) Size(block string) (s Size, err error) {
	err = r.Term(block, "size", args{}, &s)
	return
}

type node struct {
	BlockID string `json:"block_id"`
	Rect    [4]float64
	Split   *struct {
		Ratio         float64
		Before, After node
	}
}

func (n node) walk(fn func(node)) {
	if n.Split == nil {
		fn(n)
		return
	}
	n.Split.Before.walk(fn)
	n.Split.After.walk(fn)
}

type Window struct {
	ID      string `json:"window_id"`
	Focused string `json:"focused_block_id"`
	Zoomed  string `json:"zoomed_block_id"`
	Layers  []struct {
		Kind   string
		Layout node
	}
}

// Tiled returns where each block in the window's layout is, as [x, y, w, h].
func (w *Window) Tiled() map[string][4]float64 {
	at := map[string][4]float64{}
	for _, l := range w.Layers {
		if l.Kind == "tiled" {
			l.Layout.walk(func(n node) { at[n.BlockID] = n.Rect })
		}
	}
	return at
}

// Ratios returns where each divider in the window's layout is, outer ones first.
func (w *Window) Ratios() (ratios []float64) {
	var walk func(node)
	walk = func(n node) {
		if n.Split != nil {
			ratios = append(ratios, n.Split.Ratio)
			walk(n.Split.Before)
			walk(n.Split.After)
		}
	}
	for _, l := range w.Layers {
		if l.Kind == "tiled" {
			walk(l.Layout)
		}
	}
	return ratios
}

type View struct {
	Active  string `json:"active_window_id"`
	Windows []Window
}

func (r *Rex) View() (v View, err error) {
	err = r.Call("session.view", args{}, &v)
	return
}

func (v *View) Window(id string) *Window {
	for i := range v.Windows {
		if v.Windows[i].ID == id {
			return &v.Windows[i]
		}
	}
	return nil
}
