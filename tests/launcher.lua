-- Run with a standalone Windows Lua 5.4, never in the game. No socket is opened.
local dir = arg[1] or 'build/'
package.path = (arg[1] and dir or 'mod/') .. 'Scripts/?.lua;' .. package.path
local tick = assert(package.loadlib('.local/win-test/timer.dll','one_tick'))
local cfg = require('settings').defaults()
local link = require('link').new(dir)
local g = {phase='playing', round=1, current=7, max=10}
assert(link:launch(), link.status.message)
assert(link:launch())
local live,session = 0,nil
for i = 1,25 do
    tick()
    local last = link.turn
    link:step(link:capture(),cfg,g,i == 14 and 'refresh' or 'tick')
    local s = link.status
    if s.online then
        assert(not s.server and not s.armed and not s.ready and not s.connected and s.qr=='')
        if session then assert(session==s.session) end
        session = s.session
        if last ~= link.turn then live = live + 1 end
    end
end
assert(live >= 10, 'launch or heartbeat failed: '..link.status.message)
-- Reload the mod while the previous child is alive and holds bridge.lock.
-- The retired child must observe pipe EOF and release it before the reaper.
local fresh = require('link').new(dir)
assert(fresh:launch())
for i=1,30 do
    tick()
    fresh:step(fresh:capture(),cfg,g)
    if fresh.status.online and fresh.session~=session then break end
end
assert(fresh.status.online and fresh.session~=session and not fresh.status.server and not fresh.status.armed,
    'child did not retire on mod reload')
local result = ('Win64: %d live samples, %d interfaces; no listener, no output'):format(live,#link.status.ips)
if arg[2] then
    local f = assert(io.open(arg[2],'wb'))
    assert(f:write(result..'\n'));assert(f:close())
else print(result) end
