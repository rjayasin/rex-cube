# rexcube

Turns a [Rex](https://www.superlogical.com/rex/docs) tab into a Rubik's cube of 54 terminals. Nine
of them, the front face, are tiled 3x3. The rest keep running out of sight until
a turn brings them round. A panel beside them, or below them in a tall window,
shows the whole cube in 3D with every terminal's live contents on it.

    ./cube          # open the cube in a new tab (needs Go, to build)
    ./cube stop     # close it
    ./demo          # open it with something running in half of the terminals

## Keys

Type these in the 3D panel, which has the focus when the cube opens:

| Key | What it does |
| --- | --- |
| `r` `l` `u` `d` `f` `b` | Turn a face. Shift reverses it. |
| `m` `e` `s` | Turn a middle layer. |
| `1` to `6` | Show a face in the panes. The unfolded cube beside the hints has each face's number, and its colors now. |
| arrows, or `x` `y` `z` | Turn the whole cube. |
| `/` | Type a sequence, such as `R U2 F'`. A lowercase `r` or `Rw` is a wide turn here. |
| backspace | Undo. |
| `?` and `=` | Scramble, and solve. |
| space | Switch the 3D view between its panel and the whole tab. |
| `o` | Keep every sticker the right way up, in the panes and on the cube. Press it again to turn them as on a real cube. |
| `0`, `i` | Reset the view, and show the frame rate. |
| `q` | Quit. |

Drag to look around. Double-click a face, on the 3D cube or the unfolded one, to show
it in the panes, and click a front sticker to go to its pane. Showing a face also turns
the view back to the front. In the panes
themselves, every key goes to the terminal as usual.

Start with `REXCUBE_SPEED=2 ./cube` for turns twice as fast.

rexcube doesn't change your Rex settings. Quitting closes its tab and ends
whatever is running in it, and asks first if that is more than idle shells.
Closing the tab doesn't ask.

The demo runs `top`, `htop`, `cmatrix`, `vim`, `less`, `git log -p`, a few one-off commands
and some small animations ([`demo.go`](demo.go)) in 31 of the terminals. `q` stops all of
them but `vim`. `htop`, `cmatrix` and `cowsay` have to be installed, for example with
Homebrew. Without one, its terminal only says that it wasn't found.

## How it works

### The pieces

![./cube opens a tab running the panel. Moves typed there go to the Board, which animates the 3D Scene and swaps panes in Rex. The Scene reads the terminals back, and the Guard closes everything at the end.](docs/how-it-works.svg)

The diagram shows the cube just after `R`:

1. **The cube opens.** [`cube`](cube) builds the program and runs `rexcube start`
   ([`main.go`](main.go)), which opens a tab running `rexcube panel`.
2. **You type a move** in the panel ([`input.go`](input.go)).
3. **The 3D cube starts turning** ([`scene.go`](scene.go), [`render.go`](render.go)).
4. **Three panes are swapped** at the same time ([`board.go`](board.go)). `R` brings in
   yellow from the bottom face, and green leaves for the top.
5. **The 3D cube stays live** by reading the terminals' screens all the while
   ([`screen.go`](screen.go)).
6. **Everything is closed** once the panel ends ([`state.go`](state.go)).

The panel is the whole program: it holds the cube's state, reads the keys,
rearranges the panes and draws the 3D view. It talks to Rex through
[`bridge.lua`](bridge.lua), a script that `rex do` keeps running. The script reads a
JSON request per line and answers each with a line. A call takes well under a
millisecond that way, where starting `rex` each time takes about 30. The panel
opens two of these, so that reading screens never delays a turn. It also follows
`rex events` to notice closed panes and tab changes.

### The cube (`cube.go`)

There are no permutation tables. Each of the 54 stickers has three vectors: the
position of its cubie, the way it faces, and the way its text points up. A move
is an axis, the layers it turns and a number of quarter turns, and it rotates
the vectors of the stickers in those layers. That one rule covers face turns,
slices, wide turns and whole-cube rotations, and it gives:

- **the front face**, which is the stickers facing forward, placed by position;
- **the direction the panes travel**, from the axis and the sense of the turn;
- **the 3D view**, including which way up each sticker's text is.

The number keys turn the whole cube until the chosen face is in front and the right
way up. So a face always has its terminals in the same squares, until you turn its
layers. That may take two moves, but you see only one motion: the view and the cube go
together from what is on the screen, however you dragged it, to the new face in front.
It is a single turn about one axis, the shortest there is, and never more than half
way round. A face that you already dragged into place hardly moves.

Solve isn't a solver. It plays the moves since the start backwards, after merging
repeated turns of the same layer.

### The panes (`board.go`)

Every sticker is an ordinary Rex terminal running your shell. The 45 that aren't
in front are *detached blocks*, which belong to no window but keep running.

Turning `R` brings three new panes into the right column, one after another from the
bottom, in step with the 3D cube. For each one, the panel:

1. Gives the new block the size of the old one (`resize`). It usually has it
   already, because hidden terminals are resized whenever the panes are.
2. Puts it in a split with the old block (`session.move_block`).
3. Detaches the old block at once (`session.detach_block`), which closes the split.
   The new pane is now exactly where the old one was.

Both panes are open for a moment, and two things keep the app from acting on that:

- **The split is side by side.** The app's *Autobalance splits* setting evens out the
  splits in line with a new one. The panes of a column are above each other, so if the
  new one opened below, the app would resize the whole column to fit four panes, and
  after quick turns it could stay like that.
- **The panel owns both terminals** (`session.own_block`). A terminal's size follows its
  owner, and the app would squeeze these two into half a pane, so that their shells
  wrapped their prompts. The app gets the new one back 0.4 seconds later.

`F` brings in no new stickers, but every sticker's pane changes here too, and none goes
straight from one square to another. The app would slide a pane that it has been showing
and not one that has just arrived, so some would slide and others wouldn't. The
[stand-ins](#turned-panes-standgo) stay where they are and show the next sticker. With
`o`, a terminal leaves the grid during the turn, and a picture takes its new place until
it is back.

The focus stays in the same square.

Turns run one at a time from a queue, and speed up when several are waiting. If
a step fails, say because you moved a pane out of the grid, the panel rebuilds
the grid from scratch, and puts the dividers back until the app leaves them alone. The
same happens if a shell exits, after its sticker gets a new one.

The window is divided to make the panes square, using their sizes in pixels, and
again when the window changes size. Dragging the panel's border is left alone.

### Turned panes (`stand.go`)

Stickers turn with the cube, so a pane can be on its side or upside down. Rex can't
rotate a pane, so a turned sticker is shown by a *stand-in*: a pane with a live
picture of the sticker's terminal. The terminal itself stays hidden and keeps its
size, so programs in it don't notice. A sticker that is the right way up is shown by
its own terminal, as usual.

- **Output.** The screen is read and drawn the same way as for the 3D view, but at the
  pane's full resolution and with a cursor: at once after typing, 30 times a second in
  the pane with the focus, and 5 times a second in the others.
- **Input.** What you type in a stand-in is written to the terminal. The app encodes
  keys, pastes and the mouse to suit the modes of the pane they are typed in, so the
  stand-in copies the terminal's modes. Mouse positions are turned back to match.
- **Scrolling.** The wheel scrolls the picture, or goes to the program if it uses the
  mouse or the whole screen.

A stand-in runs `rexcube stand`, which only sets its terminal up and waits. The panel
draws on that terminal, and reads from it, through its tty. There are 18, enough for
the panes that arrive in a turn and the ones that leave, and they are reused.

Selecting text, clicking links and emoji don't work in a turned pane. Press `o` to get
ordinary panes back.

### The colors (`theme.go`)

The app applies its own theme to the terminals it shows, so a theme set through
the API wouldn't last. Instead the panel finds each terminal's tty and writes the
standard color sequences to it (OSC 4, 10, 11 and 12). Nothing is typed into the
shell or added to its startup. Running `reset` in a pane undoes its color.

The ANSI colors are adjusted for each face until they have enough contrast with
the background, so that red text is readable on the red face.

### The 3D view (`scene.go`, `screen.go`, `render.go`)

1. **Read.** Each terminal's text and colors come from the `format` method. Rex doesn't
   tell when a screen changes, so the panel keeps asking: about 15 times a second for a
   sticker in view that keeps changing, 8 when nothing happens in it, at most 5 while the
   cube moves, every three seconds for the stickers out of view, and not at all while
   another tab is showing. Long scrollbacks are read less often, and only from the end.
2. **Draw the text.** If a screen changed, its characters are drawn into an image
   with Menlo (or Go Mono, with other fonts for what those lack), and smaller copies
   are made for smooth shrinking. Several screens are drawn at once.
3. **Draw the cube.** A software renderer finds where each pixel's ray meets each
   square's plane, which gives exact perspective. It splits the image across the
   CPU's cores. While the cube is still, only the stickers that changed are drawn again.
4. **Show it.** The frame is compressed, also on every core, and sent with the
   Kitty graphics protocol. Each frame is a new image that replaces the last one inside a
   synchronized update, so it doesn't flicker.

Frames are drawn only when something changes. Motion runs at 60 frames a second.
To keep to that, its resolution goes up or down with how long frames are taking,
and the cube is drawn in full detail once it has been still for a moment. The `i`
key says how the last motion went. The mouse reports whole characters, so the
view glides after it rather than jumping.

Clicks use the same geometry: the ray through the mouse finds the sticker.

### The unfolded cube (`net.go`)

Each face is drawn as its number key would show it, and the one in the panes now has a
white ring around it. Faces are told apart by their centers, so turning the whole cube doesn't
change the net.

### Closing it (`state.go`)

Rex can end the panel without warning when its tab closes, which would leave the
hidden terminals running with nothing to show them. So at the start the panel saves
the list of terminals to `state.json`, in `~/.local/state/rexcube`, and starts the
guard, a separate process that holds one end of a pipe. However the panel ends, the
pipe closes, and the guard closes the terminals and the tab. If the guard is killed
too, `./cube stop` does the same.

## Development

    go test ./...
    go test -run xxx -bench Frame .                   # time the parts of a frame
    REXCUBE_PNG=/some/dir go test -run TestRender .   # save sample 3D frames

To try changes without touching your own Rex, run a second server with
`rex server run --listen SOCKET --state-dir DIR --config FILE`, and set
`REX_SERVER` to `unix://SOCKET` and `XDG_STATE_HOME` to a separate directory.
