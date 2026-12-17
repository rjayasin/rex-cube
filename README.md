# rexcube

rexcube turns a [Rex](https://www.superlogical.com/rex/docs) tab into a Rubik's cube of
54 terminals. The nine on the front face are tiled 3x3. The others keep running in the
background until a turn brings them to the front. A panel beside the grid, or below it in
a tall window, shows the whole cube in 3D with each terminal's live contents.

![The cube's layers turn while the panes beside it change to match. Then it shows other faces, and solves itself.](docs/demo.webp)

    ./cube          # open the cube in a new tab (needs Go, to build)
    ./cube stop     # close it (-f: even if programs are running in it)
    ./demo          # open it with programs running in 31 of the terminals

## Keys

Type these in the 3D panel, which has the focus when the cube opens:

| Key | Action |
| --- | --- |
| `r` `l` `u` `d` `f` `b` | Turn a face. Shift reverses the turn. |
| `m` `e` `s` | Turn a middle layer. |
| `1` to `6` | Show a face in the grid. The numbers are on the unfolded cube beside the hints. |
| arrows, or `x` `y` `z` | Turn the whole cube. |
| `/` | Type a sequence, such as `R U2 F'`. Here, `r` and `Rw` are wide turns. |
| backspace | Undo. |
| `?` and `=` | Scramble with 15 random turns, and solve. |
| space | Make the panel fill the tab, or put it back. |
| `o` | Show every sticker the right way up. Press it again to turn stickers with the cube. |
| `0` | Reset the 3D view. |
| `i` | Show the frame rate of the last motion. |
| `q` | Quit. |

With the mouse:

- Drag to turn the 3D view.
- Double-click a face, on the 3D cube or the unfolded one, to show it in the grid. This
  also resets the view.

In the grid's panes, every key goes to the terminal.

`REXCUBE_SPEED=2 ./cube` makes turns twice as fast.

rexcube doesn't change your Rex settings. Quitting closes the tab and ends the programs
running in it. `q` asks first if any terminal is running more than a shell or a demo
animation. Closing the tab doesn't ask.

The demo runs `htop`, `cmatrix`, `asciiquarium`, `vim`, `less`, `git log -p`, some one-off
commands and some small animations. They are listed in [`demo.go`](demo.go). `q` stops all
of them except `vim`. `htop`, `cmatrix`, `asciiquarium` and `cowsay` need to be installed,
for example with Homebrew.

## How it works

### Overview

![./cube opens a tab running the panel. Moves typed or clicked there go to the Board, which turns the 3D Scene and changes the panes in Rex. Stand-ins show turned stickers. The Scene reads the terminals' screens. A turn of a side changes three panes, and showing another face changes all nine. The Guard closes everything at the end.](docs/how-it-works.svg)

The grid and the hidden terminals are shown as they are after `R` on a solved cube.

1. [`cube`](cube) builds the program and runs `rexcube start` ([`main.go`](main.go)), which
   opens a tab running `rexcube panel`.
2. You type a move or double-click a face in the panel ([`input.go`](input.go)).
3. The 3D cube starts to turn ([`scene.go`](scene.go), [`render.go`](render.go)).
4. The grid's panes change during the turn ([`board.go`](board.go)).
5. Stickers that aren't the right way up are shown by stand-ins ([`stand.go`](stand.go)).
6. The panel reads the terminals' screens and draws them on the 3D cube
   ([`screen.go`](screen.go)).
7. When the panel ends, the guard closes the terminals and the tab
   ([`state.go`](state.go)).

How many panes change depends on the move:

| Move | Terminals that come in and go out |
| --- | --- |
| `R` `L` `U` `D` `M` `E` | 3 |
| Wide turns of those, such as `Rw` | 6 |
| `1` to `6`, a double-click, `x` `y` | 9 |
| `F` `z` | None. The same nine trade places and turn. |
| `B` `S` | None. The front face doesn't change. |

The panel process holds the cube's state, reads the keys, changes the panes and draws the
3D view. It calls Rex through [`bridge.lua`](bridge.lua), a script that `rex do` keeps
running. The script reads one JSON request per line and answers each with one line. A call
takes less than a millisecond, compared with about 30 to start `rex` each time. The panel
keeps three of these connections open, for the panes, the 3D view and the stand-ins, so
that they don't wait for each other. It also follows `rex events` to find out when a pane
closes or the tab changes.

### The cube (`cube.go`)

Each of the 54 stickers has three vectors: the position of its small cube, the direction
it faces, and the direction its text points up. A move is an axis, a list of layers and a
number of quarter turns. Applying it rotates the vectors of the stickers in those layers.
The same code handles face turns, middle layers, wide turns and whole-cube turns.

The vectors determine which stickers are in front and where, which way the panes should
change, and how to draw each sticker in 3D.

Showing a face turns the whole cube until that face is in front and the right way up. Its
terminals are therefore always in the same squares, unless you have turned a layer. This
can take two moves, but the 3D view combines them with any change of viewing angle into one
rotation, the shortest from what is on the screen to the new position.

`=` solves the cube by undoing the moves in reverse order, after merging repeated turns of
the same layer. It ends with the green face in the grid and the 3D view facing it.

### The panes (`board.go`)

Each sticker is a Rex terminal running your shell. Terminals that aren't in the grid are
*detached blocks*: they belong to no window and keep running.

`R` changes the three panes of the right column, one after another from the bottom. For
each one, the panel:

1. Gives the new terminal the size of the pane (`resize`). Hidden terminals are resized
   whenever the panes are, so it usually has that size already.
2. Puts the new block in a split with the old one (`session.move_block`).
3. Detaches the old block (`session.detach_block`), which closes the split and leaves the
   new block in its place.

Both blocks are in the grid between steps 2 and 3. Two things prevent the Rex app from
resizing panes or terminals in that time:

- The split is side by side. The app's *Autobalance splits* setting evens out the splits in
  line with a new one. If the new pane opened above or below, the app would resize the
  whole column to fit four panes.
- The panel takes ownership of both terminals (`session.own_block`). A terminal's size is
  set by its owner. If the app owned them, it would shrink both to half a pane, and their
  shells would wrap their prompts. The panel gives up the new terminal 0.4 seconds later.

If a square already has a stand-in and its new sticker is also turned, the stand-in shows
the new sticker and no block moves.

`F` and `z` keep the same nine stickers in front. The app animates a pane that moves from
one square to another, but not one that was just added, so moving the panes would animate
some and not others. Instead, no pane moves between squares. Stand-ins change their
pictures. With `o` on, each terminal is detached during the turn, and a stand-in shows its
picture in the new square until the turn ends.

If a pane in the grid has the focus, the focus stays in that square.

Moves run one at a time from a queue, and faster when several are waiting. If a change to
the panes fails, for example because you moved a pane out of the grid, the panel rebuilds
the grid. It also does this when a shell exits, after starting a new one for that sticker.

The panel sizes the grid to make the panes square, and does so again when the window
changes size. It doesn't undo changes you make by dragging the panel's border.

### Turned stickers (`stand.go`)

Stickers turn with the cube, so one can be on its side or upside down. Rex can't rotate a
pane. A turned sticker is shown by a *stand-in*, a pane with a live, rotated picture of the
sticker's terminal. The terminal itself is hidden and keeps its size. Stickers that are the
right way up are shown by their own terminals.

- **Output.** The panel reads and draws the screen as it does for the 3D view, but at the
  pane's full resolution and with a cursor. It updates the picture right after you type, 30
  times a second in the pane with the focus, and 5 times a second in the others. While the
  3D cube moves, new pictures have half the resolution and the others aren't updated, so
  that they don't slow the motion down. They are drawn in full when it stops.
- **Input.** What you type in a stand-in is written to the sticker's terminal. The app
  encodes keys, pastes and mouse events according to the modes of the pane, so the
  stand-in copies the terminal's modes. Mouse positions are rotated to match.
- **Scrolling.** The wheel scrolls the picture. If the program uses the mouse or the whole
  screen, the wheel goes to the program.

A stand-in runs `rexcube stand`, which sets up its terminal and waits. The panel draws on
it and reads its input through its tty. There are 18 stand-ins, which are reused. That is
enough for nine in the grid and nine arriving.

You can't select text or click links in a stand-in, and emoji don't show. Press `o` to use
the terminals themselves.

### The colors (`theme.go`)

The app applies its own theme to the terminals it shows, which would replace a theme set
through the API. The panel instead writes the standard color sequences (OSC 4, 10, 11 and
12) to each terminal's tty. It types nothing into the shell and doesn't change its startup
files. Running `reset` in a pane removes its color.

The ANSI colors are adjusted for each face to have enough contrast with its background.

### The 3D view (`scene.go`, `screen.go`, `render.go`)

1. **Read.** The panel gets each terminal's text and colors with the `format` method. Rex
   has no event for a changed screen, so the panel polls:

   | Sticker | Reads |
   | --- | --- |
   | In view, and changing | 15 a second |
   | In view, and idle | 8 a second |
   | In view, while the cube moves | up to 5 a second |
   | Out of view | one every 3 seconds |
   | Any, while another tab is showing | none |

   Terminals with long scrollbacks are read less often, and only from the end.
2. **Draw the text.** When a screen changes, its text is drawn into an image, with Menlo
   or Go Mono and other fonts for missing characters. Smaller copies are made for smooth
   scaling. Several screens are drawn in parallel.
3. **Draw the cube.** A software renderer finds where the ray through each pixel meets each
   square, using all of the CPU's cores. The image is divided into many small parts, so that
   a slow or busy core doesn't hold up the others. While the cube is still, only the stickers that
   changed are drawn again.
4. **Show it.** The image is compressed and sent with the Kitty graphics protocol. Each one
   replaces the last inside a synchronized update, to avoid flicker.

A frame is drawn only when something has changed. Motion runs at 60 frames a second. Frames
are drawn one ahead, so that a slow one is still ready in time. They are sent at even
intervals, and each shows the cube as it should be at that moment. The
resolution of a motion depends on how long the frames of the last one took. It stays the
same during a motion, because text shimmers when it changes. Turns use a lower one than
drags, so that their frames take less time to send. When the cube stops, it is drawn in
full detail.

The panel asks for the mouse position in pixels (mode 1016), so that the view follows a drag
in small steps. If the terminal doesn't support that, it gets whole characters.

To find the face under the mouse, a double-click uses the same ray calculation as the
renderer.

### The unfolded cube (`net.go`)

Each face is drawn as its number key would show it. The face in the grid has a white ring.
Faces are identified by their centers, so turning the whole cube only moves the ring.

### Closing (`state.go`)

When its tab closes, Rex can end the panel without warning, and the hidden terminals would
keep running. To prevent this, the panel saves a list of its terminals in
`~/.local/state/rexcube/state.json` and starts the guard, a separate process connected to
it by a pipe. When the panel ends, the pipe closes, and the guard closes the terminals and
the tab. If the guard was also killed, `./cube stop` does this.

## Development

    go test ./...
    go test -run xxx -bench . .                       # time the parts of a frame
    REXCUBE_PNG=/some/dir go test -run TestRender .   # save sample 3D frames

To test changes without using your own Rex server, start a second one with
`rex server run --listen SOCKET --state-dir DIR --config FILE`. Set `REX_SERVER` to
`unix://SOCKET` and `XDG_STATE_HOME` to a separate directory.

## License

[MIT](LICENSE)
