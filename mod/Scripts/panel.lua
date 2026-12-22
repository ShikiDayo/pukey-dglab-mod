local State = require("panel_state")
local Layer = require("panel_umg")
local preferences = require("settings")
local i18n = require("i18n")
local labels = require("panel_i18n")
local C = Layer.ink
local Panel = {}
Panel.__index = Panel

local function val(n) return type(n) == "number" and n >= 0 and ("%g"):format(n) or "—" end
local function short(s, limit)
    s = tostring(s or ""):gsub("%c", " ")
    local pos = utf8.offset(s, limit + 1)
    return pos and s:sub(1, pos - 1) .. "…" or s
end

-- Explicit line breaks also work on TextBlocks that lack SetAutoWrapText.
-- Keep words together and allow a break between full-width CJK characters.
local function wrap(text, width)
    local rows, row, size = {}, "", 0
    for word in text:gmatch("%S+") do
        local space = size > 0 and 1 or 0
        local n = utf8.len(word)
        if size + space + n > width and size > 0 then
            rows[#rows + 1], row, size, space = row, "", 0, 0
        end
        if space > 0 then row, size = row .. " ", size + 1 end
        for _, ch in utf8.codes(word) do
            local units = ch >= 0x2e80 and 2 or 1
            if size + units > width then rows[#rows + 1], row, size = row, "", 0 end
            row, size = row .. utf8.char(ch), size + units
        end
    end
    rows[#rows + 1] = row
    return table.concat(rows, "\n")
end

local function stopText(t, code)
    if not code or code == "" then return "" end
    local channel, action, reason, proof = code:match("^V4 ([AB]) t([047]) (%l+) proof=(%l+)$")
    if channel and (proof == "true" or proof == "false") and
        (reason == "cancelled" or reason == "cleared" or reason == "replaced" and action == "7") then
        local key = action == "7" and reason == "cancelled" and "zeroCancelled" or reason
        return t("v4Reply", channel, t(key))
    end
    local key = "stop." .. code
    return t(labels[key] and key or "stopFallback")
end

local function phoneHere(s) return s.online and (s.connected or s.waiting) end
local function link(s)
    if not s.online then return s.standby and "localMode" or "offline" end
    if phoneHere(s) then return "connected" end
    return s.server and "connecting" or "serverOff"
end

local function waiting(s)
    if s.focusWait and not s.waiting then
        return s.gameWait and "unknown" or s.ipcWait and "delayed" or "focus"
    end
end

-- Never infer permission from a game sample, or transmission from permission.
-- V3 has no state field. The V4 bridge is authoritative even at target 0/0.
local function mode(view)
    local s, g = view.status, view.game
    if s.uncertain then return "uncertain", C.gold end
    if s.revoking or s.state == "blocked" then return "blocked", C.gold end
    if not (s.online and s.armed) then return "off", C.gray end
    local active = s.state == "active" or not s.state and (g.phase == "playing" or (s.seconds or 0) > 0)
    if active and not (s.focusWait or s.holding) then return "sending", C.rose end
    return "on", C.mint
end

local function condition(view, control)
    local s, game = view.status, view.game
    if s.uncertain then return "mayResume" end
    if s.revoking then return "stopping" end
    if s.state == "blocked" then return "outputBlocked" end
    if s.waiting or s.state == "await-device" then return "waitDevice" end
    if s.state == "await-zero" then return "waitZero" end
    if waiting(s) then return waiting(s) end
    if s.armed and game.phase == "unknown" then return "unknown" end
    if control == "sending" then return game.outcome or game.phase end
    if control == "on" then return s.state == "await-game" and "waitGame" or "waitRound" end
    if view.trial then return "simulation" end
    if game.preview then return "unverified" end
    if game.phase == "unknown" then return "unknown" end
    if game.phase == "playing" and not game.outcome then return "calcOnly" end
    return "notStarted"
end

local function timer(t, s, trial)
    if s.focusWait or s.revoking or s.uncertain then return end
    local seconds = s.online and s.armed and s.seconds or trial and trial.seconds
    if seconds and seconds > 0 then return t("seconds", ("%.1f"):format(seconds)) end
end

local function level(game, cfg)
    local scale = game.preview or game
    if not scale.max or scale.max <= 0 or not scale.current or scale.current < 0 then return 0 end
    local r = math.min(1, scale.current / (cfg.manual and cfg.scaleMax or scale.max))
    return r, ("%s / %s  ·  %d%%"):format(val(scale.current), val(scale.max), math.floor(100 * r + .5))
end

-- preview() uses zero as a safe fallback. Do not present missing inputs as
-- measured zero, or a stale command as proof of the new waiting state.
local function calculated(view, ch)
    local s, g = view.status, view.game
    if s.focusWait or s.revoking or s.waiting or s.holding or s.uncertain then return "—" end
    if s.connected and val(s["phone" .. ch]) == "—" then return "—" end
    if not view.trial then
        local _, reading = level(g, view.cfg)
        if not reading or g.phase == "unknown" and not g.preview then return "—" end
    end
    return val(view["preview" .. ch])
end

local function sent(view, ch, control)
    local s = view.status
    if not (s.online and s.connected) or s.revoking or s.uncertain then return "—" end
    if control ~= "sending" and not s.zeroConfirmed then return "—" end
    return val(s["sent" .. ch])
end

local function hud(ui, view, t)
    local cfg, s, game = view.cfg, view.status, view.game
    local control, color = mode(view)
    local detail = condition(view, control)
    local tx = cfg.corner:sub(2) == "r" and 1 or 0
    local ty = cfg.corner:sub(1, 1) == "b" and 1 or 0
    ui:position(tx, ty, cfg.size)
    ui:rect("bg", 0, 0, 360, 126, C.night, 14, cfg.opacity / 100)
    ui:rect("accent", 0, 15, 4, 96, color, 2)
    ui:text("mode", 18, 8, 134, 27, 11, t(control), color, false, true)
    ui:text("link", 158, 8, 193, 27, 11, t(link(s)), phoneHere(s) and C.mint or C.text, true)
    local session = s.online and s.armed or s.uncertain
    local label = s.uncertain and s.revoking and "stopPending" or session and "sent" or "calculated"
    ui:text("label", 18, 37, 116, 38, 12, t(label), C.text)
    for i, ch in ipairs({"A", "B"}) do
        local x, id = 144 + (i - 1) * 102, ch:lower()
        local value = session and sent(view, ch, control) or calculated(view, ch)
        ui:rect(id .. "bg", x, 37, 96, 37, C.night, 8, .42)
        ui:text(id, x, 37, 96, 37, 16, ch .. "  " .. value, i == 1 and C.rose or C.mint, true, true)
    end
    local r, reading = level(game, cfg)
    if view.trial then r = view.trial.percent / 100 end
    if s.focusWait or s.uncertain then r = 0 end
    ui:rect("track", 18, 81, 324, 5, C.field, 2)
    ui:rect("level", 18, 81, r * 324, 5, C.rose, 2)
    local remaining = timer(t, s, view.trial)
    local caption = t(detail)
    if remaining then
        caption = t(game.outcome or "loss") .. "  ·  " .. remaining
    elseif detail == "calcOnly" or detail == "playing" or detail == "notStarted" then
        if game.outcome then caption = t(game.outcome)
        elseif game.phase == "playing" then caption = reading and t("intoxication") .. "  " .. reading or t("unknown")
        else caption = t(game.phase) end
    end
    ui:text("phase", 18, 88, 245, 31, 11, caption, C.text)
    ui:text("stop", 264, 88, 90, 31, 11, cfg.stopKey .. "  " .. t("stop"), C.rose, true, true)
end

local function control(page, state, id, x, y, w, text, sliderWidth, fill)
    local focused = id == state.focus
    local enabled = state:enabled(id)
    if sliderWidth then
        page:slider(id, x, y, sliderWidth, state.bounds[id], state.view.cfg[id], enabled and not state.edit)
        x, w = x + sliderWidth + 12, w - sliderWidth - 12
    end
    if state.edit == id then
        text = state.buf .. "_"
        -- The cursor already marks the compact limit field. Leave room for
        -- all five input digits, including invalid values before validation.
        if id == "limitA" or id == "limitB" then focused, fill = false, C.focus end
    end
    page:button(id, x, y, w, 38, text, enabled, focused, enabled and fill or nil)
end

local function row(page, state, id, y, caption, text, sliderWidth)
    page:text(id .. "_name", 48, y, 170, 38, 13, caption, C.muted)
    control(page, state, id, 222, y, 306, text, sliderWidth)
end

local function pairing(page, c, s, t, detail, message)
    local present = s.server and phoneHere(s)
    local path = s.online and s.server and not present and s.qr ~= "" and s.qr or nil
    page:rect("card", 552, 145, 288, 342, C.night, 14)
    page:rect("paper", 569, 157, 254, 254, path and C.white or C.field, 8)
    local ok = page:qr(path, 574, 162, 244)
    local title, hint, reason, limits = "Socket V" .. c.protocol, t("qrHere"), "", ""
    local color = C.rose
    if present then
        title, color = s.connected and "Coyote 3.0" or t("connected"), s.connected and C.mint or C.gold
        hint = not s.armed and s.zeroConfirmed and not s.revoking and not s.focusWait and t("zero") or t(detail)
        if s.waiting or s.state == "blocked" then
            reason = wrap(message ~= "" and message or t("waitDevice"), 23)
        elseif s.connected then
            reason = t("appLimit")
            limits = "A  " .. val(s.phoneA) .. "  ·  B  " .. val(s.phoneB)
        end
    elseif path then title, hint = "", ok and "" or t("qrError")
    elseif s.server then hint = t("qrWait") end
    page:text("device", 573, 174, 246, 40, 15, title, color, true, true)
    page:text("hint", 573, 218, 246, 36, 11, hint, path and C.night or C.text, true, true)
    page:text("detail", 576, 256, 240, 104, 11, reason, s.connected and C.muted or C.gold, true, true)
    page:text("caps", 573, 362, 246, 36, 12, limits, C.text, true, true)
    local ip = c.ip ~= "" and c.ip or s.ip
    if s.server then ip = s.ip end
    local addr = ip and ip ~= "" and ip .. ":" .. c.port or "—"
    page:text("address", 553, 414, 286, 26, 12, addr, C.text, true, true)
    page:text("phone", 553, 440, 286, 22, 11, present and "Socket V" .. c.protocol or t("private"), C.muted, true)
    page:text("connections", 553, 462, 286, 21, 10, t("connections", val(s.online and s.connections)), C.muted, true)
end

local function connection(page, state, t, detail, message)
    local c, s = state.view.cfg, state.view.status
    row(page, state, "protocol", 155, t("protocol"), "Socket V" .. c.protocol)
    local selected = c.ip == "" and (t("auto") .. "   ·   IPv4: " .. #s.ips) or c.ip
    row(page, state, "interfaces", 208, t("adapter"), "‹   " .. selected .. "   ›")
    row(page, state, "ip", 261, t("customIP"), c.ip ~= "" and c.ip or t("enterIP"))
    page:text("port_name", 48, 314, 170, 38, 13, t("port"), C.muted)
    control(page, state, "port", 222, 314, 112, tostring(c.port))
    control(page, state, "refresh", 346, 314, 182, t("refresh"))
    page:rect("separator", 48, 371, 480, 2, C.field)
    control(page, state, "server", 48, 391, 480, t(s.server and "closeServer" or "openServer"))
    local tip = (s.ignoreOpen or state.ignoreOpen) and t("ignoreOpenOn")
        or c.protocol == 3 and t("v3") or s.server and t("serverLock") or t("private")
    page:text("tip", 48, 441, 480, 34, 11, tip, C.gold)
    pairing(page, c, s, t, detail, message)
end

local columns = {"channel", "modLimit", "appLimitColumn", "effectiveColumn", "calculated", "sent"}
local colX = {48, 113, 424, 520, 625, 720, 840}
local function limits(page, state, t)
    local view = state.view
    local c, game, s = view.cfg, view.game, view.status
    local r, reading = level(game, c)
    if s.focusWait then r, reading = 0, nil end
    page:rect("gameArea", 38, 139, 812, 77, C.night, 11)
    page:text("level", 55, 144, 476, 39, 16, t("intoxication") .. "   " .. (reading or "—"), C.text, false, true)
    local info = game.preview and t("unverified") or t(game.phase)
    if game.phase == "playing" then info = t("round", val(game.round)) end
    if waiting(s) then info = t(waiting(s)) end
    page:text("phase", 537, 144, 298, 39, 13, info, (s.focusWait or game.preview) and C.gold or C.mint, true)
    page:rect("track", 55, 193, 778, 7, C.field, 4)
    page:rect("fill", 55, 193, r * 778, 7, C.rose, 4)

    page:rect("scaleArea", 38, 224, 812, 94, C.night, 11)
    local scaleY = c.manual and 231 or 252
    page:text("scale", 55, scaleY, 205, 38, 13, t("scale"), C.muted)
    control(page, state, "manual", 265, scaleY, 175, t(c.manual and "manualScale" or "gameScale"))
    if c.manual then
        page:rect("branch", 65, 272, 2, 20, C.wine)
        page:rect("branchEnd", 65, 290, 15, 2, C.wine)
        page:text("max", 90, 273, 170, 38, 13, t("maximum"), C.muted)
        control(page, state, "scaleMax", 265, 273, 175, tostring(c.scaleMax))
    end
    local issue = s.focusWait and s.armed and "noReplay" or game.preview and "unverified" or game.phase == "playing" and not reading and "unknown"
    local code = game.phase == "unknown" and game.reason and t("code", short(game.reason, 32)) or ""
    page:rect("separator", 463, 236, 2, 70, (issue or code ~= "") and C.field or C.clear)
    page:text("issue", 480, 240, 350, 29, 12, issue and t(issue) or "", C.gold)
    page:text("reason", 480, 271, 350, 29, 11, code, C.muted)

    page:rect("channelArea", 38, 326, 812, 161, C.night, 11)
    for i, key in ipairs(columns) do
        page:text("col" .. i, colX[i], 327, colX[i+1] - colX[i], 42, 11, t(key), i == 5 and C.mint or C.muted, true)
    end
    page:rect("rule", 53, 370, 782, 2, C.field)
    for i, ch in ipairs({"A", "B"}) do
        local y = 374 + (i - 1) * 42
        local function cell(id, col, size, text, color, bold)
            page:text(ch .. id, colX[col], y, colX[col+1] - colX[col], 38, size, text, color, true, bold)
        end
        local function cap(id, col, n)
            -- UMG caches the font per node. A narrower label must not shrink
            -- the number when DG-LAB changes a limit during the session.
            cell(id, col, 13, n == 0 and "" or val(n), C.text)
            cell(id .. "Off", col, 11, n == 0 and t("off") or "", C.text)
        end
        cell("", 1, 17, ch, i == 1 and C.rose or C.mint, true)
        control(page, state, "limit" .. ch, 115, y, 300, tostring(c["limit" .. ch]), 212)
        local phone = s.online and s.connected and s["phone" .. ch]
        local allowed = type(phone) == "number" and phone >= 0 and preferences.channelCap(c, s, ch)
        cap("cap", 3, phone)
        cap("allowed", 4, allowed)
        cell("calc", 5, 16, calculated(view, ch), C.mint, true)
        cell("sent", 6, 16, sent(view, ch, mode(view)), C.text, true)
    end
    local tip = s.armed and (c.protocol == 4 and s.capA ~= nil and "capNote" or "limitNote") or "sentNote"
    page:text("tip", 55, 455, 778, 28, 11, t(tip), C.gold)
end

local function pattern(page, state, t)
    local cfg = state.view.cfg
    row(page, state, "loss", 155, t("when"), t(cfg.loss == "gameover" and "onlyGameover" or cfg.loss))
    row(page, state, "duration", 207, t("duration"), t("seconds", cfg.duration), 180)
    row(page, state, "interval", 259, t("interval"), t("millis", cfg.interval), 165)
    row(page, state, "low", 311, t("low"), cfg.low .. "%", 180)
    row(page, state, "high", 363, t("high"), cfg.high .. "%", 180)
    control(page, state, "demo", 48, 426, 480, t(state.demo and "endDemo" or "demo"))
    page:rect("card", 552, 152, 288, 326, C.night, 14)
    page:text("header", 564, 170, 264, 31, 13, t("simulation"), C.mint, true, true)
    local elapsed = state.demo and (state.now - state.demo) or 0
    local step = math.floor(elapsed * 1000 / cfg.interval)
    for i = 0, 7 do
        local x = 572 + 31 * i
        local height = (i % 2 == 0 and cfg.low or cfg.high) * 1.3
        page:rect("track" .. i, x, 228, 22, 130, C.field, 6)
        page:rect("bar" .. i, x, 358 - height, 22, height, state.demo and i == step % 8 and C.rose or C.wine, 6)
    end
    local value = step % 2 == 0 and cfg.low or cfg.high
    local v = state.demo and (value .. "%    ·    " .. t("seconds", ("%.1f"):format(cfg.duration - elapsed))) or (cfg.low .. "%   /   " .. cfg.high .. "%")
    page:text("level", 562, 372, 268, 42, 19, v, C.text, true, true)
    page:text("tip", 562, 426, 268, 27, 11, t("share"), C.muted, true)
end

local function settings(page, state, t)
    local c = state.view.cfg
    row(page, state, "hud", 155, t("hud"), t(c.hud and "on" or "off"))
    row(page, state, "corner", 207, t("corner"), t(c.corner))
    row(page, state, "opacity", 259, t("opacity"), c.opacity .. "%", 180)
    row(page, state, "size", 311, t("size"), c.size .. "%", 180)
    row(page, state, "hideIdle", 363, t("hideIdle"), t(c.hideIdle and "on" or "off"))
    page:rect("card", 552, 152, 288, 326, C.night, 14)
    page:text("keys", 570, 177, 253, 30, 14, t("keys"), C.rose, true, true)
    page:text("menu", 576, 232, 128, 38, 13, t("menu"), C.muted)
    page:text("stoplabel", 576, 284, 128, 38, 13, t("stop"), C.muted)
    control(page, state, "menuKey", 704, 232, 112, c.menuKey)
    control(page, state, "stopKey", 704, 284, 112, c.stopKey)
    page:text("hint", 559, 356, 274, 76, 11, wrap(t("stopHint"), 28), C.gold, true)
    page:text("tip", 48, 429, 480, 32, 11, t("hudHint"), C.muted)
end

local function advanced(page, state, t)
    local c, s = state.view.cfg, state.view.status
    local on = s.ignoreOpen or state.ignoreOpen
    page:text("languageLabel", 48, 159, 560, 38, 14, t("language"), C.text)
    control(page, state, "language", 638, 159, 200, preferences.language(c.language).name)
    page:rect("separator", 48, 222, 792, 2, C.field)
    page:text("diagnostics", 48, 242, 792, 36, 16, t("diagnostics"), C.rose, false, true)
    page:text("label", 48, 296, 560, 38, 14, t("ignoreOpen"), C.text)
    control(page, state, "ignoreOpen", 638, 296, 200, t(on and "on" or "off"), nil, on and C.wine or nil)
    page:text("info", 48, 350, 792, 32, 11, t("diagnosticNote"), C.muted)
    page:text("warn", 48, 389, 792, 32, 13, on and t("realCommandsShort") or "", C.gold, false, true)
    local tip = s.server and t("circuitLock") or c.protocol ~= 4 and t("onlyV4") or ""
    page:text("tip", 48, 441, 792, 25, 12, tip, C.text)
end

local screens = {connection, limits, pattern, settings, advanced}
local tabWidths = {170, 118, 155, 164, 197}
local function noChannels(view, t)
    local c, s = view.cfg, view.status
    if not (s.online and s.connected and s.zeroConfirmed) or s.ready or s.armed or s.checkOnly or s.focusWait or s.revoking then return end
    local modA, modB = c.limitA == 0, c.limitB == 0
    local appA, appB = s.phoneA == 0, s.phoneB == 0 -- -1 is unknown, not mute
    if modA and modB then return t(appA and appB and "bothZero" or "modZero") end
    if appA and appB then return t("appZero") end
    if modA and appB then return t("mixedZero", "A", "B") end
    if modB and appA then return t("mixedZero", "B", "A") end
end

local function currentReason(view, t, message)
    local c, s = view.cfg, view.status
    if s.uncertain and s.revoking then return t("stopUnconfirmed"), C.gold end
    if s.revoking then return t("stoppingWait"), C.gold end
    if s.waiting or s.state == "blocked" then
        return t("unavailable", message ~= "" and message or t("waitDevice")), C.gold
    end
    if s.checkOnly then return t("unavailable", t("zeroOnly")), C.gold end
    if s.online and s.connected and waiting(s) then
        if not s.armed then return t("unavailable", t(waiting(s))), C.gold end
        local reason = t(waiting(s))
        if s.waitWarning then reason = t("longWait", reason) end
        return reason .. "  ·  " .. t(s.zeroConfirmed and "zero" or "noProof"), C.gold
    end
    local blocked = noChannels(view, t)
    if blocked then return t("unavailable", blocked), C.gold end
    if s.connected and s.zeroConfirmed and not s.armed and not preferences.startPhase(view.game, c.protocol) then
        return t("unavailable", t("v3Phase")), C.gold
    end
    if s.ready and s.zeroConfirmed and c.protocol == 4 and (message == "" or message == t("connected")) then
        return t("ready"), C.gold
    end
    return message, C.text
end

local function menu(ui, state, title, t)
    local view = state.view
    local c, s = view.cfg, view.status
    ui:position(.5, .5, 90)
    ui:rect("bg", 0, 0, 888, 634, C.night, 22)
    ui:rect("mark", 26, 15, 5, 42, C.rose, 2)
    ui:text("name", 44, 5, 360, 36, 18, title, C.text, false, true)
    ui:text("about", 44, 41, 365, 23, 10, t("about"), C.muted)
    local modeKey, color = mode(view)
    local detail = condition(view, modeKey)
    local remaining = timer(t, s, view.trial)
    local desc = t(detail) .. (remaining and "  ·  " .. remaining or "")
    ui:text("mode", 413, 9, 124, 30, 12, t(modeKey), color, true, true)
    ui:text("link", 540, 9, 186, 30, 11, t(link(s)), phoneHere(s) and C.mint or C.muted, true)
    ui:text("condition", 413, 39, 313, 25, 11, desc, C.text, true)
    ui:button("close", 737, 17, 125, 42, t("close"), true)
    local x = 26
    for i, name in ipairs(state.tabs) do
        ui:button(i, x, 75, tabWidths[i], 43, t(name), true, false, i == state.page and C.wine or nil)
        x = x + tabWidths[i] + 8
    end
    ui:rect("body", 26, 129, 836, 367, C.card, 15)
    local message = i18n.message(c.language, s.message)
    local msg, ink = currentReason(view, t, message)
    if view.notice and view.notice ~= "" and not (s.uncertain and s.revoking) then msg, ink = view.notice, C.gold end
    local stopped = stopText(t, view.stopReason or s.stopReason)
    ui:text("notice", 30, 497, 830, 32, 11, state.error or msg, state.error and C.gold or ink)
    ui:text("lastStop", 30, 529, 830, 23, 11, stopped ~= "" and t("lastStop", stopped) or "", C.muted)
    ui:rect("keyFrame", 26, 557, 426, 60, C.faded, 10)
    ui:rect("keyInset", 28, 559, 422, 56, C.night, 8)
    ui:text("desc", 39, 561, 400, 26, 11, t("keyRow", c.menuKey), C.muted)
    ui:text("hint", 39, 587, 400, 26, 11, t(state.edit and "keyEdit" or "keyChange"), state.edit and C.gold or C.muted)
    local ready = state:enabled("start")
    ui:button("start", 465, 557, 168, 60, t("start"), ready, state.focus == "start", ready and C.wine or C.field)
    ui:button("stop", 645, 557, 217, 60, t("stopKey", c.stopKey), true, state.focus == "stop", C.danger)
    -- The custom maximum must disappear from both the canvas and its input queue.
    if ui.index ~= state.page or state.page == 2 and ui.manual ~= c.manual then
        ui:sheet()
        ui.index, ui.manual = state.page, c.manual
    end
    screens[state.page](ui.page, state, t, detail, message)
end

local function mouse(ui, state)
    local top = ui:poll()
    local body, number = ui.page:poll()
    if top == "stop" or top == "close" then state:activate(top)
    elseif type(top) == "number" then state:select(top)
    elseif body and ui.index == state.page then state:activate(body, nil, number)
    elseif top then state:activate(top) end
end

function Panel.new(title, dispatch)
    return setmetatable({title = title, state = State.new(dispatch)}, Panel)
end

function Panel:reset()
    local ui = self.ui
    self.ui = nil
    self.state:select(self.state.page)
    self.state.view = nil
    if ui then pcall(ui.destroy, ui) end
end

function Panel:key(key)
    if self.ui and not self.ui.hud then return self.state:key(key) end
    return false
end

local function frame(self, view)
    local c, s = view.cfg, view.status
    local showHUD = not view.open and c.hud and (not c.hideIdle or s.armed or s.uncertain or s.focusWait or s.revoking or s.waiting or s.state == "blocked" or s.state == "await-zero" or
        view.trial ~= nil or view.game.phase == "playing" or view.game.preview ~= nil)
    if not view.open and not showHUD then
        if self.ui then self:reset() end
        return
    end
    if self.ui and (self.ui.hud ~= showHUD or not self.ui:valid()) then self:reset() end
    local first = not self.ui
    if first then
        self.ui = Layer.create(showHUD, showHUD and 360 or 888, showHUD and 126 or 634)
        if not self.ui then return end
    end
    local function t(key, ...) return i18n.text(c.language, labels, key, ...) end
    local ui = self.ui
    if showHUD then hud(ui, view, t)
    else
        -- Only the local demo uses this clock. Real output timing comes from status.
        self.state:update(view, ui:time())
        if not first then mouse(ui, self.state) end
        menu(ui, self.state, self.title, t)
    end
    if first then ui:show() end
    if not showHUD then ui:cursor() end
end

function Panel:tick(view)
    local ok, err = pcall(frame, self, view)
    if not ok then self:reset(); error(err, 0) end
end

return Panel
