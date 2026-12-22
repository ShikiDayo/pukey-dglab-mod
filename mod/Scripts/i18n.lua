-- Translate at display time, never mutate the bridge snapshot or log codes.
local M = {}
local column = {en=1, ru=2, zh=3}

function M.text(lang,dict,key,...)
    local text = dict[key][column[lang] or column.en]
    if select('#',...) == 0 then return text end
    return text:format(...)
end

local notices = {
    invalid = {"Invalid setting", "Недопустимая настройка", "设置无效"},
    changed = {"Settings changed. Press Start again", "Настройки изменились. Нажмите «Старт» снова", "设置已更改，请重新按“启动”"},
    save = {"Could not save settings to disk", "Не удалось сохранить настройки на диск", "无法将设置保存到磁盘"},
    wait = {"Wait for the bridge, then try again", "Дождитесь моста и повторите действие", "请等待桥接程序就绪后重试"},
    reset = {"Invalid settings were reset", "Повреждённые настройки сброшены", "已重置损坏的设置"},
    resume = {"Output may resume automatically after a wait. Stop: %s",
        "После ожидания передача может возобновиться автоматически. Стоп: %s",
        "等待结束后可能自动恢复输出。停止：%s"},
    error = {"Interface or game data error. Stop requested", "Ошибка интерфейса или данных игры. Запрошен стоп", "界面或游戏数据出错，已请求停止"},
    unknown = {"Unknown bridge message", "Неизвестное сообщение моста", "未知桥接消息"},
    write = {"Could not write frame: %s", "Ошибка записи снимка: %s", "无法写入数据帧：%s"},
    channel = {"Channel %s: %s", "Канал %s: %s", "通道 %s：%s"},
    both = {"Channels A and B: %s", "Каналы A и B: %s", "通道 A 和 B：%s"},
}

function M.notice(lang,key,...)
    return M.text(lang,notices,key,...)
end

