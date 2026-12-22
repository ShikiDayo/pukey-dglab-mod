-- The game never waits for a network operation or launches a shell.
local settings = require("settings")
local Link = {}
Link.__index = Link

-- Status is local, but only known codes and short counters belong in a log.
local stops = {}
for code in ([[stop lua-stop close ipc-expired ipc-invalid ipc-publish sample-timeout settings-change
    network-lost contact-change listener-error invalid-sample session-change round-reversal
    settings-or-limits result-reversal unknown-phase phone-disconnected phone-limits phone-timeout
    phone-protocol phone-zero phone-level phone-zero-timeout
    legacy-unconfirmed focus-lost]]):gmatch('%S+') do stops[code] = true end
local endings = {replaced=true,cleared=true,cancelled=true}
local states = {disconnected=true, ["await-device"]=true, ["await-zero"]=true, ready=true,
    ["await-game"]=true, active=true, blocked=true}
local function stopCode(text)
    if not text or text == "" or stops[text] then return text end
    local reason,proof = text:match('^V4 [AB] t[047] (%a+) proof=(%a+)$')
    if endings[reason] and (proof=='true' or proof=='false') then return text end
    return 'unknown'
end

local function diagnostic(text)
    if not text or #text > 1024 or text:find('[^%w =%-]') then return '' end
    for token in text:gmatch('%w+') do
        if #token > 16 or (#token > 10 and token:match('^%x+$')) then return '' end
    end
    return text
end

-- Display only. Losing a reply cannot prove that V4 disarmed. A Start may
-- already have reached the bridge even if its first armed reply never did.
local function mayResume(status,cfg)
    return status.uncertain or cfg.protocol == 4 and status.armed
end

local function offline(message,uncertain)
    return {online=false,server=false,connected=false,armed=false,ready=false,focusWait=false,ipcWait=false,
        gameWait=false,waitWarning=false,standby=message==nil,uncertain=uncertain,
        ip="",ips={},qr="",phoneA=-1,phoneB=-1,sentA=0,sentB=0,seconds=0,message=message or "Предпросмотр"}
end

