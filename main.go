// Command rexcube turns a Rex tab into a Rubik's cube of terminals.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const usage = `usage: cube [command]

  start       open the cube in a new tab (the default)
  demo        open it with programs running in 31 of the terminals
  stop [-f]   close it (-f: even if programs are running in it)

Everything else is done with keys in the cube's 3D panel.
`

func main() {
	cmd, rest := "start", os.Args[1:]
	if len(rest) > 0 {
		cmd, rest = rest[0], rest[1:]
	}
	var err error
	switch cmd {
	case "start":
		err = start()
	case "demo":
		err = demo()
	case "show": // what demo runs in the terminals
		err = show(rest)
	case "panel": // what start runs in the new tab
		err = panel(rest)
	case "stand": // what a pane with a turned sticker runs
		err = standMain()
	case "guard": // what panel runs to clean up after itself
		err = guard(rest)
	case "stop":
		err = stop(len(rest) > 0 && rest[0] == "-f")
	default:
		fmt.Print(usage)
		if cmd != "help" && cmd != "-h" && cmd != "--help" {
			os.Exit(2)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func start() error {
	if old, err := LoadState(); err == nil && old.Running() {
		return errors.New("the cube is already open; close it with ./cube stop")
	}
	if err := finishRestore(); err != nil {
		return err
	}
	rex, err := exec.LookPath("rex")
	if err != nil {
		return err
	}
	out, err := exec.Command(rex, "whoami", "--json").Output()
	if err != nil {
		return fmt.Errorf("can't reach Rex: %w", err)
	}
	var who struct {
		Endpoint  string
		SessionID string `json:"session_id"`
		WindowID  string `json:"window_id"`
	}
	if err := json.Unmarshal(out, &who); err != nil {
		return err
	}
	if who.SessionID == "" {
		return errors.New("run this inside a Rex terminal")
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	cwd, _ := os.Getwd()
	if err := os.MkdirAll(stateDir(), 0o700); err != nil {
		return err
	}
	b, err := exec.Command(rex, "window", "new", "Cube", "-s", who.SessionID, "-c", cwd, "--shell=none",
		"--env", "PATH", "--env", "REXCUBE_SPEED", "--env", "XDG_STATE_HOME="+filepath.Dir(stateDir()),
		"--", self, "panel", rex, who.Endpoint, who.SessionID, who.WindowID, cwd).CombinedOutput()
	if err != nil {
		return fmt.Errorf("opening a tab: %s", b)
	}
	for range 50 {
		time.Sleep(100 * time.Millisecond)
		if st, err := LoadState(); err == nil && st.Running() {
			fmt.Println("The cube is in a new tab. In its 3D panel, press r, u, f… to turn it, or q to quit.")
			return nil
		}
	}
	return errors.New("the cube didn't start; see its tab for the reason")
}

func stop(force bool) error {
	st, err := LoadState()
	if os.IsNotExist(err) {
		return errors.New("the cube isn't open")
	} else if err != nil {
		return err
	}
	if st.Running() {
		if !force {
			os.Setenv("REX_SERVER", st.Server)
			rex, err := Dial(st.Rex, st.Session)
			if err != nil {
				return err
			}
			busy := busyPrograms(rex, st.Blocks)
			rex.Close()
			if len(busy) > 0 {
				return fmt.Errorf("still running: %s (use ./cube stop -f to end them)", strings.Join(busy, ", "))
			}
		}
		if err := syscall.Kill(st.PID, syscall.SIGTERM); err != nil {
			return err
		}
	}
	return finishRestore()
}

// finishRestore waits for the last cube's guard to restore Rex, and does it here
// if there is no guard any more.
func finishRestore() error {
	for range 60 {
		if _, err := os.Stat(statePath()); os.IsNotExist(err) {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	s, err := LoadState()
	if err != nil {
		return err
	}
	return s.Restore()
}

// Panel is the running program: the side panel of the cube's tab.
type Panel struct {
	board    *Board
	scene    *Scene
	quit     chan os.Signal
	quitting time.Time // when q was pressed while programs were running
	pixels   bool      // whether the mouse is reported in pixels, not characters
	prompt   []byte    // the moves being typed after /, or nil
	drag     struct {
		on, moved bool
		x, y      int
		clicked   time.Time // the last click, to notice a double click
		face      int       // and the face it was on
	}
}

func panel(a []string) error {
	if len(a) != 5 {
		return errors.New("rexcube panel is started by rexcube start")
	}
	st := &State{Rex: a[0], Server: a[1], Session: a[2], Home: a[3], Panel: os.Getenv("REX_BLOCK"), Blocks: make([]string, 54), PID: os.Getpid()}
	os.Setenv("REX_SERVER", st.Server)
	quit := make(chan os.Signal, 4)
	signal.Notify(quit, syscall.SIGHUP, syscall.SIGTERM, syscall.SIGINT)

	rex, err := Dial(st.Rex, st.Session)
	if err != nil {
		return err
	}
	feed, err := Dial(st.Rex, st.Session)
	if err != nil {
		return err
	}
	v, err := rex.View()
	if err != nil {
		return err
	}
	for _, w := range v.Windows {
		if _, ok := w.Tiled()[st.Panel]; ok {
			st.Window = w.ID
		}
	}
	if st.Window == "" {
		return errors.New("can't find this pane's tab")
	}
	if err := st.Save(); err != nil {
		return err
	}
	if err := startGuard(); err != nil {
		return err
	}

	fd := int(os.Stdin.Fd())
	restore, err := rawMode(fd)
	if err != nil {
		return err
	}
	// The alternate screen, no cursor, no wrapping, and mouse drags, in pixels if the
	// terminal can. The last sequence asks whether it does.
	os.Stdout.WriteString("\x1b[?1049h\x1b[?25l\x1b[?7l\x1b[?1002h\x1b[?1006h\x1b[?1016h\x1b]2;Cube\x1b\\\x1b[?1016$p")
	defer func() {
		os.Stdout.WriteString("\x1b_Ga=d,d=A,q=2\x1b\\\x1b[?1016l\x1b[?1006l\x1b[?1002l\x1b[?7h\x1b[?25h\x1b[?1049l")
		restore()
	}()

	size := terminalSize()
	scene := NewScene(size)
	board := &Board{rex: rex, state: st, view: scene, cwd: a[4], speed: 0.45, jobs: make(chan func(), 10000), cube: NewCube()}
	if s, err := strconv.ParseFloat(os.Getenv("REXCUBE_SPEED"), 64); err == nil && s > 0 {
		board.speed /= s
	}
	typing, err := Dial(st.Rex, st.Session)
	if err != nil {
		return err
	}
	board.stands = NewStands(typing, board.block, scene.Moving)
	p := &Panel{board: board, scene: scene, quit: quit}

	board.jobs <- func() { board.Start(size) }
	go board.Run()
	go scene.Run()
	go scene.Feed(feed, board.block)
	go board.stands.Run()
	go p.input()
	rex.Events(func(e Event) {
		switch e.Type {
		case "block_closed":
			go board.Closed(e.Payload.BlockID)
		case "window_closed":
			if e.Payload.WindowID == st.Window {
				quit <- syscall.SIGHUP
			}
		case "active_window_changed":
			hidden := e.Payload.WindowID != st.Window
			scene.update(func() { scene.hidden = hidden })
			board.stands.Hide(hidden)
		}
	})
	go p.watchSize()

	<-p.quit
	board.Close()
	return nil
}

// startGuard starts a process that restores Rex once this one has ended, however
// that happens: the guard waits for the pipe between them to close. Rex may end
// this process without notice, when its tab is closed, so it can't do it itself.
func startGuard() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	guardPipe = w
	cmd := exec.Command(self, "guard", strconv.Itoa(os.Getpid()))
	cmd.Stdin = r
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = cmd.Start()
	r.Close()
	return err
}

var guardPipe *os.File // never closed, except by the process ending

func guard(a []string) error {
	signal.Ignore(syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM)
	io.Copy(io.Discard, os.Stdin)
	s, err := LoadState()
	if err != nil || len(a) != 1 || a[0] != strconv.Itoa(s.PID) {
		return err
	}
	return s.Restore()
}

func (p *Panel) watchSize() {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGWINCH)
	var settled *time.Timer
	for range ch {
		p.scene.update(func() { p.scene.size = terminalSize() })
		if settled != nil {
			settled.Stop()
		}
		settled = time.AfterFunc(400*time.Millisecond, func() { p.board.jobs <- p.board.Resized })
	}
}

func rawMode(fd int) (restore func(), err error) {
	old, err := unix.IoctlGetTermios(fd, unix.TIOCGETA)
	if err != nil {
		return nil, err
	}
	raw := *old
	raw.Iflag &^= unix.BRKINT | unix.ICRNL | unix.INPCK | unix.ISTRIP | unix.IXON
	raw.Lflag &^= unix.ECHO | unix.ICANON | unix.IEXTEN | unix.ISIG
	raw.Cc[unix.VMIN], raw.Cc[unix.VTIME] = 1, 0
	return func() { unix.IoctlSetTermios(fd, unix.TIOCSETA, old) }, unix.IoctlSetTermios(fd, unix.TIOCSETA, &raw)
}
