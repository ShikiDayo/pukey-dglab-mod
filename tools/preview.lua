-- Offline visual check: reuse the panel's real layout functions and colours,
-- not UMG text metrics. The illustration never receives pairing information.
-- lua5.4 tools/preview.lua <1..5|manual|ready|slot|gamewait-hud|...> <en|ru|zh> [HUD percent]
package.path = 'mod/Scripts/?.lua;' .. package.path
local Layer = require('panel_umg')
local ink = Layer.ink
local function color(c)
    local function srgb(n)
        return math.floor(.5+255*(n < .0031308 and n*12.92 or 1.055*n^(1/2.4)-.055))
    end
    return ('#%02x%02x%02x'):format(srgb(c.R),srgb(c.G),srgb(c.B))
end
local function svg(fmt,...) print(fmt:format(...)) end
local Mock = {}
function Mock:rect(_,x,y,w,h,c,r,a)
    svg('<rect x="%g" y="%g" width="%g" height="%g" rx="%g" fill="%s" opacity="%g"/>',x,y,w,h,r or 0,color(c),a or c.A)
end
function Mock:text(id,x,y,w,h,size,s,c,center,bold)
    s=s:gsub('&','&amp;'):gsub('<','&lt;'):gsub('>','&gt;')
    local _,breaks=s:gsub('\n','')
    local dy=size*1.65
    local baseline=y+h/2+size*.46-breaks*dy/2
    for line in (s..'\n'):gmatch('([^\n]*)\n') do
        svg('<text data-control="%s" data-box="%g,%g,%g,%g" x="%g" y="%g" font-size="%g" text-anchor="%s" fill="%s" font-weight="%s">%s</text>',
            id,x,y,w,h,center and x+w/2 or x,baseline,size*4/3,center and 'middle' or 'start',color(c),bold and 'bold' or 'normal',line)
        baseline=baseline+dy
    end
end
function Mock:button(id,x,y,w,h,label,enable,focused,fill)
    self:rect(id,x,y,w,h,fill or (focused and ink.focus or ink.field),9)
    self:text(id,x,y,w,h,13,focused and '>  '..label or label,enable and ink.text or ink.muted,true,true)
end
function Mock:slider(id,x,y,w,range,value)
    self:rect(id,x,y+17,w,4,ink.faded,2)
    self:rect(id,x+(w-12)*(value-range[1])/(range[2]-range[1]),y+8,12,22,ink.rose,6)
end
function Mock:show() end
function Mock:cursor() end
function Mock:position(_,_,percent)
    local scale = percent/100
    svg('<svg xmlns="http://www.w3.org/2000/svg" width="%g" height="%g" font-family="DejaVu Sans,Unifont" xml:space="preserve"><rect width="100%%" height="100%%" fill="#42253e"/><g transform="translate(28 28) scale(%g)">',
        self.width*scale+56,self.height*scale+56,scale)
end
function Mock:sheet() self.page=self end
function Mock:time() return 0 end
function Mock:qr() return false end
function Layer.create(_,width,height) Mock.width,Mock.height=width,height; return Mock end
local settings=require('settings')
local cfg=settings.defaults()
assert(settings.set(cfg,'language',arg[2] or cfg.language),'use en, ru or zh')
if arg[3] then assert(settings.set(cfg,'size',tonumber(arg[3])),'HUD scale 30..150') end
cfg.limitA,cfg.limitB=100,60
local game={phase='playing',round=1,current=7,max=10}
local status={online=true,connected=false,server=false,ips={},ready=false,armed=false,qr='',ip='',sentA=0,sentB=0,connections=0,message='Сервер выключен'}
local variant=arg[1]
local hud = variant == 'hud' or variant == 'gamewait-hud'
if variant == 'ready' then
    game.phase,game.current,game.max,game.reason='unknown',0,0,'test_gap'
    status.connected,status.server,status.zeroConfirmed,status.ready=true,true,true,true
    status.state='ready'
    status.phoneA,status.phoneB,status.ip,status.message=90,0,'192.0.2.1','DG-LAB 3.0 подключён'
    status.ips,status.connections={status.ip},1
elseif variant == 'manual' then
    cfg.manual,cfg.scaleMax=true,20
    status.connected,status.server,status.armed,status.state=true,true,true,'active'
    status.phoneA,status.phoneB,status.capA,status.capB=180,90,80,40
    status.sentA,status.sentB,status.message=28,14,'DG-LAB 3.0 подключён'
