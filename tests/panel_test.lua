-- Offline UE4SS/UMG contract test. No files, controller, game or network access.
package.path = "mod/Scripts/?.lua;" .. package.path
local settings = require("settings")
local Panel = require("panel")
local ink = require("panel_umg").ink
local i18n = require("i18n")
local strings = require("panel_i18n")
for key, translations in pairs(strings) do
    assert(#translations == 3, key)
    for i, lang in ipairs({"en", "ru", "zh"}) do
        local text = i18n.text(lang, strings, key)
        assert(text == translations[i] and text ~= "" and utf8.len(text), key)
        assert(lang == "ru" or not text:find("[\208\209]"), key)
    end
end

local UE = {}
local made, imports, time = 0, 0, 100
local function widget(kind)
    made = made + 1
    return setmetatable({kind = kind, WidgetStyle = {}, Font = {}, Background = {OutlineSettings = {}}}, {__index = UE})
end
function UE:IsValid() return not self.dead end
function UE:Create(pc, class, owner)
    assert(pc == owner and class.kind == "/Script/CommonUI.CommonUserWidget")
    return widget("Host")
end
function UE:AddChildToCanvas(item)
    assert(self.kind == "/Script/UMG.CanvasPanel")
    item.slot = widget("slot")
    return item.slot
end
function UE:AddToViewport(z) self.z = z end
function UE:IsInViewport() return self.z ~= nil end
function UE:RemoveFromParent() self.z = nil; self.removed = true end
function UE:GetViewportSize() return {X = 1024, Y = 768} end
function UE:GetViewportScale() return 1.5 end
function UE:GetRealTimeSeconds() return time end
function UE:SetInputMode_GameAndUIEx(pc) pc.mode = "UI" end
function UE:SetInputMode_GameOnly(pc) pc.mode = "game" end
function UE:IsChecked() return self.IsCheckedFlag end
function UE:SetIsChecked(v) self.IsCheckedFlag = v end
function UE:IsHovered() return false end
function UE:GetValue() return self.Value end
function UE:ImportFileAsTexture2D(_, path)
    imports = imports + 1
    if path == "bad.png" then error("invalid texture") end
    assert(path:match("%.png$"))
    return widget("Texture2D")
end
for name in ("Padding Visibility Content Position Size Anchors Alignment RenderScale RenderTransformPivot " ..
    "BrushColor Brush Font Text ColorAndOpacity VerticalAlignment Justification BrushFromTexture IsEnabled " ..
    "MaxValue MinValue Value StepSize SliderBarColor SliderHandleColor IgnoreLookInput IgnoreMoveInput ShadowOffset ShadowColorAndOpacity"):gmatch("%w+") do
    UE["Set" .. name] = function(self, value) self[name] = value end
end
local pc = widget("pc")
local player = widget("lp")
player.PlayerController = pc
function FindFirstOf(name) assert(name == "LocalPlayer"); return player end
function StaticFindObject(name) return widget(name) end
function StaticConstructObject(class, tree) assert(tree:IsValid()); return widget(class.kind) end
function FName(s) return s end
function FText(s) assert(type(s) == "string" and utf8.len(s)); return s end

local cfg = settings.defaults()
assert(cfg.language == "en" and settings.set(cfg, "language", "ru"))
local status = {online = true, server = false, connected = false, armed = false, ready = false,
    ips = {"192.0.2.1", "192.0.2.2"}, ip = "", qr = "", phoneA = -1, phoneB = -1,
    sentA = 0, sentB = 0, seconds = 0, message = "Проверка", connections = 0}
local game = {phase = "playing", round = 2, current = 5, max = 10, reason = "active"}
local view = {cfg = cfg, open = false, game = game, status = status, previewA = 20, previewB = 10, notice = ""}
local events = {}
local panel = Panel.new("PUKEY DG-LAB", function(cmd, key, value)
    if cmd == "set" then
        assert(cfg[key] ~= value, "panel mutated cfg directly")
        assert(settings.set(cfg, key, value), "invalid setting: " .. key)
    elseif cmd == "close" then view.open = false end
    events[#events + 1] = cmd
end)
local function tick() panel:tick(view) end
local function keys(seq)
    for k in seq:gmatch("%S+") do assert(panel:key(k), k) end
    tick()
end
local function click(id, defer)
    local node = assert(panel.ui.buttons[id] or panel.ui.page.buttons[id], id)
    node.control:SetIsChecked(true)
    if not defer then tick() end
end
local function drag(id, value)
    panel.ui.page.sliders[id].control:SetValue(value)
    tick()
end
local function text(id) return panel.ui.page.nodes[id].label.Text end
local function header(id) return panel.ui.nodes[id].label.Text end

-- All hit targets are in the same transformed canvas as their labels. The UE
-- mock cannot measure glyphs, but can detect overlapping/misaligned hitboxes.
local function checkGeometry()
    local ui = panel.ui
    local boxes = {}
    for _, layer in ipairs({ui, ui.page}) do
        for _, group in ipairs({layer.buttons, layer.sliders}) do
            for id, n in pairs(group) do
                local slot = n.control.slot
                local x, y = slot.Position.X, slot.Position.Y
                local right, bottom = x + slot.Size.X, y + slot.Size.Y
                assert(x >= 0 and y >= 0 and right <= ui.width and bottom <= ui.height, id)
                assert(not n.label or n.control.Content == n.box and n.box.Content == n.label, id)
                for _, other in ipairs(boxes) do
                    assert(right <= other.x or x >= other.right or bottom <= other.y or y >= other.bottom, id)
                end
                boxes[#boxes + 1] = {x=x, y=y, right=right, bottom=bottom}
            end
        end
    end
    assert(ui.nodes.keyFrame and ui.nodes.keyInset and ui.nodes.lastStop and ui.nodes.notice)
end

-- Missing local player, first open, release of game input on teardown.
local initial = made
tick()
assert(made == initial and not panel:key("TAB"))
view.open, player.dead = true, true
tick(); assert(not panel.ui)
player.dead = false
tick(); assert(pc.mode == "UI" and pc.bShowMouseCursor and pc.IgnoreLookInput and pc.IgnoreMoveInput)
pc.bShowMouseCursor = false; tick(); assert(pc.bShowMouseCursor)
assert(panel.ui.scale * 888 <= 1024 / 1.5 and panel.ui.scale * 634 <= 768 / 1.5)
assert(math.abs(panel.ui.scale - 768 / 1.5 / 750 * .9) < .00001)
assert(header("name") == "PUKEY DG-LAB" and header("about"):find("Неофициальный"))
assert(header("link") == "Сервер выключен" and header("mode") == "Выключено" and panel.ui.nodes.mode.color == ink.gray)
assert(header("condition") == "Только расчёт" and panel.ui.buttons[2].text == "Лимиты")
checkGeometry()
assert(not panel:key("ESCAPE"))
click("start"); assert(#events == 0)
keys("RIGHT DOWN RIGHT")
assert(cfg.protocol == 3 and cfg.ip == status.ips[1])
click("interfaces"); assert(cfg.ip == status.ips[2])
click("interfaces"); assert(cfg.ip == "")
keys("DOWN RETURN TWO FIVE SIX PERIOD ONE PERIOD ONE PERIOD ONE RETURN")
assert(panel.state.edit == "ip" and panel.state.error and cfg.ip == "")
keys("ESCAPE RETURN ONE NUM_NINE TWO DECIMAL ZERO PERIOD TWO PERIOD FIVE RETURN")
assert(cfg.ip == "192.0.2.5")
click("ip"); keys("BACK_SPACE NUM_NINE RETURN"); assert(cfg.ip == "192.0.2.9")
click("port"); keys("ZERO RETURN"); assert(panel.state.error and cfg.port == 8877)
keys("ESCAPE RETURN SIX FIVE FIVE THREE SIX RETURN"); assert(panel.state.error)
keys("BACK_SPACE FIVE RETURN"); assert(cfg.port == 65535)
assert(not panel.ui.page.buttons.wave and not panel.state:enabled("wave"))
assert(not panel.ui.page.buttons.checkServer and not panel.state:enabled("checkServer"))
assert(panel.ui.page.buttons.server.control.slot.Size.X == 480)
keys("DOWN DOWN"); assert(panel.state.focus == "server")
click("refresh"); assert(events[#events] == "refresh")
click("server"); assert(events[#events] == "openServer")

-- Only import the current session QR. A failed import must not retain an old image.
status.server, status.ip, status.qr = true, cfg.ip, "one.png"
tick(); local image = assert(panel.ui.page.image)
assert(not panel.ui.page.nodes.sameLink)
assert(text("connections") == "Подключений за запуск моста: 0")
tick(); tick(); assert(imports == 1)
click("protocol"); assert(cfg.protocol == 3)
status.qr = "two.png"; tick(); assert(image.removed and imports == 2)
status.qr = "bad.png"; tick(); tick()
assert(not panel.ui.page.image and imports == 3 and text("hint"):find("Не удалось"))
status.qr = "three.png"; tick(); assert(panel.ui.page.image)
click("server"); assert(events[#events] == "closeServer")
status.server = false; tick(); assert(not panel.ui.page.image)

-- Even a stale checkOnly status must not authorize output.
click("protocol"); assert(cfg.protocol == 4)
status.server, status.checkOnly = true, true
tick(); local checkQR = assert(panel.ui.page.image)
status.waiting, status.qr, status.state = true, "", "await-device"
tick(); assert(checkQR.removed and not panel.ui.page.image and text("device") == "DG-LAB подключён")
assert(text("hint") == "Coyote не готов" and not panel.state:enabled("start"))
status.message = "Канал B: разомкнутая цепь (1)"
tick(); assert(header("notice") == "Старт недоступен: " .. status.message)
status.message = "Канал A: разомкнутая цепь (1); " .. status.message
tick(); assert(header("notice") == "Старт недоступен: Каналы A и B: разомкнутая цепь (1)")
assert(text("detail"):find("\n") and panel.ui.page.nodes.detail.color == ink.gold)
status.message = "Ненулевой уровень. Верните A и B к нулю в приложении"
tick(); assert(header("notice") == "Старт недоступен: " .. status.message)
status.state, status.stopReason, status.focusWait = "blocked", "ipc-expired", true
status.message = "Нет связи с Coyote по Bluetooth"
tick(); assert(header("mode") == "Блокировка" and header("link") == "DG-LAB подключён")
assert(text("hint") == "Передача заблокирована" and header("notice") == "Старт недоступен: " .. status.message)
assert(text("detail"):gsub("\n", " ") == status.message and panel.ui.nodes.mode.color == ink.gold)
assert(header("lastStop"):find("Последняя остановка: ", 1, true) and not panel.state:enabled("start"))
status.message = "Проверка не удалась. Переподключите приложение"
tick(); assert(header("notice") == "Старт недоступен: " .. status.message)
status.message, status.stopReason, status.focusWait = "", nil, false
status.waiting = false
status.connected, status.ready, status.state = true, false, "await-zero"
status.phoneA, status.phoneB = 90, 0
tick(); assert(checkQR.removed and not panel.ui.page.image and text("hint") == "Проверка нуля")
status.zeroConfirmed, status.state = true, "ready"
tick(); assert(text("hint") == "Ноль подтверждён" and text("caps"):match("90.*B  0"))
assert(header("mode") == "Выключено")
local checks = #events
click("start"); assert(#events == checks)
status.connected, status.zeroConfirmed, status.qr, status.state = false, false, "four.png", "disconnected"
tick(); assert(panel.ui.page.image and text("hint") == "" and text("caps") == "")
click("server"); assert(events[#events] == "closeServer")
status.checkOnly, status.qr, status.state = false, "", nil

-- Explicit dispatch and locked controls, including simultaneous clicks.
status.connected, status.server, status.ready = true, true, true
status.phoneA, status.phoneB = 40, 0
tick(); assert(not panel.state:enabled("start"))
status.zeroConfirmed = true
for _, phase in ipairs({"paused", "unknown", "loss", "idle", "win", "postloss", "playing"}) do
    game.phase = phase; tick(); assert(panel.state:enabled("start"))
    assert(header("notice"):find("автоматическое"))
    local before = #events
    click("start", true); game.phase = "unknown"; tick()
    assert(#events == before + 1 and events[#events] == "start")
end
status.message = "Старт отклонён. Проверьте подключение и лимиты"
tick(); assert(header("notice") == status.message)
status.message = ""
cfg.protocol = 3; tick(); assert(not panel.state:enabled("start") and header("notice"):find("V3"))
cfg.protocol = 4
game.phase = "idle"; tick(); assert(panel.state:enabled("start"))

-- Loss of permission is not a disconnect; keep the first reason visible through
-- zero confirmation and messages. Transport and bridge downtime read differently.
status.stopReason, status.connections = "V4 B t4 cancelled proof=false", 2
tick(); assert(header("lastStop") == "Последняя остановка: Ответ V4, канал B: команда отменена")
assert(header("link") == "DG-LAB подключён" and text("connections") == "Подключений за запуск моста: 2")
status.zeroConfirmed, status.message, view.notice = true, "Ноль подтверждён", "Не удалось сохранить настройки"
tick(); assert(header("lastStop"):find("отменена", 1, true) and header("notice") == view.notice)
for _, example in ipairs({
    {"phone-zero", "Неожиданный ноль от DG-LAB"},
    {"phone-level", "Неожиданный уровень от DG-LAB"},
    {"phone-zero-timeout", "DG-LAB не подтвердил ноль"},
    {"V4 A t0 cancelled proof=false", "Ответ V4, канал A: команда отменена"},
    {"V4 A t4 cleared proof=false", "Ответ V4, канал A: команда снята"},
    {"V4 B t7 cancelled proof=true", "Ответ V4, канал B: обнуление отменено"},
    {"V4 A t7 replaced proof=true", "Ответ V4, канал A: команда заменена"},
    {"phone-protocol", "Ошибка обмена с приложением"},
}) do
    status.stopReason = example[1]
    tick(); assert(header("lastStop") == "Последняя остановка: " .. example[2])
end
status.stopReason, status.connected = "phone-disconnected", false
tick(); assert(header("lastStop") == "Последняя остановка: Связь с телефоном прервана" and header("link") == "Ожидание DG-LAB")
assert(text("connections") == "Подключений за запуск моста: 2")
for _, code in ipairs({"V4 A t4 cancelled proof=private", "V4 B t7 cancelled replace=false proof=true",
    "V4 B t4 replaced proof=false", "V4 A t0 replaced proof=false"}) do
    status.stopReason = code
    tick(); assert(header("lastStop") == "Последняя остановка: Передача остановлена; проверьте состояние игры и телефона")
end
view.stopReason, status.stopReason, status.online = "ipc-expired", "", false
tick(); assert(header("lastStop"):find("обмена игры с контроллером", 1, true))
assert(header("link") == "Мост недоступен" and text("connections") == "Подключений за запуск моста: —")
status.connected, status.online, status.zeroConfirmed, status.message = true, true, false, ""
view.stopReason, view.notice = nil, ""
tick(); assert(header("lastStop") == "")

-- Confirmation can be pending even in an active round with no game hold.
status.armed, status.ready, status.state, game.phase = true, false, "await-zero", "playing"
status.message = "Ожидание нуля DG-LAB"
tick(); assert(header("mode") == "Включено" and text("hint") == "Проверка нуля" and header("notice") == status.message)
assert(header("lastStop") == "" and not panel.state:enabled("start") and panel.state:enabled("stop"))
status.state, status.zeroConfirmed, status.holding = "await-game", true, true
tick(); assert(header("mode") == "Включено" and header("condition") == "Ожидание игры" and not panel.state:enabled("start"))
status.state, status.holding = "active", false
tick(); assert(header("mode") == "Передача" and panel.ui.nodes.mode.color == ink.rose)
status.revoking = true
tick(); assert(header("mode") == "Блокировка" and text("hint") == "Остановка")
status.armed, status.ready, status.state, status.revoking = false, true, nil, false
status.message, game.phase = "", "idle"

-- Disabled Start is explained only once normal output could otherwise start.
-- Zero is a known mute/app limit; -1 is not. A local zero is separate.
do
    local oldA, oldB = cfg.limitA, cfg.limitB
    local before = #events
    cfg.limitA, cfg.limitB = 30, 50
    status.ready, status.zeroConfirmed, status.phoneA, status.phoneB = false, true, 0, 0
    tick(); click("start"); assert(#events == before and not panel.state:enabled("start"))
    assert(header("notice") == "Старт недоступен: A и B выключены в DG-LAB (mute или лимит 0).")
    cfg.limitA, cfg.limitB = 0, 0
    tick(); assert(header("notice"):find("лимиты мода 0/0", 1, true))
    status.phoneA, status.phoneB = 40, 60
    tick(); assert(header("notice"):find("лимиты A и B в моде", 1, true))
    cfg.limitB, status.phoneB = 50, 0
    tick(); assert(header("notice"):find("A = 0 в моде, B — mute", 1, true))
    cfg.limitA, cfg.limitB, status.phoneA, status.phoneB = 30, 0, 0, 60
    tick(); assert(header("notice"):find("B = 0 в моде, A — mute", 1, true))
    cfg.limitB, status.phoneA, status.phoneB = 50, -1, 0
    tick(); assert(header("notice") == "")
    status.phoneA = 40
    tick(); assert(header("notice") == "")
    status.ready = true
    tick(); assert(panel.state:enabled("start")) -- one available channel suffices
    status.ready, status.phoneA = false, 0
    for _, field in ipairs({"checkOnly", "armed"}) do
        status[field] = true; tick()
        assert(header("notice") == (field == "checkOnly" and "Старт недоступен: Сервер открыт только для проверки" or ""))
        status[field] = false
    end
    for _, field in ipairs({"zeroConfirmed", "connected", "online"}) do
        status[field] = false; tick(); assert(header("notice") == "")
        status[field] = true
    end
    game.phase = "paused"; tick(); assert(header("notice"):find("mute")); game.phase = "idle"
    view.notice = "Не удалось сохранить настройки"
    tick(); assert(header("notice") == view.notice)
    view.notice, status.ready, status.zeroConfirmed, status.phoneA = "", true, false, 40
    cfg.limitA, cfg.limitB = oldA, oldB
end

-- V4 focus wait is not slot waiting, ordinary game hold, or an app mute.
do
    local before = #events
    status.armed, status.holding, status.focusWait, status.ready = true, true, true, false
    tick(); click("start"); assert(#events == before and not panel.state:enabled("start"))
    assert(header("mode") == "Включено" and text("hint") == "Игра не в фокусе")
    assert(header("link") == "DG-LAB подключён" and header("notice"):find("Ноль ещё не подтверждён", 1, true))
    status.ipcWait, status.waitWarning = true, true
    tick(); assert(header("mode") == "Включено" and text("hint") == "Задержка данных")
    assert(header("notice") == "Задержка данных более 2 с  ·  Ноль ещё не подтверждён")
    status.revoking = true
    tick(); assert(header("condition") == "Остановка" and header("notice"):find("ответа контроллера", 1, true))
    click("stop"); assert(events[#events] == "stop")
    status.ipcWait, status.waitWarning, status.revoking = false, false, false
    status.armed, status.holding, status.zeroConfirmed, status.phoneA = false, false, true, 0
    status.stopReason = "focus-lost"
    tick(); assert(header("lastStop"):find("возврат в игру", 1, true))
    assert(header("notice") == "Старт недоступен: Игра не в фокусе")
    status.focusWait, status.stopReason = false, ""
    tick(); assert(header("notice"):find("DG-LAB", 1, true) and header("notice"):find("mute", 1, true))
    status.ready, status.zeroConfirmed, status.phoneA = true, false, 40
end

-- GameWait is separate from missed IPC and never infers proof from sentA/B.
do
    local prior = status.sentA
    status.armed, status.holding, status.focusWait, status.gameWait, status.ready = true, true, true, true, false
    status.sentA, status.zeroConfirmed, status.ipcWait, status.waitWarning = 0, false, true, false
    tick(); assert(header("mode") == "Включено" and text("hint") == "Нет данных игры")
    assert(panel.ui.nodes.mode.color == ink.mint and header("link") == "DG-LAB подключён")
    assert(header("notice"):find("Ноль ещё не подтверждён",1,true) and not panel.state:enabled("start"))
    click(2); assert(text("Acalc") == "—" and text("Asent") == "—" and text("level") == "Опьянение   —")
    assert(text("phase") == "Нет данных игры")
    status.zeroConfirmed = true; tick()
    assert(text("Asent") == "0" and header("notice"):find("Ноль подтверждён"))
    status.waitWarning = true; tick(); assert(header("notice") == "Нет данных игры более 2 с  ·  Ноль подтверждён")
    time = time + 60; tick()
    assert(header("mode") == "Включено" and text("Asent") == "0" and not panel.state:enabled("start"))
    status.armed, status.holding, status.focusWait, status.gameWait, status.ready = false, false, false, false, true
    status.sentA, status.zeroConfirmed, status.ipcWait, status.waitWarning = prior, true, false, false
end

-- Switch live, including an active session. Never re-open or lose controls.
do
    local prior = #events
    click(5)
    local page = panel.ui.page
    assert(text("languageLabel") == "Язык интерфейса" and text("diagnostics") == "Диагностика")
    assert(not page.nodes.languageInfo and not page.nodes.privateLink and not page.nodes.resume)
    assert(panel.state.focus == "language" and page.buttons.language.text == ">  Русский")
    assert(not panel.ui.page.buttons.perRound and not panel.ui.page.buttons.keepStart)
    assert(not settings.set(cfg, "language", "zz"))
    status.armed, status.holding = true, true
    status.message, status.stopReason = "Нет связи с Coyote по Bluetooth", "phone-timeout"
    keys("RIGHT"); assert(cfg.language == "zh" and page.buttons.language.text == ">  简体中文")
    assert(text("languageLabel") == "界面语言" and header("mode") == "已开启" and header("link") == "DG-LAB 已连接")
    assert(header("notice"):find("蓝牙") and header("lastStop"):find("上次停止原因"))
    click("language"); assert(cfg.language == "en" and panel.ui.page == page)
    assert(header("mode") == "On" and header("condition") == "Waiting for round" and text("diagnostics") == "Diagnostics")
    assert(header("notice"):find("Bluetooth") and header("lastStop"):find("Last stop"))
    keys("RETURN"); assert(cfg.language == "ru" and status.armed and #events == prior + 3)
    status.message, status.stopReason = "", nil
    status.armed, status.holding = false, false; click(1)
end
game.phase = "playing"
keys("TAB"); assert(text("level"):find("50%%") and text("Bcap") == "" and text("BcapOff") == "Выключено")
do
    local page = panel.ui.page
    local edges = {48, 113, 424, 520, 625, 720, 840}
    for _, row in ipairs({
        {"en", "Channel", "Mod limit", "DG-LAB\nlimit", "Effective\nlimit", "Calculated", "Sent"},
        {"zh", "通道", "模组上限", "DG-LAB\n上限", "最终\n上限", "计算值", "已发送"},
        {"ru", "Канал", "Лимит мода", "Лимит\nDG-LAB", "Итоговый\nлимит", "Расчёт", "Отправлено"},
    }) do
        cfg.language = row[1]; tick()
        for i = 1, 6 do
            local slot = page.nodes["col" .. i].box.slot
            assert(text("col" .. i) == row[i+1])
            assert(slot.Position.X == edges[i] and slot.Size.X == edges[i+1] - edges[i] and slot.Size.Y == 42)
        end
    end
    for i, id in ipairs({"limitA", "limitB"}) do
        local slider, field = page.sliders[id].control.slot, page.buttons[id].control.slot
        assert(slider.Position.X == 115 and slider.Size.X == 212 and slider.Position.Y == 374 + 42 * (i - 1))
        assert(field.Position.X == 339 and field.Size.X == 76 and field.Position.Y == slider.Position.Y)
    end
    assert(page.nodes.BcapOff.label.Font.Size == 11 and page.nodes.Bcap.label.Font.Size == 13)
end
checkGeometry()
assert(not panel.ui.page.buttons.scaleMax and not panel.state:enabled("scaleMax"))
keys("DOWN"); assert(panel.state.focus == "limitA")
view.game = {phase="unknown", reason="unbound_players", current=0, max=0, round=0, preview={current=7,max=16}}
tick(); assert(text("level"):find("7 / 16") and text("level"):find("44%%"))
assert(text("reason"):find("unbound_players") and panel.state:enabled("start"))
view.game.reason, view.game.preview.current = "player_world", 6
tick(); assert(text("level"):find("6 / 16") and text("level"):find("38%%"))
assert(text("reason"):find("player_world") and panel.state:enabled("start"))
view.game.preview = nil; tick(); assert(text("phase") == "Нет данных игры" and text("Acalc") == "—")
status.phoneA, status.zeroConfirmed = -1, false; tick(); assert(text("Acap") == "—" and text("Aallowed") == "—" and text("Asent") == "—")
status.phoneA, status.zeroConfirmed = 40, true
view.game = game; tick()
click("manual"); click("scaleMax"); keys("TWO ZERO RETURN")
assert(cfg.manual and cfg.scaleMax == 20 and text("level"):find("25%%"))
checkGeometry()
local customPage = panel.ui.page
click("manual"); assert(customPage.canvas.removed and not panel.ui.page.buttons.scaleMax)
click("manual"); keys("DOWN"); assert(panel.state.focus == "scaleMax" and cfg.scaleMax == 20)
drag("limitA", 33.6); assert(cfg.limitA == 34)
drag("limitB", 250); assert(cfg.limitB == 200)
assert(panel.ui.page.buttons.limitB.text == ">  200")
click("limitB"); assert(panel.ui.page.buttons.limitB.text == "200_")
keys("NINE NINE NINE NINE NINE RETURN"); assert(panel.state.error and panel.ui.page.buttons.limitB.text == "99999_")
keys("ESCAPE RETURN TWO ZERO ZERO RETURN"); assert(cfg.limitB == 200 and not panel.state.edit)
click("limitB"); keys("TWO ZERO ONE RETURN"); assert(panel.state.error)
local before = #events
click("start"); assert(#events == before)
click("stop"); assert(events[#events] == "stop" and not panel.state.edit)
click("start", true); click("stop"); tick()
assert(#events == before + 2 and events[#events] == "stop")
click("start"); assert(events[#events] == "start")
status.armed, status.ready, status.seconds, status.sentA = true, false, 4.5, 6
tick(); assert(text("Acalc") == "20" and text("Asent") == "6")
status.phoneA, status.phoneB, status.capA, status.capB = 180, 90, 12, 0
view.previewA, view.previewB = settings.preview(cfg,game,status)
tick(); assert(text("Acap") == "180" and text("Aallowed") == "12" and text("Acalc") == "3")
assert(text("Bcap") == "90" and text("BcapOff") == "" and text("BallowedOff") == "Выключено" and text("Bcalc") == "0")
assert(text("tip"):find("«Стоп» → «Старт»", 1, true) and text("Asent") == "6")
status.capA, status.capB = nil, nil
assert(header("condition"):find("4.5 с", 1, true))
click("manual"); drag("limitA", 100); assert(cfg.manual and cfg.limitA == 34)
drag("limitA", 10); assert(cfg.limitA == 10)
keys("RIGHT"); assert(cfg.limitA == 10)
click("stop"); status.armed, status.seconds = false, 0

-- Local-only preview, editable values with interdependent bounds.
click(3); click("loss"); assert(cfg.loss == "each")
checkGeometry()
drag("high", 15); assert(cfg.high == cfg.low)
drag("low", 10); assert(panel.ui.page.nodes.bar0.slot.Size.Y == 13)
drag("interval", 377); assert(cfg.interval == 400)
before = #events
click("demo"); assert(panel.state.demo)
time = time + .5; tick(); assert(text("level"):find("50%%"))
time = time + cfg.duration; tick(); assert(not panel.state.demo and #events == before)
click(4); click("hud"); click("corner"); assert(cfg.hud and cfg.corner == "bl")
checkGeometry()
local menuScale = panel.ui.scale
drag("size", 10); assert(cfg.size == 30 and panel.ui.scale == menuScale)
drag("size", 180); assert(cfg.size == 150 and panel.ui.scale == menuScale)
drag("opacity", 25); drag("size", 145)
assert(cfg.opacity == 25 and cfg.size == 145)
click("menuKey"); keys("RIGHT RIGHT RIGHT"); assert(cfg.menuKey == "F1" and cfg.stopKey == "F8")
click("stopKey"); assert(cfg.stopKey == "F9")

keys("TAB"); assert(panel.state.page == 5 and not panel.state:enabled("ignoreOpen"))
checkGeometry()
status.server, status.connected = false, false; tick()
assert(text("warn") == "" and text("info") == "Только для проверки с отсоединёнными проводами. Сбрасывается при закрытии сервера.")
click("ignoreOpen"); assert(panel.state.ignoreOpen and cfg.ignoreOpen == nil)
for _, example in ipairs({
    {"en", "Real commands!", "Ignore open circuit: On"},
    {"zh", "发送的是真实指令！", "已启用忽略开路模式"},
    {"ru", "Команды настоящие!", "Игнорирование разомкнутой цепи включено"},
}) do
    cfg.language = example[1]; tick()
    assert(text("warn") == example[2] and panel.ui.page.nodes.warn.color == ink.gold)
    assert(text("info") == i18n.text(cfg.language, strings, "diagnosticNote") and panel.ui.page.nodes.info.color == ink.muted)
    click(1); assert(text("tip") == example[3] and panel.ui.page.nodes.tip.color == ink.gold)
    click(5)
end
keys("TAB"); click("server"); assert(events[#events] == "openUnloaded")
status.server, status.ignoreOpen = true, true; tick()
assert(text("tip") == "Игнорирование разомкнутой цепи включено")
click(5); click("ignoreOpen"); assert(not panel.state:enabled("ignoreOpen") and not panel.state.ignoreOpen)
status.server, status.ignoreOpen = false, false; tick()
click(1); assert(text("tip") == i18n.text(cfg.language, strings, "private"))
click("server"); assert(events[#events] == "openServer")
click("protocol"); click(5); assert(not panel.state:enabled("ignoreOpen") and panel.state:enabled("language"))
click(1); click("protocol"); status.connected, status.server = true, true

-- HUD never changes input state, never imports a QR, distinguishes trial from sent.
local count = imports
cfg.size = 30
click("close"); tick()
assert(math.abs(panel.ui.scale - 768 / 1.5 / 750 * .3) < .00001)
assert(panel.ui.hud and panel.ui.host.Visibility == 3 and not panel:key("TAB"))
assert(pc.mode == "game" and not pc.bShowMouseCursor and not pc.IgnoreMoveInput and not pc.IgnoreLookInput)
assert(panel.ui.slot.Alignment.X == 0 and panel.ui.slot.Alignment.Y == 1)
assert(panel.ui.nodes.bg.box.BrushColor.A == .25)
assert(panel.ui.nodes.phase.label.ShadowOffset.Y == 1 and panel.ui.nodes.a.color ~= panel.ui.nodes.b.color)
assert(panel.ui.nodes.label.label.Text == "Расчёт" and imports == count)
view.game = {phase="unknown", current=0, max=0, preview={current=7,max=16}}
tick(); assert(header("phase") == "Данные не подтверждены" and header("mode") == "Выключено")
view.game = game
game.phase = "idle"; tick(); assert(not panel.ui)
status.state = "await-zero"; tick()
assert(header("phase") == "Проверка нуля" and header("link") == "DG-LAB подключён")
status.state, status.waiting, status.connected = "blocked", true, false; tick()
assert(header("mode") == "Блокировка" and header("link") == "DG-LAB подключён")
status.state, status.waiting, status.connected = nil, false, true
status.armed, status.holding, status.focusWait, status.gameWait, status.zeroConfirmed = true, true, true, true, false
status.sentA, status.sentB = 0, 0
for _, example in ipairs({
    {"en", "On", "DG-LAB connected", "Sent", "No game data", "Checking zero levels"},
    {"zh", "已开启", "DG-LAB 已连接", "已发送", "暂无游戏数据", "确认强度归零"},
    {"ru", "Включено", "DG-LAB подключён", "Отправлено", "Нет данных игры", "Проверка нуля"},
}) do
    cfg.language = example[1]; tick()
    assert(header("mode") == example[2] and header("link") == example[3])
    assert(header("label") == example[4] and header("phase") == example[5])
    assert(header("a") == "A  —" and header("b") == "B  —")
    status.state = "await-zero"; tick()
    assert(header("mode") == example[2] and header("link") == example[3] and header("phase") == example[6])
    assert(header("a") == "A  —" and header("b") == "B  —")
    status.state = "await-game"
end
status.zeroConfirmed = true; tick(); assert(header("phase") == "Нет данных игры" and header("a") == "A  0" and header("b") == "B  0")
status.focusWait, status.gameWait, status.zeroConfirmed, status.state = false, false, false, "await-zero"
status.sentA = 42; tick(); assert(header("a") == "A  —" and header("phase") == "Проверка нуля")
status.state = nil
status.armed, status.holding, status.focusWait, status.gameWait, status.zeroConfirmed = false, false, false, false, false
-- Losing bridge status during V4 is not an ordinary local preview. Leave
-- the warning visible even with hideIdle, no game, or an unconfirmed F8.
do
    local offline = {online=false, server=false, connected=false, ready=false, armed=false, uncertain=true,
        ips={}, ip="", qr="", message="Нет ответа контроллера. Проверьте права на запись"}
    view.status,view.game=offline,{phase="unknown",current=0,max=0,round=0}
    assert(cfg.hud and cfg.hideIdle and cfg.size == 30)
    for _, example in ipairs({
        {"en", "Unknown", "Bridge unavailable", "Auto-start possible", "Sent", "Stop pending", "Stop not confirmed"},
        {"zh", "状态未知", "桥接程序不可用", "可能自动启动", "已发送", "停止待确认", "尚未确认停止"},
        {"ru", "Неизвестно", "Мост недоступен", "Возможен автозапуск", "Отправлено", "Стоп: ждём", "Остановка не подтверждена"},
    }) do
        cfg.language=example[1]
        for _,revoking in ipairs({false,true}) do
            offline.revoking=revoking
            view.open=false;tick()
            assert(panel.ui.hud and header("mode")==example[2] and header("link")==example[3])
            assert(header("phase")==example[4] and header("label")==example[revoking and 6 or 5])
            assert(header("a")=="A  —" and header("b")=="B  —" and panel.ui.nodes.mode.color==ink.gold)
            view.open=true;tick()
            assert(header("mode")==example[2] and header("link")==example[3] and header("condition")==example[4])
            assert(not panel.state:enabled("start") and panel.state:enabled("stop") and not panel.state:enabled("stopKey"))
            if revoking then assert(header("notice"):find(example[7],1,true)) end
            click(2);assert(text("Acalc")=="—" and text("Asent")=="—")
            click(3);assert(not panel.state:enabled("demo"))
        end
    end
    offline.uncertain,offline.revoking,view.open=false,false,false
    tick();assert(not panel.ui,'idle, disarmed HUD should still hide')
    view.game,view.status=game,status
end
game.phase,game.outcome,view.trial = "loss","loss",{percent=80,seconds=19.6}
view.previewA,view.previewB = 8,80
tick(); assert(header("mode") == "Выключено" and header("label") == "Расчёт")
assert(panel.ui.nodes.phase.label.Text:find("Поражение  ·  19.6 с",1,true))
assert(panel.ui.nodes.a.label.Text == "A  8" and panel.ui.nodes.b.label.Text == "B  80")
game.outcome="bust"; tick(); assert(panel.ui.nodes.phase.label.Text:find("Перебор",1,true))
game.outcome,view.trial = nil,nil; tick(); assert(not panel.ui)
game.phase, status.armed, status.seconds = "loss", true, 2
tick(); assert(panel.ui.nodes.label.label.Text == "Отправлено")
assert(panel.ui.nodes.phase.label.Text:find("2.0 с", 1, true))
for _, node in pairs(panel.ui.nodes) do
    if node.text then assert(not node.text:find(status.ip, 1, true)) end
end
panel:reset(); panel:reset(); assert(not panel.ui)
view.open, pc.bShowMouseCursor = true, true
tick(); local old = panel.ui.host
old.dead = true; tick(); assert(panel.ui.host ~= old)
panel:reset(); assert(pc.bShowMouseCursor and pc.mode == "game")
pc.bShowMouseCursor = false; tick()
local broken = panel.ui
function broken.host:IsInViewport() error("mock viewport failure") end
assert(not pcall(tick))
assert(not panel.ui and broken.host.removed and not pc.bShowMouseCursor and not pc.IgnoreLookInput)

-- main.lua with an inert controller: no IPC or settings writes, no Unreal calls.
do
    local step, dispatch, frameView
    local keys, actions, logged, savedLanguages = {}, {}, {}, {}
    local nextStatus = {online=true, server=true, connected=true, ready=true, zeroConfirmed=true, epoch="1", session="bridge-a", phoneA=100, phoneB=100}
    local function snapshot()
        local s = {}
        for k, v in pairs(nextStatus) do s[k] = v end
        return s
    end
    local fakeLink = {
        status = snapshot(), active = true, misses = 0,
        capture = function() return {status=snapshot()} end,
        step = function(self, ticket, _, _, action)
            if action then actions[#actions+1] = action end
            self.status = ticket.status
        end,
        standby = function() end,
    }
    local modules = {
        i18n = i18n,
        game = {new = function() return {
            sample = function() return {phase="unknown", round=0, current=0, max=0} end,
            install = function() end, reset = function() end,
        } end},
        link = {new = function() return fakeLink end},
        panel = {new = function(title, send)
            assert(title == "PUKEY DG-LAB")
            dispatch = send
            return {tick = function(_, v) frameView = v end, reset = function() end}
        end},
        settings = setmetatable({load = settings.defaults, save = function(_, prefs)
            savedLanguages[#savedLanguages+1] = prefs.language
            return true
        end}, {__index = settings}),
    }
    local env = setmetatable({
        package = {path = package.path}, require = function(name) return assert(modules[name], name) end,
        print = function(line) logged[#logged+1] = line end,
        Key = setmetatable({}, {__index = function(_, k) return k end}),
        RegisterKeyBind = function(k, fn) keys[k] = fn end,
        RegisterLoadMapPreHook = function() end, RegisterLoadMapPostHook = function() end,
        LoopInGameThreadWithDelay = function(_, fn) step = fn end,
    }, {__index = _G})
    assert(loadfile("mod/Scripts/main.lua", "t", env))()
    local function exchange() step(); step() end
    local function logs(fragment)
        local n = 0
        for _, line in ipairs(logged) do if line:find(fragment, 1, true) then n = n+1 end end
        return n
    end
    keys.F9(); exchange(); assert(frameView.open)
    dispatch("start"); dispatch("set", "manual", true); step()
    assert(#actions == 1 and actions[1] == "tick" and frameView.cfg.manual and frameView.notice:find("Press Start", 1, true))
    step()
    step() -- draw renewed readiness before a fresh click
    dispatch("start"); dispatch("set", "opacity", 25); dispatch("set", "language", "zh"); exchange()
    assert(#actions == 2 and actions[2] == "start" and savedLanguages[#savedLanguages] == "zh")
    assert(frameView.notice:find("自动恢复") and frameView.notice:find("F8"))
    nextStatus.armed, nextStatus.ready = true, false
    exchange(); dispatch("set", "language", "ru"); exchange()
    assert(#actions == 2 and frameView.status.armed and savedLanguages[#savedLanguages] == "ru")
    assert(frameView.notice:find("автоматически"))
    dispatch("set", "limitA", 10); exchange()
    assert(#actions == 3 and actions[3] == "tick" and frameView.cfg.limitA == 10, "bridge owns settings-change revocation")
    keys.F8(); exchange(); assert(#actions == 4 and actions[4] == "stop")

    nextStatus.armed, nextStatus.ready = false, true
    nextStatus.stopReason, nextStatus.diagnostic = "ipc-expired", "ipc ms pollGap=432"
    nextStatus.misses, nextStatus.gapMS = 2, 432
    nextStatus.message = "Private address QR or raw frame"
    exchange(); exchange()
    assert(frameView.stopReason == "ipc-expired")
    assert(logs("stop: ipc-expired misses=2 gapMS=432") == 1 and logs("diagnostic: ipc ms pollGap=432") == 1)
    assert(logs("Private address") == 0)
    nextStatus.connected, nextStatus.message = false, "Тайм-аут WebSocket: нет pong"
    nextStatus.diagnostic = "ipc ms pollGap=470"
    exchange(); exchange(); assert(logs("transport: no-pong") == 1 and logs("diagnostic:") == 2)
    nextStatus.message = "Тайм-аут WebSocket: нет pong или данных"
    exchange(); exchange(); assert(logs("transport: no-pong-or-data") == 1)
    nextStatus.online, nextStatus.server, nextStatus.stopReason = false, false, nil
    exchange(); assert(frameView.stopReason == "ipc-expired" and logs("stop: ipc-expired") == 1)
    nextStatus.online, nextStatus.server, nextStatus.session = true, true, "bridge-b"
    nextStatus.stopReason, nextStatus.diagnostic = "", ""
    exchange(); assert(frameView.stopReason == "ipc-expired")
    nextStatus.armed, nextStatus.connected = true, true
    exchange(); assert(frameView.stopReason == nil)
    nextStatus.armed, nextStatus.stopReason = false, "ipc-expired"
    exchange(); assert(logs("stop: ipc-expired") == 2)
end
print("panel: offline model, simulated UMG and main scenarios passed")
