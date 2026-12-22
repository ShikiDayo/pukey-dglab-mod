-- Only inert preferences are persisted. Commands, QR and permissions never are.
local M = {}
-- Stable IDs in settings.ini; names are the language's own display names.
M.languages = {
    {id = "en", name = "English"},
    {id = "ru", name = "Русский"},
    {id = "zh", name = "简体中文"},
}
local defaultLanguage = M.languages[1]
function M.language(id)
    for _, option in ipairs(M.languages) do
        if id == option.id then return option end
    end
    return defaultLanguage
end

local defaults = {
    ip = "", port = 8877, protocol = 4, limitA = 0, limitB = 0,
    manual = false, scaleMax = 10, wave = false,
    loss = "off", duration = 10, interval = 500, low = 50, high = 100,
    hud = false, corner = "tr", opacity = 75, size = 100, hideIdle = true,
    menuKey = "F9", stopKey = "F8", language = defaultLanguage.id,
}
local bounds = {
    port = {1,65535}, protocol = {3,4}, limitA = {0,200}, limitB = {0,200},
    scaleMax = {1,9999}, duration = {1,30}, interval = {200,2000},
    low = {0,100}, high = {0,100}, opacity = {20,100}, size = {30,150},
}
local function valid(k,v)
    if defaults[k] == nil or type(v) ~= type(defaults[k]) then return false end
    if bounds[k] then return math.tointeger(v) ~= nil and v >= bounds[k][1] and v <= bounds[k][2] end
    if k == "loss" then return v == "off" or v == "each" or v == "gameover" end
    if k == "corner" then return v == "tl" or v == "tr" or v == "bl" or v == "br" end
    if k == "language" then return M.language(v).id == v end
    if k == "stopKey" or k == "menuKey" then return v:match("^F[1-9]$") or v:match("^F1[012]$") end
    if k == "ip" and v ~= "" then
        if #v > 15 or not v:match("^%d+%.%d+%.%d+%.%d+$") then return false end
        for octet in v:gmatch("%d+") do
            if octet:match("^0%d") or tonumber(octet) > 255 then return false end
        end
    end
    return true
end

function M.set(cfg,k,v)
    if not valid(k,v) then return false end
    if k == "wave" and v then return false end -- temporarily unavailable
    if (k == "menuKey" and v == cfg.stopKey) or (k == "stopKey" and v == cfg.menuKey) or
       (k == "low" and v > cfg.high) or (k == "high" and v < cfg.low) then return false end
    cfg[k] = bounds[k] and math.tointeger(v) or v
    return true
end

function M.defaults()
    local cfg = {}
    for k,v in pairs(defaults) do cfg[k] = v end
    return cfg
end

function M.load(path)
    local fd = io.open(path,"rb")
    if not fd then return M.defaults() end
    local buf = fd:read(4097) or ""
    fd:close()
    if #buf > 4096 then return M.defaults(), true end
    local cfg, seen = {}, {}
    for line in buf:gmatch("[^\r\n]+") do
        local k,v = line:match("^(%w+)=(.*)$")
        if not k or seen[k] then return M.defaults(), true end
        seen[k] = true
        if k == "perRound" or k == "keepStart" then
            -- Valid legacy values are intentionally ignored, regardless of value.
            if v ~= "true" and v ~= "false" then return M.defaults(), true end
        elseif k == "language" then
            -- Preserve the fallback for unrecognized language IDs.
            cfg.language = valid(k,v) and v or "ru"
        else
            if type(defaults[k]) == "number" then v = math.tointeger(v)
            elseif type(defaults[k]) == "boolean" then
                if v == "true" then v = true elseif v == "false" then v = false end
            end
            if not valid(k,v) then return M.defaults(), true end
            cfg[k] = v
        end
    end
    cfg.language = cfg.language or "ru" -- existing files without a language key
    for k in pairs(defaults) do if cfg[k] == nil then return M.defaults(), true end end
    if cfg.low > cfg.high or cfg.menuKey == cfg.stopKey then return M.defaults(), true end
    cfg.wave = false -- accept old booleans without resetting other preferences
    return cfg
end

-- Permission only. V4 still needs a fresh verified game sample for output.
function M.startPhase(g,protocol)
    return protocol == 4 or g.phase == "playing" or g.phase == "idle"
end

-- Windows os.rename does not replace an existing target. A missing file is
-- safer than falling back to an older generation with possibly higher limits.
function M.replace(path,tmp,body)
    local fd,_,code = io.open(tmp,"wb")
    if not fd then return false,"open:"..tostring(code) end
    local ok,_,writeCode = fd:write(body)
    local closed,_,closeCode = fd:close()
    if not ok then return false,"write:"..tostring(writeCode) end
    if not closed then return false,"close:"..tostring(closeCode) end
    os.remove(path)
    local renamed,_,renameCode = os.rename(tmp,path)
    if not renamed then return false,"rename:"..tostring(renameCode) end
    return true
end

function M.save(path,cfg)
    local lines = {}
    for k in pairs(defaults) do lines[#lines+1] = k .. "=" .. tostring(cfg[k]) .. "\n" end
    table.sort(lines)
    return M.replace(path,path..".tmp",table.concat(lines))
end

-- Visual timer only. Consume the event even when stopped, disabled or online:
-- closing the server must not replay the end of a real transmission.
function M.trial(t,cfg,g,s,cancel)
    if t.round ~= g.round then t.round,t.since,t.done = g.round,nil,false end
    local loss = g.outcome == "loss" or g.outcome == "gameover" or g.outcome == "bust"
    if cancel or not loss or cfg.loss == "off" or s.server or s.connected or s.armed or s.uncertain or not g.time then
        if t.since or loss then t.done = true end
        t.since = nil
        return
    end
    if t.done or (cfg.loss == "gameover" and g.outcome ~= "gameover") then return end
    if g.phase == "postloss" and not t.since then return end
    t.since = t.since or g.time
    local elapsed = g.time - t.since
    if elapsed < 0 or elapsed >= cfg.duration then t.done = true; return end
    local low = math.floor(elapsed * 1000 / cfg.interval) % 2 == 0
    return { percent = low and cfg.low or cfg.high, seconds = cfg.duration - elapsed }
end

function M.channelCap(cfg,s,ch)
    local limit = cfg["limit"..ch]
    if s.connected then limit = math.min(limit,math.max(0,s["phone"..ch])) end
    local cap = s["cap"..ch]
    if cfg.protocol == 4 and s.armed and cap ~= nil then limit = math.min(limit,cap) end
    return limit
end

function M.preview(cfg,g,s,trial)
    if s.focusWait or s.waiting or s.revoking or s.holding or s.uncertain then return 0,0 end
    local value,scale
    if trial then
        value,scale = trial.percent,100
    else
        if g.outcome or g.reason == "expired" or g.reason == "unarmed" then return 0,0 end
        if g.phase == "unknown" and g.preview then g = g.preview
        elseif g.phase ~= "playing" then return 0,0 end
        if g.max <= 0 or g.current < 0 then return 0,0 end
        value,scale = g.current,cfg.manual and cfg.scaleMax or g.max
    end
    local function channel(ch)
        return math.floor(math.min(value,scale) * M.channelCap(cfg,s,ch) / scale + 0.5)
    end
    return channel("A"),channel("B")
end
return M
