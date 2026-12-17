package main

import (
	"fmt"
	"os"
	"strings"
	"syscall"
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
				p.move(m)
			}
		}
	}
}

func (p *Panel) move(moves string) {
	ms, err := ParseMoves(moves)
	if err != nil {
		p.scene.Say(err.Error())
		return
	}
	p.board.Do(ms)
}

func (p *Panel) key(c byte) {
	if p.prompt != nil {
		switch {
		case c == '\r':
			moves := string(p.prompt[1:])
			p.prompt = nil
			p.scene.Say("")
			if strings.TrimSpace(moves) != "" {
				p.move(moves)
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
		p.board.Undo()
	case ' ':
		if err := p.board.ToggleView(); err != nil {
			p.scene.Say(err.Error())
		}
	case '?':
		p.board.Do(Scramble(20))
	case '=':
		p.board.Solve()
	case '1', '2', '3', '4', '5', '6':
		p.showFace(int(c - '1'))
	case '0':
		p.scene.ResetView()
	case 'o':
		upright := false
		p.scene.update(func() {
			p.scene.pose.Upright = !p.scene.pose.Upright
			upright = p.scene.pose.Upright
		})
		p.board.SetUpright(upright)
	case 'i':
		p.scene.Say(p.scene.Rate())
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
			p.move(name)
		}
	}
}

// showFace puts a face in the panes, and turns the view back to where the front of
// the cube can be seen, however it was dragged.
func (p *Panel) showFace(face int) {
	p.scene.ResetView()
	p.board.ShowFace(face)
}

// askQuit quits, but asks for a second press if programs would be ended.
func (p *Panel) askQuit() {
	if time.Since(p.quitting) > 5*time.Second {
		if busy := busyPrograms(p.board.rex, p.board.blocks()); len(busy) > 0 {
			p.quitting = time.Now()
			p.scene.Say("still running: " + strings.Join(busy, ", ") + " — press q again to end them")
			return
		}
	}
	p.quit <- syscall.SIGTERM
}

const doubleClick = 400 * time.Millisecond

// mouse turns the view when dragged. A double click on a face shows it in the panes,
// and a click on a front sticker focuses its pane.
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
		face := p.scene.FaceAt(x, y)
		if face >= 0 && face == d.face && time.Since(d.clicked) < doubleClick {
			d.clicked = time.Time{}
			p.showFace(face)
			return
		}
		d.clicked, d.face = time.Now(), face
		if id, side := p.scene.Pick(x, y); id >= 0 && side == axisF {
			p.board.FocusSticker(id)
		}
	}
}
