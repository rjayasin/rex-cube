# rexcube

Turns a [Rex](https://www.superlogical.com/rex/docs) tab into a Rubik's cube of 54 terminals. Nine
of them, the front face, are tiled 3x3. The rest keep running out of sight until
a turn brings them round. A side panel shows the whole cube in 3D with every
terminal's live contents on it.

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

- `cube.go`: the cube, as stickers with a position, a direction and an up vector.
- `board.go`: keeps the panes showing the front face. Hidden stickers are
  detached blocks (`session.detach_block`). A turn places each new pane beside the one
  it replaces (`session.move_block`) and then detaches the old one, and the app
  animates both. `F` uses `session.swap_blocks`.
- `scene.go`, `render.go`, `screen.go`: the 3D view. It reads each terminal with
  the `format` method, draws it as a texture, and shows frames with the Kitty
  graphics protocol.
- `keys.lua`: the actions and the key mode. `bridge.lua`: the connection to Rex's
  API, a script run by `rex do`.
- `state.go`: installing and restoring.
