-- rexcube's actions and keys. rexcube writes this file when it starts, loads it
-- from init.lua, and removes both when it ends.
local bin = "@BIN@"
local state_home = "@STATE@" -- the server's environment may not have it

local function send(...)
  local r, err = rex.exec({ bin, "send", ... }, { timeout = 10, env = { XDG_STATE_HOME = state_home } })
  if r == nil then error(err, 0) end
  return r
end

local function check(r)
  if not r.ok then error((r.stderr:gsub("%s+$", "")), 0) end
end

local function action(name, title, command, keywords)
  rex.action{
    name = name, title = "Cube: " .. title, category = "Cube", keywords = keywords,
    run = function() check(send(command)) end,
  }
end

rex.action{
  name     = "cube_move",
  title    = "Cube: Move…",
  category = "Cube",
  keywords = "rubik turn rotate algorithm",
  args     = { moves = "string?" },
  run      = function(ctx, args)
    local moves = args.moves or rex.ui.input{
      title = "Cube moves", placeholder = "R U2 F'", confirm = "Turn",
    }
    if moves and moves:match("%S") then check(send("move", moves)) end
  end,
}

rex.action{
  name     = "cube_quit",
  title    = "Cube: Quit",
  category = "Cube",
  keywords = "rubik close stop exit restore",
  run      = function()
    local r = send("quit")
    if r.code ~= 3 then return check(r) end
    -- Some panes are still running something.
    local answer = rex.ui.pick{
      title = (r.stderr:gsub("%s+$", "")),
      items = {
        { id = "cancel", title = "Keep the cube open", icon = "terminal" },
        { id = "quit", title = "Quit and end them", icon = "gear" },
      },
    }
    if answer == "quit" then check(send("quit!")) end
  end,
}

action("cube_view", "Toggle Full 3D View", "view", "rubik zoom")
action("cube_undo", "Undo Move", "undo", "rubik")
action("cube_scramble", "Scramble", "scramble", "rubik shuffle random")
action("cube_solve", "Solve", "solve", "rubik unscramble reset")
action("cube_square", "Make Panes Square", "square", "rubik resize balance")

-- Cube mode: each letter is a turn, and shift makes it counterclockwise.
rex.mode("cube", { exclusive = true })
rex.bind("ctrl+cmd+r", "client.mode.enter", { name = "cube" })
for base in ("R L U D F B M E S x y z"):gmatch("%a") do
  rex.bind("cube/" .. base:lower(), "cube_move", { moves = base })
  rex.bind("cube/shift+" .. base:lower(), "cube_move", { moves = base .. "'" })
end
for key, moves in pairs{ left = "y", right = "y'", up = "x", down = "x'" } do
  rex.bind("cube/" .. key, "cube_move", { moves = moves })
end
rex.bind("cube/enter", "cube_move")
rex.bind("cube/space", "cube_view")
rex.bind("cube/backspace", "cube_undo")
rex.bind("cube/ctrl+cmd+r", "client.mode.exit")