-- The IPC message vocabulary is fixed by the bridge and Link. Use the Russian
-- source as both the lookup key and its own translation, not as a format string.
local messages = {
    ["Предпросмотр"] = {"Calculation only", "仅计算", "Только расчёт"},
    ["Не удалось загрузить RefluxLaunch.dll"] = {"Could not load RefluxLaunch.dll", "无法加载 RefluxLaunch.dll"},
    ["Запуск контроллера…"] = {"Starting bridge…", "正在启动桥接程序…"},
    ["Нет ответа контроллера. Проверьте права на запись"] = {"Bridge not responding. Check write permissions", "桥接程序无响应，请检查写入权限"},
    ["Проверка связи…"] = {"Checking connection…", "正在检查连接…"},
    ["Старт отклонён. Проверьте подключение и лимиты"] = {"Start rejected. Check connection and limits", "启动被拒绝，请检查连接和上限"},
    ["Не удалось подтвердить сетевой адрес. Проверьте IP"] = {"Could not verify network address. Check the IP", "无法确认网络地址，请检查 IP"},
    ["Нет подходящего IPv4. Выберите адрес активной локальной сети"] = {"No suitable IPv4. Select an active LAN address", "没有合适的 IPv4 地址，请选择正在使用的局域网地址"},
    ["Не удалось открыть сервер. Проверьте IP и порт"] = {"Could not open server. Check IP and port", "无法开启服务器，请检查 IP 和端口"},
    ["Ошибка записи QR. Проверьте права на папку мода"] = {"Could not save QR code. Check mod folder permissions", "无法保存二维码，请检查模组文件夹权限"},
    ["Не удалось подтвердить активное окно игры"] = {"Could not verify game window focus", "无法确认游戏窗口是否已激活"},
    ["Сервер выключен"] = {"Server off", "服务器已关闭"},
    ["Ожидание телефона"] = {"Waiting for DG-LAB", "等待 DG-LAB 连接", "Ожидание DG-LAB"},
    ["Ошибка слушателя. Откройте сервер заново"] = {"Listener error. Reopen the server", "监听出错，请重新开启服务器"},
    ["Подключение телефона…"] = {"Connecting phone…", "正在连接手机…"},
    ["Тайм-аут WebSocket: нет pong"] = {"WebSocket timeout: no pong", "WebSocket 超时：未收到 pong"},
    ["Тайм-аут WebSocket: нет pong или данных"] = {"WebSocket timeout: no pong or data", "WebSocket 超时：未收到 pong 或数据"},
    ["Приложение закрыло соединение"] = {"App closed the connection", "应用已关闭连接"},
    ["Нетекстовое сообщение WebSocket"] = {"Non-text WebSocket message", "收到非文本 WebSocket 消息"},
    ["Обрыв соединения WebSocket"] = {"WebSocket connection lost", "WebSocket 连接中断"},
    ["Телефон отключён"] = {"Phone disconnected", "手机已断开连接"},
    ["Ошибка протокола или блокировка DG-LAB"] = {"Protocol error or blocked by DG-LAB", "协议错误或被 DG-LAB 阻止"},
    ["Телефон не завершил сопряжение"] = {"Phone did not finish pairing", "手机未完成配对"},
    ["Ошибка записи в сокет телефона"] = {"Could not write to the phone socket", "无法向手机套接字写入数据"},
    ["Телефон не подтвердил команду"] = {"Phone did not acknowledge the command", "手机未确认指令"},
    ["Не удалось подтвердить нулевой уровень DG-LAB"] = {"Could not confirm zero levels in DG-LAB", "无法确认 DG-LAB 强度已归零"},
    ["Телефон не подтвердил команду. Ожидание слота"] = {"Phone did not acknowledge the command. Waiting for slot", "手机未确认指令，正在等待设备槽位"},
    ["Проверка нулевого уровня"] = {"Checking zero levels", "确认强度归零", "Проверка нуля"},
    ["DG-LAB 3.0 подключён"] = {"DG-LAB connected", "DG-LAB 已连接", "DG-LAB подключён"},
    ["Ожидание лимитов телефона"] = {"Waiting for phone limits", "正在等待手机端上限"},
    ["Нет идентификатора слота"] = {"Missing slot ID", "缺少槽位 ID"},
    ["Нужен Coyote 3.0"] = {"Coyote 3.0 required", "需要 Coyote 3.0"},
    ["Нет данных Bluetooth (hasDevice)"] = {"Missing Bluetooth data (hasDevice)", "缺少蓝牙数据 (hasDevice)"},
    ["Нет связи с Coyote по Bluetooth"] = {"No Bluetooth connection to Coyote", "未通过蓝牙连接 Coyote"},
    ["Нет состояния Coyote (connectState)"] = {"Missing Coyote status (connectState)", "缺少 Coyote 状态 (connectState)"},
    ["Coyote не подключён в приложении"] = {"Coyote not connected in the app", "应用未连接 Coyote"},
    ["Ненулевой уровень. Верните A и B к нулю в приложении"] = {"Nonzero level. Set A and B to zero in the app", "强度不为零，请在应用中将 A 和 B 归零"},
    ["Проверка не удалась. Переподключите приложение"] = {"Check failed. Reconnect the app", "检查失败，请重新连接应用"},
    ["Нет достоверных лимитов A и B"] = {"Could not verify A/B limits", "无法确认 A/B 上限"},
    ["Нет достоверных уровней A и B"] = {"Could not verify A/B levels", "无法确认 A/B 强度"},
    ["Приложение не передало ни одного устройства"] = {"App reported no devices", "应用未报告任何设备"},
    ["Состав устройств изменился. Подключите один Coyote заново"] = {"Devices changed. Reconnect just one Coyote", "设备已变更，请重新连接且只连接一台 Coyote"},
    ["Неверный формат сообщения телефона"] = {"Invalid phone message format", "手机消息格式无效"},
    ["Приложение завершило сеанс V4"] = {"App ended the V4 session", "应用已结束 V4 会话"},
    ["Другой клиент V4"] = {"Different V4 client", "V4 客户端不匹配"},
    ["Нет типа сообщения V4"] = {"Missing V4 message type", "缺少 V4 消息类型"},
    ["Ответ V4 получен до отправки запроса"] = {"V4 reply received before request", "发出请求前就收到 V4 响应"},
    ["Некорректный ответ V4"] = {"Invalid V4 reply", "V4 响应无效"},
    ["Приложение вернуло ошибку RPC"] = {"App returned an RPC error", "应用返回 RPC 错误"},
    ["Неверный формат события телефона"] = {"Invalid phone event format", "手机事件格式无效"},
    ["Список устройств изменился. Подключите один слот заново"] = {"Device list changed. Reconnect just one slot", "设备列表已变更，请重新连接且只连接一个槽位"},
    ["Неизвестный формат обновления устройств"] = {"Unknown device update format", "未知的设备更新格式"},
    ["Неизвестный тип сообщения V4"] = {"Unknown V4 message type", "未知的 V4 消息类型"},
    ["Нет списка слотов"] = {"Missing slot list", "缺少槽位列表"},
    ["Неоднозначное обновление слота"] = {"Ambiguous slot update", "无法确定更新的槽位"},
    ["Неверный формат слота"] = {"Invalid slot format", "槽位格式无效"},
    ["Изменился идентификатор или формат слота"] = {"Slot ID or format changed", "槽位 ID 或格式已变更"},
    ["Изменился тип устройства"] = {"Device type changed", "设备类型已变更"},
    ["Ожидание нуля DG-LAB"] = {"Waiting for zero levels in DG-LAB", "正在等待 DG-LAB 强度归零"},
    ["Отмена V4 · Переподключите приложение"] = {"V4 command cancelled. Reconnect the app", "V4 指令已取消，请重新连接应用"},
}

