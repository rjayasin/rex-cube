package main

import (
	_ "embed"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// State is everything needed to put Rex back. It is kept on disk, so that
// `rexcube stop` can clean up even after a crash.
type State struct {
	Rex     string // the rex binary
	Server  string // REX_SERVER
	Session string
	Home    string   // the tab rexcube was started from
	Window  string   // the cube's tab
	Panel   string   // the block rexcube runs in
	PID     int      // and its process
	Blocks  []string // every sticker's terminal
	Stands  []string // the stand-in panes; see stand.go
}

func stateDir() string {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		dir = filepath.Join(os.Getenv("HOME"), ".local", "state")
	}
	return filepath.Join(dir, "rexcube")
}

func statePath() string { return filepath.Join(stateDir(), "state.json") }

func (s *State) Save() error {
	b, _ := json.MarshalIndent(s, "", "  ")
	return os.WriteFile(statePath(), b, 0o600)
}

func LoadState() (*State, error) {
	b, err := os.ReadFile(statePath())
	if err != nil {
		return nil, err
	}
	s := &State{}
	return s, json.Unmarshal(b, s)
}

// Running reports whether the panel that saved this state is still going.
func (s *State) Running() bool {
	out, err := exec.Command("ps", "-o", "command=", "-p", strconv.Itoa(s.PID)).Output()
	return err == nil && strings.Contains(string(out), "rexcube panel")
}

// Restore closes the terminals and then the tab. Closing the tab ends the panel,
// so it comes last.
func (s *State) Restore() error {
	defer os.Remove(statePath())
	os.Setenv("REX_SERVER", s.Server)
	rex, err := Dial(s.Rex, s.Session)
	if err != nil {
		return nil // no session, so no panes are left to close
	}
	defer rex.Close()
	if v, err := rex.View(); err == nil && v.Active == s.Window && v.Window(s.Home) != nil {
		rex.Call("session.focus_window", args{"window_id": s.Home}, nil)
	}
	for _, b := range append(s.Blocks, s.Stands...) {
		if b != "" {
			rex.Call("block.close", args{"block_id": b}, nil) // it may be gone already
		}
	}
	rex.Call("session.close_window", args{"window_id": s.Window}, nil)
	return nil
}
