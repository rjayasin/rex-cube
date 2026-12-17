# rexcube

Turns a [Rex](https://www.superlogical.com/rex/docs) tab into a Rubik's cube of 54 terminals. Nine
of them, the front face, are tiled 3x3. The rest keep running out of sight until
a turn brings them round. A panel beside them, or below them in a tall window,
shows the whole cube in 3D with every terminal's live contents on it.

    ./cube                  # open the cube in a new tab (needs Go, to build)
    ./cube move "R U2 F'"   # turn it from any shell
    ./cube stop             # close it and restore Rex

## Turning it

| Where | How |
| --- | --- |
| Any pane | `ctrl+cmd+r` enters cube mode. `r l u d f b m e s x y z` turn, shift reverses, arrows turn the whole cube, `enter` asks for a sequence, `space` shows the full 3D view, `backspace` undoes, `escape` leaves. |
| 3D panel | The same letters, plus `/` to type a sequence, `?` scramble, `=` solve, `o` upright text, `0` reset the view, `q` quit. Drag to look around. Click a front sticker to focus its pane, or another face to bring it to the front. |
| Command palette | Search for "Cube". |
| CLI | `./cube move`, `undo`, `scramble`, `solve`, `view`, `square`, or `rex do cube_move moves="R U"`. |

Typed sequences use standard notation, where a lowercase `r` or `Rw` is a wide turn.
Start with `REXCUBE_SPEED=2 ./cube` for turns twice as fast.

## What it changes, and restoring it

Keys and palette entries have to come from `init.lua`, so while the cube is open
that file has one extra line, marked `added by rexcube`. A separate guard process
waits for the panel to end for any reason (quit, closed tab, crash, `kill -9`),
then removes the line, closes the 54 terminals and reloads the config. If the
guard is killed too, `./cube stop` does the same.

Quitting ends whatever runs in the cube. It asks first if that is more than idle
shells. Closing the tab doesn't ask.

## How it works

### The pieces

![Moves go to the Board, which animates the 3D Scene and swaps panes in Rex. The Scene reads the terminals back, and the Guard restores Rex at the end.](docs/how-it-works.svg)

The diagram shows the cube just after `R`:

1. **A move arrives.** Cube mode and the palette ([`keys.lua`](keys.lua)) and the
   CLI ([`main.go`](main.go)) send it over a socket. The 3D panel reads its own keys
   and mouse ([`input.go`](input.go)).
2. **The 3D cube starts turning** ([`scene.go`](scene.go), [`render.go`](render.go)).
3. **Three panes are swapped** at the same time ([`board.go`](board.go)). `R` brings in
   yellow from the bottom face, and green leaves for the top.
4. **The 3D cube stays live** by reading the terminals' screens all the while
   ([`screen.go`](screen.go)).
5. **Rex is put back** once the panel ends ([`state.go`](state.go)).

`./cube` builds the program, opens a tab and runs `rexcube panel` in it. The
panel is the whole program: it holds the cube's state, rearranges the panes and
draws the 3D view. Everything else sends it one-line commands over a socket in
`~/.local/state/rexcube` (or under `$XDG_STATE_HOME`).

The panel talks to Rex through `bridge.lua`, a script that `rex do` keeps running.
It reads a JSON request per line and answers each with a line. A call takes well
under a millisecond that way, where starting `rex` each time takes about 30. The
panel opens two of these, so that reading screens never delays a turn. It also
follows `rex events` to notice closed panes and tab changes.

### The cube (`cube.go`)

There are no permutation tables. Each of the 54 stickers has three vectors: the
position of its cubie, the way it faces, and the way its text points up. A move
is an axis, the layers it turns and a number of quarter turns, and it rotates
the vectors of the stickers in those layers. That one rule covers face turns,
slices, wide turns and whole-cube rotations, and it gives:

- **the front face**, which is the stickers facing forward, placed by position;
- **the direction the panes travel**, from the axis and the sense of the turn;
- **the 3D view**, including which way up each sticker's text is.

Solve isn't a solver. It plays the moves since the start backwards, after merging
repeated turns of the same layer.

### The panes (`board.go`)

Every sticker is an ordinary Rex terminal running your shell. The 45 that aren't
in front are *detached blocks*, which belong to no window but keep running.

Turning `R` brings three new panes into the right column. For each one, the panel:

1. Takes ownership of the new and old blocks (`session.own_block`) and gives the
   new one the old one's size. A terminal follows its owner's size, so neither
   shell has to redraw while its pane is squeezed during the turn.
2. Puts the new block in a split with the old one (`session.move_block`), on the
   side it comes from. For `R` that is below, because the column moves up.
3. Detaches the old block (`session.detach_block`), which closes the split. The
   new pane is now exactly where the old one was.
4. Gives up the new block (`session.disown_block`), so the app sizes it again.

The three start slightly apart, and the Rex app animates each step, which makes
the column look pushed along. Its animation style is a setting in Rex. `F`
brings in no new panes, so it uses `session.swap_blocks` instead. If the focused
pane leaves, the focus goes to the one that takes its place.

Turns run one at a time from a queue, and speed up when several are waiting. If
a step fails, say because you moved a pane out of the grid, the panel rebuilds
the grid from scratch. If a shell exits, its sticker gets a new one.

The window is divided to make the panes square, using their sizes in pixels, and
again when the window changes size. Dragging a border is left alone.

### The colors (`theme.go`)

The app applies its own theme to the terminals it shows, so a theme set through
the API wouldn't last. Instead the panel finds each terminal's tty and writes the
standard color sequences to it (OSC 4, 10, 11 and 12). Nothing is typed into the
shell or added to its startup. Running `reset` in a pane undoes its color.

The ANSI colors are adjusted for each face until they have enough contrast with
the background, so that red text is readable on the red face.

### The 3D view (`scene.go`, `screen.go`, `render.go`)

1. **Read.** Each terminal's text and colors come from the `format` method: four
   times a second for stickers in view, every three seconds for the others, and
   not at all while another tab is showing. Long scrollbacks are read less often,
   and only from the end.
2. **Draw the text.** If a screen changed, its characters are drawn into an image
   with Menlo (or Go Mono), with smaller copies for smooth shrinking.
3. **Draw the cube.** A software renderer finds where each pixel's ray meets each
   square's plane, which gives exact perspective. It splits the image across the
   CPU's cores.
4. **Show it.** The frame is compressed, also on every core, and sent with the
   Kitty graphics protocol. Each frame is a new image that replaces the last one inside a
   synchronized update, so it doesn't flicker.

Frames are drawn only when something changes. Motion runs at 60 frames a second.
To keep to that, its resolution goes up or down with how long frames are taking,
and the cube is drawn in full detail once it has been still for a moment. `./cube
fps` says how the last motion went. The mouse reports whole characters, so the
view glides after it rather than jumping.

Clicks use the same geometry: the ray through the mouse finds the sticker.

### The keys (`keys.lua`)

Rex loads keys and actions only from `init.lua`, so the panel writes `keys.lua`
to the state directory, adds a line to `init.lua` that loads it, and reloads the
config. The line uses `pcall`, so it does nothing if the file is missing. It is
written through symlinks, for an `init.lua` that lives in a dotfiles repository.

`keys.lua` defines the palette actions and a key mode named `cube`. The mode is
exclusive, so while it is active no keys reach the terminals.

### Putting Rex back (`state.go`)

Rex can end the panel without warning when its tab closes, so the panel can't be
trusted to clean up. At the start it saves what it changed to `state.json` and
starts the guard, a separate process that holds one end of a pipe. When the panel
ends, the pipe closes, and the guard removes the line from `init.lua`, reloads
the config, closes the terminals and the tab, and deletes `state.json`. Only that
line is removed, so any edits you made in the meantime stay.

## Development

    go test ./...
    go test -run xxx -bench Frame .                   # time the parts of a frame
    REXCUBE_PNG=/some/dir go test -run TestRender .   # save sample 3D frames

To try changes without touching your own Rex, run a second server with
`rex server run --listen SOCKET --state-dir DIR --config FILE`, and set
`REX_SERVER` to `unix://SOCKET` and `XDG_STATE_HOME` to a separate directory.
