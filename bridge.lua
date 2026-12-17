-- Runs under `rex do` as rexcube's connection to the Rex API. Reads one JSON
-- request per line and answers each with one line, so a call costs well under a
-- millisecond instead of a new `rex` process.
for line in io.lines() do
  local q = rex.json.decode(line)
  local r, e
  if q.block then
    q.args.block_id = q.block
    r, e = rex.block.call("com.superlogical.terminal", q.method, q.args)
  else
    r, e = rex.call(q.method, q.args)
  end
  io.write((rex.json.encode({ result = r, error = e })), "\n")
  io.flush()
end
