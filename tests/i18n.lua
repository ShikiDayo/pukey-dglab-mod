-- Keep the display dictionary in step with the fixed IPC message vocabulary.
package.path = 'mod/Scripts/?.lua;' .. package.path
local i18n = require('i18n')
local settings = require('settings')
local ids, names = {'en','ru','zh'}, {'English','Русский','简体中文'}
local russian = '[\208\209][\128-\191]'

local function check(lang,text)
    assert(text and utf8.len(text) and text ~= '',lang)
    assert((text:find(russian) ~= nil) == (lang == 'ru'),lang..': '..text)
    if lang == 'zh' then assert(text:find('[\228-\233][\128-\191][\128-\191]'),text) end
end

local count = 0
local function message(source)
    for _,lang in ipairs(ids) do
        local text = i18n.message(lang,source)
        assert(text ~= i18n.notice(lang,'unknown'),source)
        check(lang,text)
    end
    count = count+1
end

for i,lang in ipairs(ids) do
    assert(settings.languages[i].id==lang and settings.language(lang).name==names[i])
    local dict = {test={'English %d','Русский %d','简体中文 %d'}}
    assert(i18n.text(lang,dict,'test',12)==names[i]..' 12')
    for _,key in ipairs({'invalid','changed','save','wait','reset','resume','error','unknown'}) do
        local text = i18n.notice(lang,key,'F11')
        check(lang,text)
        if key=='resume' then assert(text:find('F11',1,true)) end
    end
    assert(i18n.message(lang,'')=='' and i18n.message(lang,nil)=='')
    for _,source in ipairs({'private-user','Канал A: private-user','Канал A: перегрев; Канал B: private-user',
            'Некорректный ответ V4: private.user','Ошибка записи снимка: write:private'}) do
        assert(i18n.message(lang,source)==i18n.notice(lang,'unknown'))
    end
end

-- Purely local errors.New(...) values are not IPC messages. Channels and
-- method/file suffixes are composed from trusted fields, exercised below.
for _,path in ipairs({'cmd/bridge/bridge.go','internal/device/control.go',
        'internal/device/server.go','internal/device/protocol.go','mod/Scripts/link.lua'}) do
    for line in io.lines(path) do
        if not line:find('errors.New',1,true) then
            for source in line:gmatch('"([^"]*)"') do
                if source:find(russian) and not source:match(': $') then
                    if line:match('label%s*%+') then
                        message('Канал A: '..source)
                        message('Канал B: '..source)
                    else message(source) end
                end
            end
        end
    end
end
for _,method in ipairs({'device.op','device.op.clear','devices.get'}) do
    local raw='Некорректный ответ V4: '..method
    message(raw)
    assert(i18n.message('en',raw):find(method,1,true))
end
for _,op in ipairs({'open','write','close','rename'}) do
    local raw='Ошибка записи снимка: '..op..':17'
    message(raw)
    assert(i18n.message('zh',raw):find(op..':17',1,true))
end
local both='Канал A: разомкнутая цепь (1); Канал B: разомкнутая цепь (1)'
local mixed='Канал A: разомкнутая цепь (1); Канал B: нет данных о перегреве'
message(both); message(mixed)
assert(i18n.message('en',both)=='Channels A and B: open circuit (1)')
assert(i18n.message('ru',mixed)==mixed)
assert(i18n.message('zh',mixed)=='通道 A：开路 (1); 通道 B：缺少过热数据')
assert(count>70)
print(('Lua i18n: %d IPC message cases and live notices in three languages OK'):format(count))
