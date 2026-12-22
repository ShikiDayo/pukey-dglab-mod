local title = "PUKEY DG-LAB"
local source = debug.getinfo(1,"S").source:gsub("^@", ""):gsub("\\", "/")
local dir = source:match("^(.*)/Scripts/[^/]+$") or "ue4ss/Mods/PukeyDGLab"
dir = dir .. "/"
package.path = dir .. "Scripts/?.lua;" .. package.path

local settings = require("settings")
local i18n = require("i18n")
local function log(line) print("[" .. title .. "] " .. line .. "\n") end
local game = require("game").new(log)
local link = require("link").new(dir)
local panel
local cfgPath = dir .. "settings.ini"
local cfg,invalid = settings.load(cfgPath)
local function unknown(round)
    return {phase="unknown",round=round or 0,current=0,max=0,reason="reset"}
end
local view = {cfg=cfg,open=false,status=link.status,game=unknown(),notice="",previewA=0,previewB=0}
local tick,noticeUntil,noticeKey = 0,0,nil
local pending,urgent,loading = {},false,false
local mapGeneration = 0
local action,displayed,settingsChanged,currentTicket
local trial = {}
local lastCheck,lastDiagnostic,lastTransport
local transportIssues = {
    ["Тайм-аут WebSocket: нет pong"] = "no-pong",
    ["Тайм-аут WebSocket: нет pong или данных"] = "no-pong-or-data",
    ["Приложение закрыло соединение"] = "app-closed",
    ["Нетекстовое сообщение WebSocket"] = "non-text-frame",
    ["Обрыв соединения WebSocket"] = "socket-lost",
    ["Ошибка записи в сокет телефона"] = "socket-write",
    ["Телефон не подтвердил команду"] = "command-timeout",
    ["Телефон не завершил сопряжение"] = "pairing-timeout",
}
local function reportCheck(s)
    if s.online then
        if s.stopReason and s.stopReason ~= "" then
            if view.stopReason ~= s.stopReason then
                local timing = type(s.misses) == "number" and (" misses=%g"):format(s.misses) or ""
                if type(s.gapMS) == "number" then timing = timing .. (" gapMS=%g"):format(s.gapMS) end
                log("stop: " .. s.stopReason .. timing)
            end
            view.stopReason = s.stopReason
        elseif s.armed then
            -- An empty status from standby or a new bridge isn't a successful Start.
            view.stopReason = nil
        end
        if s.diagnostic ~= lastDiagnostic then
            if s.diagnostic and s.diagnostic ~= "" then log("diagnostic: " .. s.diagnostic) end
            lastDiagnostic = s.diagnostic
        end
    end
    local stage
    if s.server and cfg.protocol == 4 then
        local state = s.waiting and s.state or s.gameWait and "game-wait" or s.ipcWait and "ipc-wait" or s.focusWait and "focus-wait" or s.state or "waiting"
        if s.waitWarning then state = state .. " warning" end
        stage = (s.checkOnly and "check: " or s.ignoreOpen and "server (ignore 1): " or "server: ") .. state
    end
    if lastCheck ~= stage then
        log("V4 " .. (stage or (s.online and "closed" or "no-controller")))
        lastCheck = stage
    end
    local transport = s.online and s.server and not s.connected and not s.waiting and transportIssues[s.message] or nil
    if transport ~= lastTransport then
        if transport then log("transport: " .. transport) end
        lastTransport = transport
    end
end
local display = {hud=true,hideIdle=true,opacity=true,corner=true,size=true,menuKey=true,stopKey=true,language=true}

local function translateNotice()
    view.notice = noticeKey and i18n.notice(cfg.language,noticeKey,cfg.stopKey) or ""
end
local function notice(key)
    noticeKey,noticeUntil = key,tick+80
    translateNotice()
end
local function dispatch(cmd,k,v)
    if cmd == "close" then
        view.open = false
    elseif cmd == "set" then
        if not settings.set(cfg,k,v) then return notice("invalid") end
        if k == "language" or k == "stopKey" then translateNotice() end
        if not display[k] then
            if trial.since then trial.done = true end
            -- Publish on this tick even between samples. If a prior Start
            -- is still waiting in the mailbox, Link must supersede it.
            settingsChanged = true
            if action == "start" then
                action = nil
                notice("changed")
            end
            link.status.ready = false
        end
        if not settings.save(cfgPath,cfg) then notice("save") end
    elseif cmd == "stop" or cmd == "closeServer" then
        if trial.since then trial.done = true end
        if cmd == "closeServer" or action ~= "closeServer" then action = cmd end
    elseif not action and not urgent and not link.urgent then
        if not link.status.online then
            if not link.active or link.misses >= 30 then link:launch() end
            notice("wait")
        elseif cmd == "start" then
            if view.open and displayed and displayed.ready and link.status.ready and
                    not displayed.focusWait and not link.status.focusWait and
                    displayed.epoch == link.status.epoch and displayed.session == link.status.session and
                    settings.startPhase(view.game,cfg.protocol) then
                action = cmd
                if cfg.protocol == 4 then notice("resume") end
            end
        elseif cmd == "openServer" or cmd == "openUnloaded" or cmd == "checkServer" or cmd == "refresh" then action = cmd end
    end
end
panel = require("panel").new(title, dispatch)

