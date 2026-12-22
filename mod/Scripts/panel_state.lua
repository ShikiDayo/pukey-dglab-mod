-- Input model shared by the UMG controls and the UE4SS key queue. Never edits cfg.
local settings = require("settings")
local i18n = require("i18n")
local labels = require("panel_i18n")
local State = {}
State.__index = State

State.tabs = { "connection", "limits", "pattern", "interface", "advanced" }
local order = {
    { "protocol", "interfaces", "ip", "port", "refresh", "server" },
    { "manual", "limitA", "limitB" },
    { "loss", "duration", "interval", "low", "high", "demo" },
    { "hud", "corner", "opacity", "size", "hideIdle", "menuKey", "stopKey" },
    { "language", "ignoreOpen" },
}
for _, ids in ipairs(order) do
    ids[#ids + 1], ids[#ids + 2] = "start", "stop"
end
local manualOrder = {"manual", "scaleMax", "limitA", "limitB", "start", "stop"}

-- Lower bound, upper bound, keyboard/slider step. Typed integers may be finer.
State.bounds = {
    port = {1, 65535, 1}, scaleMax = {1, 9999, 1},
    limitA = {0, 200, 1}, limitB = {0, 200, 1},
    low = {0, 100, 1}, high = {0, 100, 1},
    interval = {200, 2000, 50}, duration = {1, 30, 1},
    opacity = {20, 100, 5}, size = {30, 150, 5},
}
local choices = {
    protocol = {4, 3}, loss = {"off", "each", "gameover"},
    corner = {"tl", "tr", "bl", "br"},
}
local digits = {}
for i, key in ipairs({"ZERO","ONE","TWO","THREE","FOUR","FIVE","SIX","SEVEN","EIGHT","NINE"}) do
    digits[key], digits["NUM_" .. key] = tostring(i - 1), tostring(i - 1)
end

local function cycle(list, current, step)
    for i, value in ipairs(list) do
        if current == value then return list[1 + (i - 1 + step) % #list] end
    end
    return list[1]
end

local function ipv4(s)
    if s == "" then return true end -- automatic interface
    if not s:match("^%d+%.%d+%.%d+%.%d+$") then return false end
    for octet in s:gmatch("%d+") do
        if octet:match("^0%d") or tonumber(octet) > 255 then return false end
    end
    return true
end

function State.new(dispatch)
    return setmetatable({dispatch = dispatch, page = 1, focus = "protocol"}, State)
end

function State:select(page)
    self.page, self.focus = page, order[page][1]
    self.edit, self.error, self.demo = nil, nil, nil
end

function State:enabled(id, ignoreEdit)
    local s = self.view.status
    if id == "stop" or id == "close" then return true end
    -- Until the session is known, keep Stop and display settings available,
    -- but don't offer a demo, another Start, or a change of protocol/keys.
    if s.uncertain and id ~= "language" and id ~= "hud" and id ~= "corner" and
        id ~= "opacity" and id ~= "size" and id ~= "hideIdle" then return false end
    if self.edit and not ignoreEdit then return id == self.edit end
    if id == "start" then
        return s.ready and s.online and s.connected and s.zeroConfirmed and settings.startPhase(self.view.game, self.view.cfg.protocol)
            and not s.armed and not s.checkOnly and not s.focusWait and not s.revoking and not self.demo
    end
    if id == "checkServer" or id == "wave" then return false end
    if id == "scaleMax" and not self.view.cfg.manual then return false end
    if id == "ignoreOpen" then return s.online and self.view.cfg.protocol == 4 and not s.server and not s.armed end
    if id == "language" then return #settings.languages > 1 end
    if id == "server" then return s.server or not s.armed end
    if id == "menuKey" or id == "stopKey" then return not s.armed end
    if self.page == 4 then return true end
    if id == "limitA" or id == "limitB" then return true end
    if s.armed then return false end
    if id == "protocol" or id == "interfaces" or id == "port" or id == "ip" then
        return not s.server
    end
    if self.demo then return id == "demo" end
    return true
end

function State:range(id)
    local lo, hi, step = table.unpack(self.bounds[id])
    if id == "low" then hi = self.view.cfg.high end
    if id == "high" then lo = self.view.cfg.low end
    if (id == "limitA" or id == "limitB") and self.view.status.armed then hi = self.view.cfg[id] end
    return lo, hi, step
end

local function save(self, id, value)
    self.edit, self.error = nil, nil
    if self.view.cfg[id] ~= value then self.dispatch("set", id, value) end
end

local function commit(self)
    local id, text = self.edit, self.buf
    if id == "ip" then
        if ipv4(text) then return save(self, id, text) end
        self.error = i18n.text(self.view.cfg.language, labels, "invalidIP")
    else
        local n = tonumber(text)
        local lo, hi = self:range(id)
        if n and n >= lo and n <= hi then return save(self, id, n) end
        self.error = i18n.text(self.view.cfg.language, labels, "invalidNumber", lo, hi)
    end
end

function State:activate(id, step, slider)
    if not self:enabled(id) then return end
    if id == "stop" or id == "close" then
        self:select(self.page)
        return self.dispatch(id)
    end
    if self.edit then
        if not step and not slider then commit(self) end
        return
    end
    self.focus = id
    local cfg, s = self.view.cfg, self.view.status
    if self.bounds[id] or id == "ip" then
        if self.bounds[id] and (step or slider) then
            local lo, hi, dx = self:range(id)
            local n = slider or (cfg[id] + step * dx)
            save(self, id, math.min(hi, math.max(lo, n)))
        elseif not step then
            self.edit, self.buf, self.replace = id, tostring(cfg[id]), true
        end
    elseif id == "ignoreOpen" then
        self.ignoreOpen = not self.ignoreOpen
    elseif id == "language" then
        local ids = {}
        for i, option in ipairs(settings.languages) do ids[i] = option.id end
        save(self, id, cycle(ids, settings.language(cfg.language).id, step or 1))
    elseif id == "interfaces" then
        local ips = {""}
        for _, ip in ipairs(s.ips or {}) do ips[#ips + 1] = ip end
        save(self, "ip", cycle(ips, cfg.ip, step or 1))
    elseif id == "menuKey" or id == "stopKey" then
        local keys = {}
        local taken = id == "menuKey" and cfg.stopKey or cfg.menuKey
        for i = 1, 12 do
            if "F" .. i ~= taken then keys[#keys + 1] = "F" .. i end
        end
        save(self, id, cycle(keys, cfg[id], step or 1))
    elseif choices[id] then save(self, id, cycle(choices[id], cfg[id], step or 1))
    elseif type(cfg[id]) == "boolean" then save(self, id, not cfg[id])
    elseif not step then
        if id == "demo" then
            if self.demo then self.demo = nil else self.demo = self.now end
        elseif id == "server" then
            self.dispatch(s.server and "closeServer" or self.ignoreOpen and cfg.protocol == 4 and "openUnloaded" or "openServer")
            self.ignoreOpen = false
        elseif id == "refresh" or id == "start" then self.dispatch(id) end
    end
end

function State:update(view, now)
    self.view, self.now = view, now
    -- One server lifetime only. Never save a relaxed check in settings.ini.
    if view.status.server or view.cfg.protocol ~= 4 or not view.status.online then self.ignoreOpen = false end
    if self.demo and (view.status.armed or view.status.uncertain or now - self.demo >= view.cfg.duration) then self.demo = nil end
    if self.edit and not self:enabled(self.edit, true) then self.edit, self.error = nil, nil end
end

function State:key(key)
    if not self.view then return false end
    if key == "ESCAPE" then
        if not self.edit then return false end
        self.edit, self.error = nil, nil
    elseif key == "TAB" then self:select(self.page % #order + 1)
    elseif key == "RETURN" then self:activate(self.focus)
    elseif self.edit then
        local c = digits[key]
        if self.edit == "ip" and (key == "PERIOD" or key == "DECIMAL") then c = "." end
        if key == "BACK_SPACE" then
            self.buf = self.buf:sub(1, -2)
        elseif c then
            if self.replace then self.buf = "" end
            if #self.buf < (self.edit == "ip" and 15 or 5) then self.buf = self.buf .. c end
        else return false end
        self.replace, self.error = false, nil
    elseif key == "UP" or key == "DOWN" then
        local ids = self.page == 2 and self.view.cfg.manual and manualOrder or order[self.page]
        self.focus = cycle(ids, self.focus, key == "UP" and -1 or 1)
    elseif key == "LEFT" or key == "RIGHT" then
        self:activate(self.focus, key == "LEFT" and -1 or 1)
    else return false end
    return true
end

return State
