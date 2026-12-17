// Command rexcube turns a Rex tab into a Rubik's cube of terminals.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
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

  start           open the cube in a new tab (the default)
  move MOVES      turn it, as in: cube move "R U2 F'"
  undo            take back the last move
  scramble        make 20 random moves
  solve           undo every move
  view            switch the 3D view between the side panel and the whole tab
  square          make the panes square again
  fps             say how smoothly the last motion was drawn
  stop [-f]       close the cube and restore Rex (-f: even if programs are running)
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
	case "panel": // what start runs in the new tab
		err = panel(rest)
	case "guard": // what panel runs to clean up after itself
		err = guard(rest)
	case "send": // what keys.lua runs
		err = send(strings.Join(rest, " "))
	case "move":
		err = send("move " + strings.Join(rest, " "))
	case "undo", "scramble", "solve", "view", "square", "fps", "state":
		err = send(cmd)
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
		if errors.Is(err, errBusy) {
			os.Exit(3)
		}
		os.Exit(1)
	}
}

var (
	errBusy       = errors.New("still running")
	errNotRunning = errors.New("the cube isn't running; start it with ./cube")
)

func start() error {
	if send("ping") == nil {
		return errors.New("the cube is already running; stop it with ./cube stop")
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
		if send("ping") == nil {
			fmt.Println("The cube is in a new tab. Press ctrl+cmd+r there, then r, u, f… to turn it.\nQuit with q in the 3D panel, or ./cube stop.")
			return nil
		}
	}
	return errors.New("the cube didn't start; see its tab for the reason")
}

func stop(force bool) error {
	cmd := "quit"
	if force {
		cmd = "quit!"
	}
	err := send(cmd)
	if errors.Is(err, errBusy) {
		return fmt.Errorf("%w (use ./cube stop -f to end them)", err)
	}
	if _, e := os.Stat(statePath()); err != nil && os.IsNotExist(e) {
		return err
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

// send passes a command to the running cube and prints its answer.
func send(cmd string) error {
	c, err := net.Dial("unix", socketPath())
	if err != nil {
		return errNotRunning
	}
	defer c.Close()
	fmt.Fprintln(c, cmd)
	b, err := io.ReadAll(c)
	status, text, _ := strings.Cut(string(b), " ")
	text = strings.TrimSpace(text)
	switch {
	case err != nil:
		return err
	case status == "busy":
		return fmt.Errorf("%w: %s", errBusy, text)
	case status != "ok":
		return errors.New(text)
	case text != "":
		fmt.Println(text)
	}
	return nil
}

// Panel is the running program: the side panel of the cube's tab.
type Panel struct {
	board    *Board
	scene    *Scene
	quit     chan os.Signal
	quitting time.Time // when q was pressed while programs were running
	prompt   []byte    // the moves being typed after /, or nil
	drag     struct {
		on, moved bool
		x, y      int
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
	// The alternate screen, no cursor, no wrapping, and mouse drags.
	os.Stdout.WriteString("\x1b[?1049h\x1b[?25l\x1b[?7l\x1b[?1002h\x1b[?1006h\x1b]2;Cube\x1b\\")
	defer func() {
		os.Stdout.WriteString("\x1b_Ga=d,d=A,q=2\x1b\\\x1b[?1006l\x1b[?1002l\x1b[?7h\x1b[?25h\x1b[?1049l")
		restore()
	}()

	size := terminalSize()
	scene := NewScene(size)
	board := &Board{rex: rex, state: st, view: scene, cwd: a[4], speed: 0.45, jobs: make(chan func(), 10000), cube: NewCube()}
	if s, err := strconv.ParseFloat(os.Getenv("REXCUBE_SPEED"), 64); err == nil && s > 0 {
		board.speed /= s
	}
	p := &Panel{board: board, scene: scene, quit: quit}

	os.Remove(socketPath())
	l, err := net.Listen("unix", socketPath())
	if err != nil {
		return err
	}
	go p.serve(l)
	if self, err := os.Executable(); err != nil {
		scene.Say(err.Error())
	} else if err := st.InstallKeys(self); err != nil {
		scene.Say("no keyboard shortcuts: " + err.Error())
	}

	board.jobs <- func() { board.Start(size) }
	go board.Run()
	go scene.Run()
	go scene.Feed(feed, board.block)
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
			scene.update(func() { scene.hidden = e.Payload.WindowID != st.Window })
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

func (p *Panel) serve(l net.Listener) {
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			defer c.Close()
			line, _ := io.ReadAll(io.LimitReader(&lineReader{c: c}, 64<<10))
			cmd, arg, _ := strings.Cut(strings.TrimSpace(string(line)), " ")
			reply, err := p.command(cmd, arg)
			switch {
			case errors.Is(err, errBusy):
				fmt.Fprintln(c, "busy", strings.TrimPrefix(err.Error(), errBusy.Error()+": "))
			case err != nil:
				fmt.Fprintln(c, "error", err)
			default:
				fmt.Fprintln(c, "ok", reply)
			}
		}()
	}
}

// lineReader reads up to the first newline.
type lineReader struct {
	c    net.Conn
	done bool
}

func (r *lineReader) Read(b []byte) (int, error) {
	if r.done {
		return 0, io.EOF
	}
	n, err := r.c.Read(b)
	r.done = strings.Contains(string(b[:n]), "\n")
	return n, err
}

func (p *Panel) command(cmd, arg string) (string, error) {
	b := p.board
	switch cmd {
	case "ping":
	case "move":
		ms, err := ParseMoves(arg)
		if err != nil {
			return "", err
		}
		b.Do(ms)
	case "undo":
		b.Undo()
	case "scramble":
		b.Do(Scramble(20))
	case "solve":
		b.Solve()
	case "view":
		return "", b.ToggleView()
	case "square":
		b.jobs <- func() { b.Square() }
	case "fps":
		p.scene.mu.Lock()
		defer p.scene.mu.Unlock()
		return p.scene.rate, nil
	case "state": // for tests: the front face once every move so far is done
		done := make(chan string)
		b.jobs <- func() {
			s := ""
			for _, id := range b.cube.Front() {
				s += fmt.Sprintf("%c%d ", faceNames[id/9], id%9+1)
			}
			done <- s
		}
		return <-done, nil
	case "quit":
		if busy := b.Busy(); len(busy) > 0 {
			return "", fmt.Errorf("%w: %s", errBusy, strings.Join(busy, ", "))
		}
		fallthrough
	case "quit!":
		// Let the answer reach the caller first, because this ends the process.
		time.AfterFunc(50*time.Millisecond, func() { p.quit <- syscall.SIGTERM })
	default:
		return "", fmt.Errorf("unknown command %q", cmd)
	}
	return "", nil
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
