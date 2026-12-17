package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// input reads keys and the mouse while the panel has the focus.
func (p *Panel) input() {
	buf := make([]byte, 4096)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil {
			return
		}
		for in := string(buf[:n]); in != ""; {
			if !strings.HasPrefix(in, "\x1b[") {
				p.key(in[0])
				in = in[1:]
				continue
			}
			end := strings.IndexFunc(in[2:], func(r rune) bool { return r >= 0x40 && r <= 0x7e })
			if end < 0 {
				break
			}
			body, final := in[2:2+end], in[2+end]
			in = in[3+end:]
			if strings.HasPrefix(body, "<") {
				var b, x, y int
				if _, err := fmt.Sscanf(body, "<%d;%d;%d", &b, &x, &y); err == nil {
					p.mouse(b, x-1, y-1, final == 'M')
				}
				continue
			}
			// Arrows turn the whole cube the way they point.
			if m := map[byte]string{'A': "x", 'B': "x'", 'C': "y'", 'D': "y"}[final]; m != "" {
				p.do("move", m)
			}
		}
	}
}

func (p *Panel) do(cmd, arg string) {
	if _, err := p.command(cmd, arg); err != nil {
		p.scene.Say(err.Error())
	}
}

func (p *Panel) key(c byte) {
	if p.prompt != nil {
		switch {
		case c == '\r':
			moves := string(p.prompt[1:])
			p.prompt = nil
			p.scene.Say("")
			if strings.TrimSpace(moves) != "" {
				p.do("move", moves)
			}
			return
		case c == 0x1b || c == 3:
			p.prompt = nil
			p.scene.Say("")
			return
		case c == 0x7f && len(p.prompt) > 1:
			p.prompt = p.prompt[:len(p.prompt)-1]
		case c >= ' ' && c < 0x7f:
			p.prompt = append(p.prompt, c)
		}
		p.scene.Say(string(p.prompt) + "▏")
		return
	}
	switch c {
	case '/':
		p.prompt = []byte("/")
		p.scene.Say("/▏")
	case 0x7f:
		p.do("undo", "")
	case ' ':
		p.do("view", "")
	case '?':
		p.do("scramble", "")
	case '=':
		p.do("solve", "")
	case '0':
		p.scene.update(func() { p.scene.pose.Camera = defaultCamera })
	case 'o':
		p.scene.update(func() { p.scene.pose.Upright = !p.scene.pose.Upright })
	case 'q', 3:
		p.askQuit()
	default:
		// A letter turns that layer, and shift reverses it.
		name := strings.ToUpper(string(c))
		if strings.Contains("XYZ", name) {
			name = strings.ToLower(name)
		}
		if strings.Contains("RLUDFBMESxyz", name) {
			if c >= 'A' && c <= 'Z' {
				name += "'"
			}
			p.do("move", name)
		}
	}
}

// askQuit quits, but asks for a second press if programs would be ended.
func (p *Panel) askQuit() {
	if time.Since(p.quitting) < 5*time.Second {
		p.do("quit!", "")
		return
	}
	if _, err := p.command("quit", ""); errors.Is(err, errBusy) {
		p.quitting = time.Now()
		p.scene.Say(err.Error() + " — press q again to end them")
	}
}

// mouse turns the view when dragged. A click on a front sticker focuses its
// pane, and a click on another face brings that face to the front.
func (p *Panel) mouse(button, x, y int, press bool) {
	d := &p.drag
	switch {
	case button == 0 && press:
		d.on, d.moved, d.x, d.y = true, false, x, y
	case button == 32 && d.on:
		p.scene.Orbit(x-d.x, y-d.y)
		d.moved, d.x, d.y = true, x, y
	case button == 0 && !press && d.on:
		d.on = false
		if d.moved {
			return
		}
		id, s := p.scene.Pick(x, y)
		if id < 0 {
			return
		}
		if s.Normal == axisF {
			p.board.jobs <- func() { p.board.focus(p.board.block(id)) }
			return
		}
		p.do("move", map[Vec]string{axisR: "y", axisR.Neg(): "y'", axisU: "x'", axisU.Neg(): "x", axisF.Neg(): "y2"}[s.Normal])
	}
}