-- UE4SS key callbacks do not touch Unreal objects. Stop has a separate latch:
-- neither key repeat nor a full queue can replace it with a menu event.
local function bind(key,name)
    if not Key[key] then return end
    RegisterKeyBind(Key[key],function()
        if name == cfg.stopKey then urgent = true
        elseif #pending < 24 and (view.open or name == cfg.menuKey) then pending[#pending+1] = name end
    end)
end
for i = 1,12 do bind("F"..i,"F"..i) end
for _,k in ipairs({"LEFT","RIGHT","UP","DOWN"}) do bind(k.."_ARROW",k) end
for _,k in ipairs({"ZERO","ONE","TWO","THREE","FOUR","FIVE","SIX","SEVEN","EIGHT","NINE"}) do
    bind(k,k); bind("NUM_"..k,"NUM_"..k)
end
for _,k in ipairs({"TAB","RETURN","ESCAPE","DECIMAL"}) do bind(k,k) end
bind("BACKSPACE","BACK_SPACE")
bind("OEM_PERIOD","PERIOD")

local function input()
    local queue = pending
    pending = {}
    if urgent then action = action == "closeServer" and action or "stop"; return end
    for _,k in ipairs(queue) do
        if k == cfg.menuKey then
            view.open = not view.open
            if view.open and (not link.active or link.misses >= 30) then link:launch() end
            if view.open and invalid then notice("reset"); invalid = false end
        elseif view.open then
            local consumed = panel:key(k)
            if k == "ESCAPE" and not consumed then view.open = false end
        end
    end
end

local function interrupt(failed)
    mapGeneration = mapGeneration + 1
    local request = action == "closeServer" and action or (failed or urgent or action == "stop") and "stop"
        or settingsChanged and "tick" or (action == "start" and cfg.protocol == 4) and "start" or nil
    -- A map change can interrupt sampling or painting. A V4 click may still
    -- authorize waiting at zero, never on a fresher turn than the captured one.
    local ticket = request == "start" and currentTicket or nil
    currentTicket = nil
    pending,action,urgent = {},nil,false
    displayed,settingsChanged = nil,nil
    trial,view.trial = {},nil
    view.game,view.open = unknown(view.game.round),false
    pcall(function() link:step(ticket or link:capture(),cfg,view.game,request) end)
    pcall(panel.reset,panel)
    pcall(game.reset,game)
end
local pre = pcall(RegisterLoadMapPreHook,function()
    loading = true
    interrupt()
end)
RegisterLoadMapPostHook(function()
    if not pre then interrupt() end
    loading = false
end)

local function collect(generation)
    local ticket = link:capture()
    currentTicket = ticket
    local s = ticket and ticket.status
    local waiting = link.waiting == true
    -- Use the same freshness rule as Link:step. A missed or reused challenge
    -- cannot clear the continuity guard before we classify the new game data.
    if s and (s.session ~= link.session or not link.turn or s.turn > link.turn) then
        waiting = s.armed and s.focusWait
    end
    local g = game:sample(waiting)
    if loading or generation ~= mapGeneration then return end
    view.game = g
    return ticket
end

local function update()
    tick = tick + 1
    if loading then
        if urgent then
            link:revoke("stop")
            urgent = false
        end
        if link.urgent then link:step(link:capture(),cfg,view.game) end
        return
    end
    if noticeKey and tick > noticeUntil then notice(nil) end
    local generation = mapGeneration
    input()
    if loading or generation ~= mapGeneration then return end
    local sample = tick % 2 == 0
    local ticket
    if sample then
        ticket = collect(generation)
        if not ticket then return end
    end
    view.status = link.status
    local previous = view.trial
    view.trial = settings.trial(trial,cfg,view.game,view.status,urgent or link.urgent or action == "stop" or action == "closeServer")
    if view.trial and not previous then log("visual pattern start round="..view.game.round.." outcome="..view.game.outcome)
    elseif previous and not view.trial then
        log(("visual pattern stop round=%d phase=%s reason=%s remaining=%.2f"):format(
            view.game.round,view.game.phase,view.game.reason,previous.seconds))
    end
    view.previewA,view.previewB = settings.preview(cfg,view.game,view.status,view.trial)
    panel:tick(view)
    if loading or generation ~= mapGeneration then return end
    displayed = view.open and view.status or nil
    if settingsChanged then
        action,settingsChanged = action or "tick",nil
    end
    if sample or action or urgent then
        if not sample then
            ticket = collect(generation)
            if not ticket then return end
        end
        if urgent then action,urgent = action == "closeServer" and action or "stop",false end
        link:step(ticket,cfg,view.game,action)
        currentTicket = nil
        if noticeKey == "resume" and (link.status.revoking or not link.status.online or
                (action ~= "start" and not link.status.armed)) then notice(nil) end
        reportCheck(link.status)
        link:standby(not view.open and not action)
        view.status = link.status
        action = nil
    end
end

game:install()
local lastError
LoopInGameThreadWithDelay(50,function()
    local ok,err = pcall(update)
    if not ok then
        interrupt(true)
        notice("error")
        if lastError ~= err then
            log("interface/telemetry error; output stopped")
            lastError = err
        end
    end
    return false
end)
log("loaded; menu="..cfg.menuKey.." stop="..cfg.stopKey.."; output disabled")