local faults = {
    ["перегрев"] = {"overheating", "过热"},
    ["нет статуса выхода"] = {"no output status", "缺少输出状态"},
    ["неисправность (3)"] = {"fault (3)", "故障 (3)"},
    ["выход заблокирован (4)"] = {"output blocked (4)", "输出已禁用 (4)"},
    ["разомкнутая цепь (1)"] = {"open circuit (1)", "开路 (1)"},
    ["неизвестный статус выхода"] = {"unknown output status", "未知的输出状态"},
    ["нет данных о перегреве"] = {"no overheating data", "缺少过热数据"},
}

local function translate(lang,dict,key)
    local entry = dict[key]
    if not entry then return end
    if lang == "ru" then return entry[3] or key end
    return lang == "zh" and entry[2] or entry[1]
end

local function channel(lang,raw)
    local ch,reason = raw:match("^Канал ([AB]): (.+)$")
    local fault = translate(lang,faults,reason)
    if fault then return M.notice(lang,"channel",ch,fault),fault end
end

local methods = {["devices.get"]=true, ["device.op"]=true, ["device.op.clear"]=true}
local operations = {open=true, write=true, close=true, rename=true}

function M.message(lang,raw)
    if not raw or raw == "" then return "" end
    local fixed = translate(lang,messages,raw)
    if fixed then return fixed end
    -- Never echo arbitrary data from the mailbox, even in the source language.
    local method = raw:match("^Некорректный ответ V4: ([a-z.]+)$")
    if methods[method] then return translate(lang,messages,"Некорректный ответ V4")..": "..method end
    local op,code = raw:match("^Ошибка записи снимка: (%a+):(%w+)$")
    if operations[op] and (code == "nil" or code:match("^%d+$") and #code <= 10) then
        return M.notice(lang,"write",op..":"..code)
    end
    local left,right = raw:match("^([^;]+); ([^;]+)$")
    local a,reason = channel(lang,left or raw)
    if a and not right then return a end
    if a and left:match("^Канал A:") and right:match("^Канал B:") then
        local b,other = channel(lang,right)
        if reason == other then return M.notice(lang,"both",reason) end
        if b then return a.."; "..b end
    end
    return M.notice(lang,"unknown")
end

return M
