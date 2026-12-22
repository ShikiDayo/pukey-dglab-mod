-- The test-only EXE exits after reading one pipe. No network or game files.
local dir = ...
package.path = 'mod/Scripts/?.lua;' .. package.path
local tick = assert(package.loadlib('.local/win-test/timer.dll','one_tick'))
local Link = require('link')
local function probe(link)
    local name = dir..'probe.bin'
    for i=1,40 do
        if i%10==1 then assert(link:launch()) end
        tick()
        local f = io.open(name,'rb')
        if f then
            local data = f:read('a')
            f:close()
            if #data == 64 then
                assert(os.remove(name))
                tick()
                return data:sub(1,32),data:sub(33)
            end
        end
    end
    error('no pairing probe')
end
local link = Link.new(dir)
local a,b = probe(link)
local c,d = probe(link)
assert(a==c and b==d,'bridge restart changed pairing')
c,d = probe(Link.new(dir))
assert(a~=c and b~=d,'mod restart reused pairing')