local function parseStatus(dir,buf)
    if not buf or #buf > 8192 then return end
    local s = {}
    for key,value in buf:gmatch("(%w+)=([^\r\n]*)\n") do s[key] = value end
    if not s.session or #s.session ~= 32 or not s.session:match("^%x+$") or
        not s.turn or s.turn ~= s["end"] or not s.turn:match("^%d+$") or
        not s.epoch or not s.epoch:match("^%d+$") then return end
    s.turn = math.tointeger(s.turn)
    if not s.turn or s.turn < 1 then return end
    for _,k in ipairs({"connected","waiting","server","armed","holding","ready","checkOnly","ignoreOpen","zeroConfirmed"}) do
        if s[k] ~= "true" and s[k] ~= "false" then return end
        s[k] = s[k] == "true"
    end
    for _,k in ipairs({"focusWait","ipcWait","gameWait","waitWarning"}) do
        if s[k] ~= nil and s[k] ~= "true" and s[k] ~= "false" then return end
        s[k] = s[k] == "true"
    end
    if s.focusWait and (not s.server or s.checkOnly or s.ready or (s.armed and not s.holding)) then return end
    if (s.ipcWait or s.gameWait or s.waitWarning) and not (s.focusWait and s.armed) then return end
    if s.gameWait and not s.connected then return end
    if s.holding and not s.armed then return end
    if s.checkOnly and (s.ready or s.armed) then return end
    if s.ready and (not s.server or not s.connected or s.armed or not s.zeroConfirmed) then return end
    if s.ignoreOpen and (s.checkOnly or not s.server) then return end
    if s.waiting and (not s.server or s.connected or s.ready or s.armed or s.zeroConfirmed or s.qr ~= "") then return end
    if s.state == "" then s.state = nil end -- V3 (or an older bridge)
    if s.state and (not states[s.state] or (s.ready and s.state ~= "ready")) then return end
    for _,k in ipairs({"phoneA","phoneB","sentA","sentB","seconds"}) do
        local n = tonumber(s[k])
        if not n or n < -1 or n > 200 then return end
        s[k] = n
    end
    if s.gameWait then
        -- Wait cancels the pattern. Until the writer runs, the last sent
        -- levels may still be nonzero, but that status cannot carry proof.
        if s.seconds ~= 0 or not math.tointeger(s.sentA) or s.sentA < 0 or
                not math.tointeger(s.sentB) or s.sentB < 0 then return end
        if s.state == "await-zero" then
            if s.zeroConfirmed then return end
        elseif s.state ~= "await-game" or not s.zeroConfirmed or s.sentA ~= 0 or s.sentB ~= 0 then return end
    end
    if s.capA ~= nil or s.capB ~= nil then
        for _,ch in ipairs({"A","B"}) do
            local raw = s["cap"..ch]
            local n = raw and raw:match("^%d+$") and math.tointeger(raw)
            if not n or n > (s.connected and math.max(0,s["phone"..ch]) or 0) then return end
            s["cap"..ch] = n
        end
        if s.ready and s.capA == 0 and s.capB == 0 then return end
    end
    if not s.ips or not s.message or not s.ip or not s.qr then return end
    s.stopReason = stopCode(s.stopReason)
    s.diagnostic = diagnostic(s.diagnostic)
    s.connections = math.tointeger(s.connections or 0) or 0
    local ips = {}
    for ip in s.ips:gmatch("[%d.]+") do ips[#ips+1] = ip end
    s.ips = ips
    if s.qr ~= "" then
        if #s.qr ~= 41 or not s.qr:match("^pair%-%x+%.png$") then return end
        s.qr = dir .. s.qr
    end
    s.online,s.uncertain = true,nil -- uncertainty is local, never a mailbox flag
    return s
end

local function readStatus(dir)
    local file,_,code = io.open(dir.."status.txt","rb")
    if not file then return nil,code ~= 2 end -- absence during rename is not malformed IPC
    local buf = file:read(8193)
    file:close()
    local s = parseStatus(dir,buf)
    return s,not s
end

local function encode(status,c,g,phase,action)
    local noData = phase == "unknown"
    -- Keep the wave field for IPC compatibility, never request a custom wave.
    return ("%s %d %s %s %d %d %s %d %d %d %d %d %d %d %d %s %d %d %d %d end\n"):format(
        status.session,status.turn,action,c.ip ~= "" and c.ip or "auto",c.port,c.protocol,
        phase,g.round,noData and 0 or g.current,noData and 0 or g.max,c.limitA,c.limitB,c.manual and 1 or 0,c.scaleMax,
        0,c.loss,c.duration,c.interval,c.low,c.high)
end

local function entry(dir,name)
    local ok,fn = pcall(package.loadlib,dir.."RefluxLaunch.dll",name)
    if ok then return fn end
end

function Link.new(dir)
    -- This object survives map hooks and bridge standby. A new mod instance
    -- must retire the old pipe even if Lua has kept the DLL loaded.
    local begin = entry(dir,"reflux_begin")
    if begin then begin() end
    return setmetatable({dir=dir,status=offline(),misses=0,initialized=begin~=nil}, Link)
end

function Link:launch()
    if not self.launcher then
        local fn = self.initialized and entry(self.dir,"reflux_launch")
        if not fn then
            self.status = offline("Не удалось загрузить RefluxLaunch.dll",self.status.uncertain)
            return false
        end
        self.launcher = fn
    end
    self.launcher()
    -- The DLL is idempotent while a bridge is alive. An explicit retry from
    -- the menu must not erase the still-live session or the pending Stop.
    if self.active then return true end
    self.active = true
    self.session,self.turn = nil,nil
    self.idle = 0
    self.misses = 0
    self.lastExchange = nil
    self.status = offline("Запуск контроллера…")
    return true
end

function Link:standby(hidden)
    if not self.active then return end
    if hidden and self.status.online and not self.server and not self.urgent then
        self.idle = (self.idle or 0) + 1
        if self.idle >= 15 then
            self.status = offline()
            self.active = false -- bridge will exit on its own idle timeout
        end
    else self.idle = 0 end
end

function Link:revoke(action)
    if not self.urgent or (action == "closeServer" and self.urgent ~= action) then
        self.urgent = action
        self.revokeSession,self.revokeTurn = nil,nil
    end
    self.status.ready,self.status.revoking = false,true
end

function Link:send(s,cfg,g,phase,action)
    local sent,why = settings.replace(self.dir.."frame.txt",self.dir.."frame.tmp",encode(s,cfg,g,phase,action))
    if sent and self.urgent and self.revokeSession ~= s.session then
        self.revokeSession,self.revokeTurn = s.session,s.turn
    elseif not sent then
        self.status = offline("Ошибка записи снимка: "..tostring(why),mayResume(self.status,cfg))
        self:revoke("stop")
    end
    return sent
end

-- A ticket (including a failed/missing read) belongs to one game sample.
-- Do not attach this sample to a newer turn after Unreal or the UI stalls.
function Link:capture()
    if not self.active then return {} end
    local s,invalid = readStatus(self.dir)
    return {status=s,invalid=invalid}
end

function Link:step(ticket,cfg,g,action)
    if action == "closeServer" or action == "stop" then self:revoke(action) end
    if not self.active then return end
    local s,invalid = ticket.status,ticket.invalid
    local first = s and self.session ~= s.session
    local phase = g.phase
    local transition = self.phase ~= phase or self.round ~= g.round or phase == "playing" and self.max ~= g.max
    if not s or (not first and s.turn <= self.turn) then
        self.misses = self.misses + 1
        -- Bad IPC or an unsent settings edit must revoke. Silence isn't an
        -- error: the bridge pauses on its own if the lease runs out. Don't
        -- let a transition disappear if we saw it without a fresh challenge.
        if invalid or action == "tick" then self:revoke("stop") end
        if transition and self.server then self.gap = true end
        if s and self.urgent then self:send(s,cfg,g,phase,self.urgent)
        elseif s and self.gap then self:send(s,cfg,g,"unknown","tick") end
        if self.misses >= 5 then
            self.status = offline("Нет ответа контроллера. Проверьте права на запись",mayResume(self.status,cfg))
            if self.urgent then self:revoke(self.urgent) end
        end
        if self.misses >= 30 and not self.server and not self.urgent and not self.status.uncertain then self.active = false end
        return
    end
    local now = os.clock()
    s.misses = self.misses
    s.gapMS = self.lastExchange and math.floor((now-self.lastExchange)*1000+0.5)
    self.lastExchange,self.misses = now,0
    -- A rotated turn can arrive without reading our write. Do not overwrite
    -- a revocation with a tick until a later status actually shows it safe.
    if self.urgent and self.revokeSession == s.session and s.turn > self.revokeTurn and not s.armed and
            (self.urgent ~= "closeServer" or not s.server) then
        self.urgent,self.revokeSession,self.revokeTurn = nil,nil,nil
        -- No regular action was authorized while this latch was set.
        action = nil
    end
    if first or not s.armed or s.focusWait then self.gap = nil end
    if self.gap then
        phase = "unknown" -- only an acknowledged pause may clear a missed transition
        if action == "start" then action = nil end
    end
    if first then
        -- This can be a leftover file after a crash. Require a live round trip.
        self.status = offline("Проверка связи…",mayResume(self.status,cfg) or mayResume(s,cfg))
        action = self.urgent or "stop"
    else
        if action == "start" and (self.urgent or not self.status.ready or not s.ready or self.status.focusWait or s.focusWait or
                s.epoch ~= self.status.epoch or (cfg.protocol ~= 4 and transition) or
                not settings.startPhase(g,cfg.protocol)) then
            self:revoke("stop")
        end
        -- A fresh armed reply does not acknowledge a latched Stop. Keep
        -- the warning visible until we actually observe disarmament.
        if self.urgent and s.armed and self.status.uncertain then s.uncertain = true end
        self.status = s
    end
    -- Keep polling and classifying while the UI presents an offline view.
    self.server,self.waiting = s.server,s.armed and s.focusWait
    if self.urgent then self:revoke(self.urgent); action = self.urgent end
    if self:send(s,cfg,g,phase,action or "tick") then
        if action == "start" and cfg.protocol == 4 then
            -- The challenge describes the state *before* this click.
            s.uncertain,s.ready,s.zeroConfirmed = true,false,false
        end
        self.session,self.turn,self.round,self.phase,self.max = s.session,s.turn,g.round,phase,g.max
    end
end
return Link
