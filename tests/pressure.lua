-- Standalone Win64 Lua in a disposable game tree. Exercise *both* writers at
-- much higher frequency than game polling. No listener or device commands.
local dir,out,helper,n = ...
package.path = dir .. 'Scripts/?.lua;' .. package.path
local tick = assert(package.loadlib(helper,'fast_tick'))
local cfg = require('settings').defaults()
local link = require('link').new(dir)
local g = {phase='playing', round=1, current=7, max=10}
local report = assert(io.open(out,'wb'))
local live,fail,miss = 0,0,0
local rename = os.rename
os.rename = function(a,b)
    local ok,err,code = rename(a,b)
    if not ok then report:write(('rename: %s (%s)\n'):format(err,code)); report:flush() end
    return ok,err,code
end
assert(link:launch())
for i=1,tonumber(n) do
    tick()
    local last = link.turn
    link:step(link:capture(),cfg,g)
    local s=link.status
    assert(not s.server and not s.armed and not s.connected)
    if s.online and last ~= link.turn then live=live+1
    elseif live>0 and not s.online then
        fail=fail+1
        report:write(('poll %d: %s\n'):format(i,s.message)); report:flush()
    else miss=miss+1 end
end
report:write(('live=%d failed=%d unchanged/bootstrap=%d\n'):format(live,fail,miss))
report:close()
assert(live>tonumber(n)*0.90 and fail==0)