elseif variant == 'diagnostics' or variant == 'ignore-open' then
    status.server,status.ignoreOpen,status.message=true,true,'Ожидание телефона'
elseif variant == 'gamewait' or variant == 'gamewait-round' or variant == 'gamewait-proof' or variant == 'gamewait-hud' or variant == 'gamewait-stop' then
    local stopped = variant == 'gamewait-stop'
    cfg.hud=hud
    game.phase,game.current,game.max,game.reason='unknown',0,0,'test_gap'
    status.connected,status.server,status.focusWait=true,true,true
    status.gameWait,status.armed,status.holding=not stopped,not stopped,not stopped
    status.zeroConfirmed,status.waitWarning=variant=='gamewait-proof',variant=='gamewait-proof'
    status.state=status.zeroConfirmed and 'await-game' or 'await-zero'
    status.phoneA,status.phoneB,status.ip,status.message=90,60,'192.0.2.1','Проверка нулевого уровня'
    status.ips,status.connections={status.ip},1
    if stopped then status.stopReason='lua-stop' end
elseif arg[1] == 'focus' or arg[1] == 'focusstop' or arg[1] == 'ipcwait' or arg[1] == 'focuswarn' then
    status.connected,status.server,status.focusWait=true,true,true
    status.phoneA,status.phoneB,status.ip,status.message=90,60,'192.0.2.1','Проверка нулевого уровня'
    status.ips,status.connections={status.ip},1
    status.armed=arg[1]~='focusstop'
    status.holding=status.armed
    status.ipcWait=arg[1]=='ipcwait'
    status.waitWarning=arg[1]=='ipcwait' or arg[1]=='focuswarn'
    if not status.armed then status.stopReason='focus-lost' end
elseif arg[1] == 'cap' then
    status.connected,status.server,status.armed=true,true,true
    status.phoneA,status.phoneB,status.capA,status.capB=180,90,21,0
    status.sentA,status.sentB,status.ip,status.message=15,0,'192.0.2.1','DG-LAB 3.0 подключён'
elseif arg[1] == 'slot' or arg[1] == 'reconnect' or arg[1] == 'slot-hud' or arg[1] == 'faults' then
    status.waiting,status.server=true,true
    status.ip,status.connections='192.0.2.1',1
    status.state=arg[1]=='reconnect' and 'blocked' or 'await-device'
    status.message=arg[1]=='reconnect' and 'Проверка не удалась. Переподключите приложение'
        or 'Канал A: разомкнутая цепь (1); Канал B: разомкнутая цепь (1)'
    status.stopReason='phone-timeout'
    if variant=='faults' then status.message='Канал A: нет данных о перегреве; Канал B: разомкнутая цепь (1)' end
    if arg[1]=='slot-hud' then cfg.hud,hud=true,true end
elseif arg[1] == 'zero' then
    status.connected,status.server,status.armed,status.state=true,true,true,'await-zero'
    status.phoneA,status.phoneB,status.message=90,60,'Ожидание нуля DG-LAB'
elseif arg[1] == 'mute' or arg[1] == 'modzero' or arg[1] == 'mixed' or arg[1] == 'bothzero' then
    status.connected,status.server,status.zeroConfirmed=true,true,true
    status.phoneA,status.phoneB,status.ip,status.message=0,0,'192.0.2.1','Ноль подтверждён'
    status.ips,status.connections={status.ip},1
    if arg[1] == 'modzero' then cfg.limitA,cfg.limitB,status.phoneA,status.phoneB=0,0,90,60 end
    if arg[1] == 'mixed' then cfg.limitA,status.phoneA=0,90 end
    if arg[1] == 'bothzero' then cfg.limitA,cfg.limitB=0,0 end
elseif hud then
    cfg.hud,cfg.opacity,cfg.limitA,cfg.limitB=true,45,10,100
    game.current,game.max=5,17
    status.online,status.standby=false,true
end
local a,b=settings.preview(cfg,game,status)
local panel=require('panel').new('PUKEY DG-LAB',function()end)
panel.state:select(tonumber(variant) or ((variant=='advanced' or variant=='diagnostics') and 5 or variant=='gamewait-round' and 2 or
    ((variant=='ready' or variant=='zero' or variant=='ignore-open' or status.focusWait or status.waiting) and 1 or 2)))
panel:tick({open=not hud,cfg=cfg,status=status,game=game,previewA=a,previewB=b,notice=''})
print('</g></svg>')
