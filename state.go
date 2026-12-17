package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

//go:embed keys.lua
var keysLua string

const loaderMark = "-- added by rexcube, which removes it on exit"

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

	Config        string // the init.lua that loads keys.lua
	ConfigCreated bool   // whether there was no init.lua before
}

func stateDir() string {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		dir = filepath.Join(os.Getenv("HOME"), ".local", "state")
	}
	return filepath.Join(dir, "rexcube")
}

func statePath() string  { return filepath.Join(stateDir(), "state.json") }
func socketPath() string { return filepath.Join(stateDir(), "sock") }
func keysPath() string   { return filepath.Join(stateDir(), "keys.lua") }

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

func (s *State) run(arg ...string) ([]byte, error) {
	cmd := exec.Command(s.Rex, arg...)
	cmd.Env = append(os.Environ(), "REX_SERVER="+s.Server)
	out, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		err = fmt.Errorf("rex %s: %s", strings.Join(arg, " "), strings.TrimSpace(string(exit.Stderr)))
	}
	return out, err
}

// InstallKeys adds one line to the end of init.lua that loads keys.lua.
func (s *State) InstallKeys(bin string) error {
	out, err := s.run("keymap", "--json")
	if err != nil {
		return err
	}
	var k struct {
		Config struct {
			Path   string
			Exists bool
		}
	}
	if err := json.Unmarshal(out, &k); err != nil || k.Config.Path == "" {
		return fmt.Errorf("can't tell where Rex's config file is (%v)", err)
	}
	keys := strings.NewReplacer(`"@BIN@"`, strconv.Quote(bin), `"@STATE@"`, strconv.Quote(filepath.Dir(stateDir()))).Replace(keysLua)
	if err := os.WriteFile(keysPath(), []byte(keys), 0o600); err != nil {
		return err
	}
	old, err := os.ReadFile(k.Config.Path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	s.Config, s.ConfigCreated = k.Config.Path, os.IsNotExist(err)
	// Saved before the edit, so that a crash in between can't strand the line.
	if err := s.Save(); err != nil {
		return err
	}
	// pcall makes the line harmless if keys.lua is ever missing.
	if err := writeInPlace(s.Config, withLoader(string(old), keysPath())); err != nil {
		return err
	}
	_, err = s.run("config", "reload")
	return err
}

func (s *State) RemoveKeys() error {
	if s.Config == "" {
		return nil
	}
	b, err := os.ReadFile(s.Config)
	if err != nil {
		return err
	}
	text := withoutLoader(string(b))
	if s.ConfigCreated && strings.TrimSpace(text) == "" {
		err = os.Remove(s.Config)
	} else if text != string(b) {
		err = writeInPlace(s.Config, text)
	}
	os.Remove(keysPath())
	if err != nil {
		return err
	}
	_, err = s.run("config", "reload")
	return err
}

// writeInPlace writes through a symlink and keeps the file's mode, because
// init.lua is often a link into a dotfiles repository.
func writeInPlace(path, text string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(text), 0o644)
}

// withLoader appends the line, adding a newline first only if the file lacks a
// final one. The mark records that, so withoutLoader can restore it exactly.
func withLoader(text, keys string) string {
	text = withoutLoader(text)
	sep := ""
	mark := loaderMark
	if text != "" && !strings.HasSuffix(text, "\n") {
		sep, mark = "\n", mark+" (no newline before)"
	}
	return text + sep + fmt.Sprintf("pcall(dofile, %q) %s\n", keys, mark)
}

func withoutLoader(text string) string {
	var b strings.Builder
	for line := range strings.Lines(text) {
		if !strings.Contains(line, loaderMark) {
			b.WriteString(line)
			continue
		}
		if strings.Contains(line, "(no newline before)") {
			s := strings.TrimSuffix(b.String(), "\n")
			b.Reset()
			b.WriteString(s)
		}
	}
	return b.String()
}

// Restore undoes everything: the config line, then the terminals, then the tab.
// Closing the tab ends the panel, so it comes last.
func (s *State) Restore() error {
	var errs []error
	if err := s.RemoveKeys(); err != nil {
		errs = append(errs, fmt.Errorf("restoring %s: %w", s.Config, err))
	}
	os.Setenv("REX_SERVER", s.Server)
	if rex, err := Dial(s.Rex, s.Session); err == nil {
		if v, err := rex.View(); err == nil && v.Active == s.Window && v.Window(s.Home) != nil {
			rex.Call("session.focus_window", args{"window_id": s.Home}, nil)
		}
		for _, b := range s.Blocks {
			if b != "" {
				rex.Call("block.close", args{"block_id": b}, nil) // it may be gone already
			}
		}
		os.Remove(statePath())
		os.Remove(socketPath())
		rex.Call("session.close_window", args{"window_id": s.Window}, nil)
		rex.Close()
	} else {
		// No session means no panes left to close.
		os.Remove(statePath())
		os.Remove(socketPath())
	}
	return errors.Join(errs...)
}
