-- Test the main loop with a fake UE4SS host. All writes are directed
-- to temporary paths; there is no native launcher or network in this test.
package.path = 'mod/Scripts/?.lua;' .. package.path
local files = {}
local realopen = io.open
local dir = 'test-mailbox/'
local function path(name)
    if name:sub(1,#dir) ~= dir then return name end
    if not files[name] then files[name] = os.tmpname(); os.remove(files[name]) end
    return files[name]
end
local remove,rename = os.remove,os.rename
io.open = function(name,mode) return realopen(path(name),mode) end
os.remove = function(name) return remove(path(name)) end
os.rename = function(a,b) return rename(path(a),path(b)) end
local function read(name)
    local f=assert(io.open(dir..name,'rb'));local buf=f:read('a'); f:close();return buf
end
local function write(name,data)
    local f=assert(io.open(dir..name,'wb')); assert(f:write(data)); assert(f:close())
end
local settings=require('settings')
local cfg=settings.defaults()
assert(cfg.stopKey=='F8' and cfg.menuKey=='F9' and cfg.loss=='off' and not cfg.hud and not cfg.wave and cfg.language=='en')
assert(settings.load(dir..'settings.ini').language=='en')
assert(cfg.size==100 and not settings.set(cfg,'size',29) and settings.set(cfg,'size',150))
assert(not settings.set(cfg,'size',151) and settings.set(cfg,'size',30))
assert(not settings.set(cfg,'wave',true) and not cfg.wave)
assert(cfg.limitA==0 and cfg.limitB==0 and not cfg.manual and not cfg.armed)
assert(not settings.set(cfg,'armed',true) and not settings.set(cfg,'stopKey','F9'))
assert(not settings.set(cfg,'ip','1.2.3.400') and not settings.set(cfg,'limitA',201))
assert(not settings.set(cfg,'low',-1) and not settings.set(cfg,'high',25))
assert(settings.set(cfg,'ip','192.168.0.4'))
cfg.limitA,cfg.limitB=100,60
local g={phase='playing',max=10,current=7,round=1,reason='test'}
local a,b=settings.preview(cfg,g,{connected=false}); assert(a==70 and b==42)
local phone={connected=true,phoneA=50,phoneB=-1}
g.current,g.max=29,100
a,b=settings.preview(cfg,g,phone); assert(a==15 and b==0)
phone.armed,phone.phoneA,phone.phoneB,phone.capA,phone.capB=true,180,120,21,0
a,b=settings.preview(cfg,g,phone); assert(a==6 and b==0)
cfg.limitA=10; a,b=settings.preview(cfg,g,phone); assert(a==3 and b==0)
cfg.limitA=100; phone.armed=false
a,b=settings.preview(cfg,g,phone); assert(a==29 and b==17)
cfg.protocol,phone.armed=3,true
a,b=settings.preview(cfg,g,phone); assert(a==29 and b==17) -- V3 ignores latched V4 caps
cfg.protocol=4
for _,k in ipairs({'focusWait','waiting','revoking','holding'}) do
    phone[k]=true; a,b=settings.preview(cfg,g,phone); assert(a==0 and b==0); phone[k]=nil
end
g.current,g.max=5,10; cfg.manual,cfg.scaleMax=true,20
a,b=settings.preview(cfg,g,{connected=false}); assert(a==25 and b==15)
cfg.manual=false
assert(settings.save(dir..'settings.ini',cfg))
local c=settings.load(dir..'settings.ini'); assert(c.limitA==100 and c.ip==cfg.ip and not c.armed)
local serialized=read('settings.ini')
for _,id in ipairs({'en','ru','zh'}) do
    write('settings.ini',serialized:gsub('language=en','language='..id):gsub('wave=false','wave=true'))
    local legacy,err=settings.load(dir..'settings.ini')
    assert(not err and legacy.language==id and not legacy.wave and legacy.size==30 and legacy.limitA==100)
    assert(settings.save(dir..'settings.ini',legacy) and read('settings.ini')==serialized:gsub('language=en','language='..id))
end
for _,obsolete in ipairs({'keepStart=false\nperRound=true\n','keepStart=true\nperRound=false\n'}) do
    write('settings.ini',serialized:gsub('language=en\n','')..obsolete)
    local legacy,err=settings.load(dir..'settings.ini')
    assert(not err and legacy.language=='ru' and legacy.keepStart==nil and legacy.perRound==nil and legacy.limitA==100 and legacy.ip==cfg.ip)
    assert(settings.save(dir..'settings.ini',legacy) and read('settings.ini')==serialized:gsub('language=en','language=ru'))
end
write('settings.ini',serialized:gsub('language=en','language=unsupported'))
local normalized,err=settings.load(dir..'settings.ini');assert(not err and normalized.language=='ru' and normalized.limitA==100)
write('settings.ini',serialized..'keepStart=1\n')
local malformed,invalidFlag=settings.load(dir..'settings.ini');assert(invalidFlag and malformed.limitA==0)
write('settings.ini',serialized)
write('settings.ini',read('settings.ini')..'armed=true\n')
local bad,invalid=settings.load(dir..'settings.ini');assert(invalid and bad.limitA==0)
assert(settings.save(dir..'settings.ini',cfg))

local binds,loop,pre,post,launches,begins={},nil,nil,nil,0,0
Key=setmetatable({},{__index=function(_,k)return k end})
function RegisterKeyBind(k,fn) assert(not binds[k]); binds[k]=fn end
function RegisterLoadMapPreHook(fn) pre=fn end
function RegisterLoadMapPostHook(fn) post=fn end
function LoopInGameThreadWithDelay(ms,fn) assert(ms==50); loop=fn end
package.loadlib=function(lib,fn)
    assert(lib==dir..'PukeyLaunch.dll')
    if fn=='pukey_begin' then return function() begins=begins+1 end end
    assert(fn=='pukey_launch')
    return function() launches=launches+1 end
end
local panel,view,dispatch,lastKey={}
local renderHook,sampleHook,samples,gameWaitRequested = nil,nil,0,false
function panel:tick(v)
    view=v
    if renderHook then renderHook(v) end
end
function panel:key(name) lastKey=name;return false end
function panel:reset() self.resetCount=(self.resetCount or 0)+1 end
package.loaded.panel={new=function(title,fn)assert(title=='PUKEY DG-LAB');dispatch=fn;return panel end}
package.loaded.game={new=function()return {install=function()end,reset=function()end,sample=function(_, gameWait, ...)
    assert(type(gameWait)=='boolean' and select('#',...)==0)
    gameWaitRequested=gameWait
    samples=samples+1
    local snapshot=g
    if sampleHook then local f=sampleHook;sampleHook=nil;snapshot=f(gameWait) or snapshot end
    return snapshot
end} end}
local source=assert(realopen('mod/Scripts/main.lua','rb'));local text=source:read('a');source:close()
assert(load(text,'@'..dir..'Scripts/main.lua'))()
assert(not loop() and not view.open and launches==0)
loop();loop() -- one ordinary game read without any controller challenge
assert(samples==1 and not gameWaitRequested and launches==0 and view.game==g)
local function status(turn,armed,epoch,focus)
    local data=('session=%s\nturn=%d\nepoch=%d\nserver=true\nconnected=true\nwaiting=false\narmed=%s\nholding=%s\nready=%s\ncheckOnly=false\nignoreOpen=false\nzeroConfirmed=false\nmessage=ok\nips=10.10.2.3\nip=10.10.2.3\nqr=\nphoneA=100\nphoneB=60\nsentA=0\nsentB=0\nseconds=0.00\nend=%d\n'):format(string.rep('a',32),turn,epoch or 1,tostring(armed),tostring(focus==true and armed),tostring(not armed and focus~=true),turn)
    if not armed and not focus then data=data:gsub('zeroConfirmed=false','zeroConfirmed=true') end
    if focus~=nil then data='focusWait='..tostring(focus)..'\n'..data end
    write('status.txt', data)
end
local function command()return read('frame.txt'):match('^%x+ %d+ (%w+) ') end
local function noFrame()
    local f=io.open(dir..'frame.txt','rb')
    if f then f:close();return false end
    return true
end
local function extend(extra)
    write('status.txt',extra..read('status.txt'))
end
status(1,false); binds.F9();loop();assert(view.open and launches==1 and command()=='stop')
binds.UP_ARROW();loop();assert(lastKey=='UP')
status(2,false);loop();loop();assert(view.status.online and view.previewA==50)
dispatch('start');status(3,false,2);loop();assert(command()=='stop','changed slot accepted start')
loop();dispatch('start');status(4,false,2);loop();assert(command()=='tick') -- ack, no replay of the click
loop();dispatch('start');assert(view.notice:find('automatically',1,true))
dispatch('set','language','ru');status(5,false,2);loop()
assert(command()=='start','display-only language setting altered a pending Start')
assert(view.notice:find('автоматически',1,true) and settings.load(dir..'settings.ini').language=='ru')
dispatch('set','language','zh')
assert(view.notice:find('自动恢复',1,true) and settings.load(dir..'settings.ini').language=='zh')
status(6,true,2);loop();loop();assert(view.status.armed)
-- A missed status cannot hide a local transition; send an unknown 0/0
-- instead of a potentially premature playing frame or a destructive Stop.
g.phase='paused';loop();loop();g.phase='playing';status(7,true,2);loop();loop()
assert(command()=='tick' and read('frame.txt'):find(' unknown 1 0 0 ',1,true))
status(8,false,2);binds.ESCAPE();loop();assert(not view.open)
binds.F9();loop();status(9,false,2);loop();loop()
dispatch('start');binds.F8();binds.F9();status(10,false,2);loop();assert(command()=='stop' and view.open)
dispatch('set','stopKey','F7');assert(settings.load(dir..'settings.ini').stopKey=='F7')
binds.F9();loop();assert(not view.open);status(11,true,2);binds.F7();loop();assert(command()=='stop')
status(12,true,2);pre();assert(command()=='stop' and panel.resetCount==1);loop();post();loop() -- F7 is still pending
assert(begins==1,'map hooks rotated the mod identity')
-- The map hook closed the panel: unverified previews are still local and a
-- synthetic click without displayed readiness is never accepted.
assert(not view.open)
cfg.limitA,cfg.limitB=10,100
g={phase='unknown',reason='unbound_players',round=0,current=0,max=0,preview={current=7,max=16}}
a,b=settings.preview(cfg,g,{connected=false}); assert(a==4 and b==44)
status(13,false,2);loop();loop();dispatch('start');status(14,false,2);loop();loop()
assert(view.game==g and view.previewA==44 and view.previewB==26)
assert(command()~='start' and read('frame.txt'):find(' unknown 0 0 0 ',1,true))
g.reason,g.preview.current='player_world',6
a,b=settings.preview(cfg,g,{connected=false}); assert(a==4 and b==38)
status(15,false,2);loop();loop();dispatch('start');status(16,false,2);loop();loop()
assert(command()~='start' and read('frame.txt'):find(' unknown 0 0 0 ',1,true))
-- No local timer on an open server. Even with a UI-only loss the wire
-- contains the original rejected sample, never the visual levels.
dispatch('set','loss','each')
g.outcome,g.time,g.round='loss',10,1
status(17,false,2);loop();loop()
assert(not view.trial and view.previewA==0 and read('frame.txt'):find(' unknown 1 0 0 ',1,true))
local function offline(n)
    status(n,false,2)
    write('status.txt',read('status.txt'):gsub('server=true','server=false'):gsub('connected=true','connected=false'):gsub('ready=true','ready=false'))
    loop();loop()
end
offline(18); offline(19); assert(not view.trial)
g.round=2;offline(20);assert(view.trial and view.previewA==50)
binds.F7();offline(21);assert(not view.trial and view.previewA==0)
g.time=11;offline(22);assert(not view.trial)
local t={};cfg.loss='gameover'
assert(not settings.trial(t,cfg,g,{}))
g.outcome='bust';assert(not settings.trial(t,cfg,g,{}))
g.outcome='gameover';assert(settings.trial(t,cfg,g,{}).seconds==cfg.duration)
g.outcome=nil;assert(not settings.trial(t,cfg,g,{}))
g.outcome='gameover';assert(not settings.trial(t,cfg,g,{}))
g.round,g.time=3,20;assert(settings.trial(t,cfg,g,{}))
g.outcome,g.time=nil,21;assert(not settings.trial(t,cfg,g,{}) and t.done)
g.outcome,g.time='gameover',22;assert(not settings.trial(t,cfg,g,{})) -- no replay in the same round
dispatch('openUnloaded');status(23,false,3);loop();assert(command()=='openUnloaded')
assert(not read('settings.ini'):find('ignoreOpen',1,true))
local l=require('link').new(dir);l.active=true
g={phase='idle',round=0,current=0,max=0}
status(23,false);l:step(l:capture(),cfg,g);status(24,false);l:step(l:capture(),cfg,g)
status(25,false);l:step(l:capture(),cfg,g,'start');assert(command()=='start' and read('frame.txt'):find(' 100 end\n',1,true))
status(26,true);l:step(l:capture(),cfg,g);l:step(l:capture(),cfg,g);status(27,true);l:step(l:capture(),cfg,g);assert(command()=='tick')
l:step(l:capture(),cfg,g,'stop');status(28,true);l:step(l:capture(),cfg,g);assert(command()=='stop')
status(29,false);l:step(l:capture(),cfg,g);status(30,false);l:step(l:capture(),cfg,g,'start')
assert(command()=='start')
local function diagnostics(turn,code,trace)
    status(turn,false)
    write('status.txt',('connections=2\nstopReason=%s\ndiagnostic=%s\n'):format(code,trace)..read('status.txt'))
    l:step(l:capture(),cfg,g)
    return l.status
end
local reason='V4 B t4 cancelled proof=false'
local trace='ipc ms turnAge=100 lastAcceptedAge=101 '..reason..' seq=42 batch=2 age=10'
local s=diagnostics(31,reason,trace)
assert(s.stopReason==reason and s.diagnostic==trace and s.connections==2 and s.gapMS)
s=diagnostics(32,'private-slot','V4 '..string.rep('f',32))
assert(s.stopReason=='unknown' and s.diagnostic=='')
assert(diagnostics(33,'ipc-expired','ws://127.0.0.1/').diagnostic=='')
trace='ipc ms turnAge=100 lastAcceptedAge=101 V4 B-zero-before-clear source=patch obsB=0 priorB=6 readB=7 ageB=40 proof=false batch=252' ..
    ' A target=1 changed=250 echo=251 t4=514 t0=0 ack4=512 ack0=0 prev=512 ms=25' ..
    ' B target=6 changed=250 echo=251 t4=515 t0=0 ack4=511 ack0=0 prev=513 ms=40'
s=diagnostics(34,'phone-protocol',trace)
assert(s.stopReason=='phone-protocol' and s.diagnostic==trace)
for i,source in ipairs({'snapshot','get'}) do
    local reason='V4 A-level-mismatch source='..source..' obsA=8 priorA=8 readA=10 ageA=28 obsB=6 priorB=0 readB=6 ageB=9999999999'
    local result=diagnostics(34+i,'phone-level',reason)
    assert(result.stopReason=='phone-level' and result.diagnostic==reason)
end
for i,code in ipairs({reason..' private', 'V4 B t4 missing proof=false', 'V4 B t4 cancelled proof=maybe',
                       'V4 B t4 cancelled replace=false proof=false'}) do
    assert(diagnostics(36+i,code,'').stopReason=='unknown',code)
end
-- The same Start spans draw, finish and a verified replay.
status(41,true);l:step(l:capture(),cfg,{phase='draw',round=1,current=17,max=16,reason='confirmed'})
status(42,true);l:step(l:capture(),cfg,{phase='finished',round=1,current=0,max=0,reason='draw_restart'})
assert(command()=='tick' and read('frame.txt'):find(' finished 1 0 0 ',1,true))
status(43,true);l:step(l:capture(),cfg,{phase='playing',round=2,current=0,max=16,reason='active'})
assert(command()=='tick' and read('frame.txt'):find(' playing 2 0 16 ',1,true))
-- Edit after publication, before the bridge claims the Start frame.
g={phase='playing',max=10,current=5,round=3,reason='test'}
status(40,false,4);if not view.open then binds.F9() end;loop();loop()
status(41,false,4);loop();loop()
status(42,false,4);dispatch('start');loop();assert(command()=='start')
dispatch('set','limitA',0);loop()
assert(command()=='stop' and read('frame.txt'):find(' playing 3 5 10 0 ',1,true))
status(43,true,4);loop();loop();assert(command()=='stop')
local realrename=os.rename
for _,act in ipairs({'tick','start','stop','closeServer'}) do
    local link=require('link').new(dir);link.active=true
    status(31,false);link:step(link:capture(),cfg,g);status(32,false);link:step(link:capture(),cfg,g)
    os.rename=function()return nil,'File exists',17 end
    status(33,false);link:step(link:capture(),cfg,g,act)
    assert(not link.status.online and link.status.message:find('rename:17',1,true))
    os.rename=realrename
    link:step(link:capture(),cfg,g,act=='closeServer' and 'stop' or nil)
    assert(command()==(act=='closeServer' and 'closeServer' or 'stop'))
    status(34,false);link:step(link:capture(),cfg,g)
    assert(command()==(act=='closeServer' and 'closeServer' or 'tick'))
end
-- The old bartender flag and changing max are confined to Game diagnostics.
-- The same round survives each bar and pause frame; only a clean start has
-- a new round/scalar pair on the wire.
do
    local link=require('link').new(dir);link.active=true
    local turn=60
    local function frame(phase,round,current,max,act,wanted,armed)
        status(turn,armed==true); turn=turn+1
        link:step(link:capture(),cfg,{phase=phase,round=round,current=current,max=max},act)
        assert(command()==wanted and read('frame.txt'):find((' %s %d %d %d '):format(phase,round,current,max),1,true))
    end
    frame('playing',1,5,16,nil,'stop') -- first handshake
    frame('win',1,8,16,nil,'tick',true)
    frame('win',1,8,17,nil,'tick',true)
    frame('idle',1,0,0,nil,'tick',true) -- old ASC still loaded
    frame('idle',1,0,0,nil,'tick',true) -- old ASC unloaded
    frame('paused',1,0,0,nil,'tick',true)
    frame('idle',1,0,0,nil,'tick',true)
    frame('playing',2,0,17,nil,'tick',true)
end
-- Focus state changes readiness and presentation, not action vocabulary or
-- game telemetry. Resume is a tick on a fresh challenge; the bridge owns it.
local transcript,realprint={},print
print=function(line)
    assert(line:find('[PUKEY DG-LAB] ',1,true)==1, 'unexpected mod log prefix')
    transcript[#transcript+1]=line
end
local function logged(fragment) return table.concat(transcript):find(fragment,1,true) end
local function focusStatus(n,armed,epoch,focus,reason)
    status(n,armed,epoch,focus)
    if reason then write('status.txt','stopReason='..reason..'\n'..read('status.txt')) end
    loop();loop()
end
g={phase='playing',max=10,current=5,round=3,reason='test'}
assert(view.open)
focusStatus(80,false,5,false); focusStatus(81,false,5,false)
assert(view.status.ready and not view.status.focusWait)
dispatch('start'); focusStatus(82,false,6,true)
assert(command()=='stop' and view.status.focusWait and not view.status.ready and logged('V4 server: focus-wait'))
dispatch('start'); focusStatus(83,false,6,true,'focus-lost')
assert(command()=='tick' and view.stopReason=='focus-lost' and logged('stop: focus-lost'))
focusStatus(84,false,7,false,'focus-lost')
assert(command()=='tick' and view.status.ready and not view.status.focusWait)
loop() -- render the new readiness before accepting a new manual click
dispatch('start'); focusStatus(85,false,7,false); assert(command()=='start')
focusStatus(86,true,8,true)
assert(command()=='tick' and view.status.armed and view.status.holding and view.status.focusWait)
binds.F7(); focusStatus(87,true,8,true); assert(command()=='stop')
focusStatus(88,false,9,true,'lua-stop')
assert(view.stopReason=='lua-stop' and logged('stop: lua-stop'))
status(89,true,10,true);extend('ipcWait=true\nwaitWarning=true\ncapA=21\ncapB=0\n');loop();loop()
assert(view.status.ipcWait and view.status.waitWarning and view.previewA==0 and logged('V4 server: ipc-wait warning'))
dispatch('closeServer');binds.F7();status(90,true,10,true);loop();loop()
assert(command()=='closeServer','F8 downgraded a simultaneous close')
status(91,false,11);write('status.txt',read('status.txt'):gsub('server=true','server=false'):gsub('connected=true','connected=false'):gsub('ready=true','ready=false'))
loop();loop();assert(command()=='tick')
for i,code in ipairs({'rpc-timeout','proof-exhausted','bluetooth-down','device-offline'}) do
    status(91+i,false,11)
    local stopped = ({'phone-timeout','phone-zero-timeout','phone-protocol','phone-protocol'})[i]
    write('status.txt',read('status.txt'):gsub('connected=true','connected=false'):gsub('ready=true','ready=false')
        :gsub('zeroConfirmed=true','zeroConfirmed=false'):gsub('waiting=false','waiting=true'):gsub('message=ok','message=Private slot and QR'))
    extend(('state=blocked\nconnections=1\nstopReason=%s\ndiagnostic=V4 %s\n'):format(stopped,code))
    loop();loop();assert(view.status.waiting and not view.status.connected and not view.status.ready and command()=='tick')
    assert(logged('V4 server: blocked') and logged('diagnostic: V4 '..code))
end
-- A zero proof on a connected socket can keep the existing permission. It
-- is a display state, not a way to accept a new or stale Start or suppress F8.
status(96,true,12)
local proofTrace='V4 proof-recheck source=get phase=await-zero targetA=0 targetB=0 obsA=0 obsB=0 limitA=20 limitB=75 statusA=1 statusB=1 bluetooth=true proof=true ignored=39 get1=stale-zero get2=stale-zero get3=stale-zero'
extend('state=await-zero\ndiagnostic='..proofTrace..'\n')
loop();loop()
assert(logged('diagnostic: '..proofTrace))
assert(view.status.state=='await-zero' and view.status.armed and not view.status.holding and not view.status.ready)
assert(command()=='tick' and logged('V4 server: await-zero') and view.stopReason==nil)
dispatch('start');binds.F7();loop();loop()
assert(command()=='stop' and view.status.revoking)
focusStatus(97,false,13,false,'phone-zero')
assert(view.status.state==nil and view.stopReason=='phone-zero' and logged('stop: phone-zero '))
focusStatus(98,false,13,false,'phone-level 192.0.2.1 private-id')
assert(view.stopReason=='unknown' and not logged('192.0.2.1') and not logged('private-id'))
assert(logged('stop: phone-zero-timeout '))
assert(not logged('Private slot') and not logged('transport:'))
print=realprint

-- Rotate turn synchronously in code that can stall in Unreal. Run exactly to
-- the game read, not one extra polling callback that could hide a stale reply.
do
    local saved = g
    local function toSample()
        local before=samples
        loop()
        if samples==before then loop() end
        assert(samples==before+1)
    end
    local function playing(current) return {phase='playing',max=10,current=current,round=3,reason='test'} end
    local paused={phase='paused',max=0,current=0,round=3,reason='pause'}
    local function frame(turn,cmd,phase,current,max)
        local data=read('frame.txt')
        assert(data:match('^%x+ '..turn..' '..cmd..' ') and
            data:find((' %s 3 %d %d '):format(phase, current,max),1,true),data)
    end

    -- Zero proof may publish a new epoch during sampling or drawing. Neither
    -- delay may turn the pre-proof game frame into the post-proof response.
    for i,where in ipairs({'sample','render'}) do
        local n = 100+i*2
        g=playing(4);status(n,true,25);extend('state=await-zero\n')
        local function proveZero()
            status(n+1,true,26)
            write('status.txt',read('status.txt'):gsub('holding=false','holding=true'):gsub('zeroConfirmed=false','zeroConfirmed=true'))
            extend('state=await-game\n');g=playing(3)
        end
        if where=='sample' then sampleHook=proveZero
        else renderHook=function(v) if v.game==g then renderHook=nil;proveZero() end end end
        toSample();frame(n,'tick','playing',4,10)
        toSample();frame(n+1,'tick','playing',3,10)
        assert(view.status.state=='await-game' and view.status.zeroConfirmed and view.status.holding)
    end

    -- Audit reproduction: while drawing playing 9/10, the bridge enters IPC
    -- hold and posts a new turn; the next game observation is already paused.
    g=playing(9);status(200,true,12);toSample()
    g=playing(9)
    renderHook=function(v)
        if v.game~=g then return end
        renderHook=nil
        status(205,true,13,true);extend('ipcWait=true\nwaitWarning=true\n')
        g=paused
    end
    status(201,true,12);toSample();assert(not renderHook)
    frame(201,'tick','playing',9,10)
    toSample();frame(205,'tick','paused',0,0)
    g=playing(4);status(206,false,14);toSample()
    frame(206,'tick','playing',4,10)

    -- A turn may also change after sampling starts but before Unreal returns.
    status(207,false,14)
    sampleHook=function() status(208,false,15);g=playing(3) end
    toSample();frame(207,'tick','playing',4,10)
    toSample();frame(208,'tick','playing',3,10)

    -- Do not reread after an absent or malformed initial request. Malformed
    -- status still latches Stop; mere absence permits one unchanged miss.
    for i,invalidStatus in ipairs({false,true}) do
        os.remove(dir..'status.txt');os.remove(dir..'frame.txt')
        if invalidStatus then write('status.txt','turn=210\nend=0\n') end
        local n=208+i
        sampleHook=function() status(n,true,15);g=playing(i) end
        toSample();assert(noFrame(),'accepted a request published inside an uncaptured sample')
        toSample();frame(n,invalidStatus and 'stop' or 'tick','playing',i,10)
    end

    -- Input on the odd callback samples too, using the request captured
    -- before that sample. The next frame is new telemetry, not a Start retry.
    status(211,false,16);toSample()
    loop() -- repaint readiness, then reach the next even callback with a valid turn
    status(212,false,16);toSample()
    renderHook=function(v)
        if not v.status.ready then return end
        renderHook=nil
        dispatch('start')
    end
    status(213,false,16)
    sampleHook=function() status(214,true,17);g=playing(6) end
    loop();assert(not renderHook and not sampleHook)
    frame(213,'start','playing',2,10)
    toSample();frame(214,'tick','playing',6,10)

    -- An out-of-band network setting update also keeps its own request.
    dispatch('set','ip','192.168.0.5');status(215,true,17)
    sampleHook=function() status(216,true,18);g=playing(7) end
    loop();assert(not sampleHook);frame(215,'tick','playing',6,10)
    assert(read('frame.txt'):find(' 192.168.0.5 ',1,true))
    toSample();frame(216,'tick','playing',7,10)

    -- Input can arrive while the odd callback is reading Unreal. F7 is this
    -- fixture's remapped F8; it must replace the queued refresh, not wait.
    dispatch('refresh');status(217,true,18)
    sampleHook=function() status(218,true,19,true);binds.F7() end
    loop();assert(not sampleHook);frame(217,'stop','playing',7,10)
    toSample();frame(218,'stop','playing',7,10)

    -- A concurrent close still wins on the
    -- captured, now stale turn; losing the file must not lose the close.
    dispatch('closeServer');status(219,true,19,true)
    sampleHook=function() status(220,true,19,true);binds.F7() end
    loop();assert(not sampleHook);frame(219,'closeServer','playing',7,10)
    os.remove(dir..'frame.txt')
    toSample();frame(220,'closeServer','playing',7,10)

    -- LoadMap can interrupt even our sample, or rendering after a sample.
    -- A synchronous pre+post must not let the outer callback undo the Stop.
    for i,hook in ipairs({'sample','render'}) do
        local n=220+2*i
        local function map()
            status(n,true,19,true)
            pre();post();g=paused
        end
        if hook=='sample' then sampleHook=map
        else renderHook=function(v) if v.game==g then renderHook=nil;map() end end end
        status(n-1,true,19,true);toSample();assert(not sampleHook and not renderHook)
        frame(n,'closeServer','unknown',0,0)
        assert(not view.open and view.game.phase=='unknown')
        g=playing(6)
    end
    g=saved
end

-- Old status lacks the optional display flag. A present but malformed flag
-- or contradictory readiness/state is rejected, never used to answer Start.
local focusLink=require('link').new(dir);focusLink.active=true
status(89,false);focusLink:step(focusLink:capture(),cfg,g)
status(90,false);focusLink:step(focusLink:capture(),cfg,g)
assert(focusLink.status.online and focusLink.status.ready and focusLink.status.focusWait==false and focusLink.status.gameWait==false)
for _,bad in ipairs({{'focusWait=true','focusWait=maybe'},{'ready=false','ready=true'},
    {'server=true','server=false'},{'checkOnly=false','checkOnly=true'}}) do
    status(91,false,10,true)
    write('status.txt',read('status.txt'):gsub(bad[1],bad[2]))
    focusLink:step(focusLink:capture(),cfg,g,'start')
    assert(focusLink.turn==90 and command()~='start')
end
status(91,true,10,true)
write('status.txt',read('status.txt'):gsub('holding=true','holding=false'))
focusLink:step(focusLink:capture(),cfg,g); assert(focusLink.turn==90 and command()~='start')
status(91,false,10,true);focusLink:step(focusLink:capture(),cfg,g)
assert(command()=='stop' and focusLink.status.focusWait)

-- Optional paired caps and optional wait detail must fail closed if malformed.
for i,test in ipairs({
    {'capA=21\ncapB=0\n',true}, {'capA=21\n',false}, {'capA=21.5\ncapB=0\n',false},
    {'capA=-1\ncapB=0\n',false}, {'capA=201\ncapB=0\n',false}, {'capA=101\ncapB=0\n',false},
    {'capA=0\ncapB=0\n',false}, {'ipcWait=maybe\n',false}, {'waitWarning=true\n',false}, {'ipcWait=true\n',false},
    {'gameWait=maybe\n',false}, {'gameWait=true\n',false},
}) do
    local link=require('link').new(dir);link.active=true
    local n=i*100
    status(n,false);link:step(link:capture(),cfg,g)
    status(n+1,false);link:step(link:capture(),cfg,g)
    status(n+2,false);extend(test[1]);link:step(link:capture(),cfg,g)
    assert((link.turn==n+2)==test[2], test[1])
    if test[2] then assert(link.status.capA==21 and link.status.capB==0 and link.status.ready)
    else assert(link.urgent=='stop' and not link.status.ready) end
end

-- Status enums are independent of text. Unknown values and contradictory
-- Start readiness fail closed. Empty/missing state is allowed for V3.
do
    local link=require('link').new(dir);link.active=true
    status(1,false);link:step(link:capture(),cfg,g)
    status(2,true);extend('state=await-zero\n');link:step(link:capture(),cfg,g)
    assert(link.status.state=='await-zero' and not link.status.ready and link.status.message=='ok')
    status(3,false);extend('state=\n');link:step(link:capture(),cfg,g)
    assert(link.status.online and not link.status.state and link.status.ready)
    for _,state in ipairs({'private-id','await-zero','await-game','blocked'}) do
        status(4,false);extend('state='..state..'\n');link:step(link:capture(),cfg,g,'start')
        assert(link.turn==3 and link.urgent=='stop' and not link.status.ready and command()~='start')
    end
end

-- GameWait reports either pending proof (last sent levels may still be
-- nonzero) or a verified 0/0. Neither can have a running pattern.
for _,example in ipairs({
    {'await-zero',false,15,9,0,true}, {'await-zero',false,0,0,0,true}, {'await-game',true,0,0,0,true},
    {'active',true,15,9,3,false}, {'active',false,0,0,0,false}, {'',false,0,0,0,false},
    {'await-zero',true,0,0,0,false}, {'await-zero',false,0,0,1.25,false},
    {'await-zero',false,-1,0,0,false}, {'await-zero',false,0,0.5,0,false},
    {'await-game',false,0,0,0,false}, {'await-game',true,1,0,0,false},
    {'await-game',true,0,1,0,false}, {'await-game',true,0,0,3,false},
}) do
    local phase,proof,a,b,seconds,valid=table.unpack(example)
    local link=require('link').new(dir);link.active=true
    status(1,false);link:step(link:capture(),cfg,g)
    status(2,true);link:step(link:capture(),cfg,g)
    status(3,true,8,true)
    local data=read('status.txt'):gsub('zeroConfirmed=false','zeroConfirmed='..tostring(proof))
        :gsub('sentA=0','sentA='..a):gsub('sentB=0','sentB='..b):gsub('seconds=0.00','seconds='..seconds)
    write('status.txt',('gameWait=true\nstate=%s\n'):format(phase)..data)
    local ticket=link:capture()
    assert((not ticket.invalid)==valid,('game wait %s %s %s/%s %s'):format(phase,tostring(proof),a,b,seconds))
    link:step(ticket,cfg,g)
    if valid then
        local s=link.status
        assert(link.turn==3 and not link.urgent and s.gameWait and s.zeroConfirmed==proof and s.sentA==a and s.sentB==b)
    else
        assert(link.turn==2 and link.urgent=='stop' and not link.status.gameWait and not link.status.zeroConfirmed)
    end
end

-- Status is also used before the app connects. A valid current QR gets the
-- local directory prefix; paths from malformed status never reach the panel.
do
    local link=require('link').new(dir);link.active=true
    local function qrStatus(n,name)
        status(n,false)
        write('status.txt',read('status.txt'):gsub('connected=true','connected=false'):gsub('ready=true','ready=false')
            :gsub('qr=\n',function() return 'qr='..name..'\n' end))
        link:step(link:capture(),cfg,g)
    end
    local qr='pair-'..string.rep('f',32)..'.png'
    qrStatus(1,qr);qrStatus(2,qr)
    assert(link.status.online and link.status.qr==dir..qr)
    qrStatus(3,'../'..qr);assert(link.turn==2 and link.urgent=='stop')
    qrStatus(3,'');assert(link.status.qr=='' and link.turn==3)
end

-- Model a lost file at each turn rotation. Merely writing/advancing a turn
-- must not eat F8 or turn close into Stop. An ack requires a newer status.
for _,act in ipairs({'stop','closeServer'}) do
    local link=require('link').new(dir);link.active=true
    status(100,false);link:step(link:capture(),cfg,g)
    status(101,true,7,true);extend('ipcWait=true\n');link:step(link:capture(),cfg,g)
    assert(command()=='tick')
    link:step(link:capture(),cfg,g);assert(command()=='tick' and not link.urgent) -- one unchanged miss
    link:step(link:capture(),cfg,g,act);assert(command()==act and link.urgent==act and link.status.revoking)
    os.remove(dir..'frame.txt')
    status(102,true,7,true);extend('ipcWait=true\nwaitWarning=true\n');link:step(link:capture(),cfg,g,'start')
    assert(command()==act and link.urgent==act and link.status.revoking and not link.status.ready)
    os.remove(dir..'frame.txt')
    status(104,true,7,true);extend('waitWarning=true\n');link:step(link:capture(),cfg,g)
    assert(command()==act and link.status.focusWait)
    status(105,false,8,true);link:step(link:capture(),cfg,g)
    if act=='stop' then assert(command()=='tick' and not link.urgent and link.status.focusWait)
    else
        assert(command()=='closeServer' and link.status.revoking and link.urgent==act)
        status(106,false,8)
        write('status.txt',read('status.txt'):gsub('server=true','server=false'):gsub('connected=true','connected=false'):gsub('ready=true','ready=false'))
        link:step(link:capture(),cfg,g); assert(command()=='tick' and not link.urgent and not link.status.server)
    end
end

-- The adapter classifies the fresh ticket with one boolean. Unknown carries
-- 0/0 regardless of retained preview, even while the old Start is armed.
do
    g={phase='unknown',round=3,current=5,max=10,reason='test',preview={current=6,max=10}}
    status(300,false,20)
    write('status.txt',read('status.txt'):gsub('server=true','server=false'):gsub('connected=true','connected=false'):gsub('ready=true','ready=false'))
    loop();loop() -- acknowledge the prior close
    status(301,false,20);loop();loop()
    assert(view.game==g and read('frame.txt'):find(' unknown 3 0 0 ',1,true))
    local words=0
    for _ in read('frame.txt'):gmatch('%S+') do words=words+1 end
    assert(words==21 and command()=='tick')
    assert(not gameWaitRequested and not view.status.gameWait)
    status(302,true,21,true);extend('gameWait=true\nstate=await-zero\nwaitWarning=true\n')
    sampleHook=function(gameWait)
        assert(gameWait and not view.status.gameWait,'read used the prior display state')
        status(303,false,22,true);extend('stopReason=phone-zero-timeout\n')
    end
    loop();loop();assert(not sampleHook and gameWaitRequested and read('frame.txt'):match('^%x+ 302 '))
    assert(view.status.gameWait and view.status.holding and not view.status.ready)
    loop();loop();assert(view.stopReason=='phone-zero-timeout' and not view.status.gameWait and not gameWaitRequested)
end

-- Missing/reused tickets cannot clear the telemetry guard during any armed
-- wait; only fresh status can. A gap does not become a Stop, even if Lua is
-- still running and sees more than the old limit of 30 misses.
do
    local playing={phase='playing',round=3,current=5,max=10,reason='test'}
    local gap={phase='unknown',round=3,current=0,max=0,reason='changed'}
    g=playing
    for i,kind in ipairs({'missing','used','older'}) do
        local turn=310+i*10
        status(turn,true,23,true);extend('ipcWait=true\nstate=await-zero\n');loop();loop()
        assert(command()=='tick' and view.status.ipcWait and gameWaitRequested)
        os.remove(dir..'frame.txt')
        if kind=='missing' then os.remove(dir..'status.txt')
        else status(kind=='used' and turn or turn-1,true,23) end
        sampleHook=function(gameWait)
            assert(gameWait,kind..' request cleared the active wait guard')
            return gap
        end
        loop();loop();assert(not sampleHook and view.game==gap and not view.status.revoking)
        if kind=='missing' then assert(noFrame(),'published without a captured challenge')
        else assert(command()=='tick' and read('frame.txt'):find(' unknown 3 0 0 ',1,true)) end
        if kind=='used' then binds.F7() end
        for _=1,70 do loop() end
        assert(gameWaitRequested and not view.status.online and view.status.uncertain,'offline display dropped the wait guard')
        if kind=='missing' then
            local before=launches
            dispatch('openServer');assert(launches==before+1,'offline menu did not offer an explicit retry')
        end
        if kind=='older' then binds.F7() end
        status(turn+1,true,23,true);extend('gameWait=true\nstate=await-zero\n');loop();loop()
        local expected=kind=='missing' and 'tick' or 'stop'
        assert(gameWaitRequested and command()==expected,'misses discarded the server or lost F7')
        status(turn+2,kind=='missing',24);loop();loop()
        assert(not gameWaitRequested and not view.status.revoking and not view.status.uncertain and command()=='tick','fresh status did not clear the guard/latch')
    end
end

-- Permission is not disproved by a missing or stale reply, even if the
-- bridge consumed Start and its very first armed reply went missing.
do
    local game={phase='unknown',round=0,current=0,max=0}
    local policy=settings.defaults()
    policy.loss,policy.limitA='each',40
    local function session(version,kind)
        policy.protocol=version
        local link=require('link').new(dir);link.active=true
        local sample=version==4 and game or {phase='idle',round=0,current=0,max=0}
        for n=1,2 do status(n,false);link:step(link:capture(),policy,sample) end
        status(3,kind=='armed',1,kind=='armed' and version==4)
        if kind=='armed' and version==4 then extend('gameWait=true\nstate=await-zero\n') end
        link:step(link:capture(),policy,sample,kind=='pending' and 'start' or nil)
        if kind=='pending' then
            assert(command()=='start')
            if version==4 then assert(link.status.uncertain and not link.status.ready and not link.status.zeroConfirmed) end
        end
        return link,sample
    end
    for _,kind in ipairs({'idle','pending','armed'}) do
        for _,version in ipairs({3,4}) do
            for _,missing in ipairs({false,true}) do
                local link,sample=session(version,kind)
                -- A stale, even explicitly disarmed, turn is not confirmation.
                status(3,false)
                for _=1,5 do link:step(missing and {} or link:capture(),policy,sample) end
                local risk=version==4 and kind~='idle'
                local s=link.status
                assert(not s.online and not s.armed and not s.ready and not s.zeroConfirmed)
                assert((s.uncertain==true)==risk and not link.urgent)
                local event={phase='loss',outcome='loss',round=1,time=15}
                local trial={}
                assert((settings.trial(trial,policy,event,s)~=nil)==not risk)
                if risk then
                    assert(not settings.trial(trial,policy,event,{}),'uncertain loss replayed as simulation')
                    status(4,true,2,true);extend('gameWait=true\nstate=await-zero\n')
                    link:step(link:capture(),policy,game)
                    assert(command()=='tick' and link.status.online and link.status.armed and not link.status.uncertain)
                    for _=1,5 do link:step({},policy,game) end
                    link:step({},policy,game,'stop') -- F8 during silence
                    assert(link.status.uncertain and link.status.revoking and link.urgent=='stop')
                    status(5,true,2);link:step(link:capture(),policy,game)
                    assert(command()=='stop' and link.status.uncertain and link.status.revoking)
                    status(6,false,3);link:step(link:capture(),policy,game)
                    assert(command()=='tick' and not link.status.uncertain and not link.urgent and not link.status.armed)
                    for _=1,5 do link:step({},policy,game) end
                    assert(not link.status.uncertain,'old risk survived confirmed disarm')
                end
            end
        end
    end
    local link=session(4,'armed')
    status(4,true,1,true);extend('gameWait=true\nstate=await-zero\n')
    os.rename=function()return nil,'File exists',17 end
    link:step(link:capture(),policy,game)
    os.rename=realrename
    assert(link.status.uncertain and link.status.revoking and not link.status.online)
    local function rotate(n)
        status(n,false)
        write('status.txt',read('status.txt'):gsub(string.rep('a',32),string.rep('b',32)))
        link:step(link:capture(),policy,game)
    end
    rotate(1);assert(command()=='stop' and link.status.uncertain,'single leftover file cleared the risk')
    rotate(2);assert(not link.status.uncertain and not link.status.revoking)
end

-- A routine map load sends a pause on a used challenge without revoking
-- Start. F7 arriving during the load still replaces it and survives return.
do
    local playing={phase='playing',round=3,current=7,max=16}
    g=playing;status(350,true,24);loop();loop()
    pre();assert(command()=='tick' and read('frame.txt'):find(' unknown 3 0 0 ',1,true))
    binds.F7();loop();assert(command()=='stop')
    post();status(351,true,25);loop();loop();assert(command()=='stop')
    status(352,false,26);loop();loop();assert(command()=='tick' and not view.status.revoking)
    status(353,true,27);loop();loop()
    status(354,true,27);renderHook=function() renderHook=nil;error('mock render failure') end
    loop();assert(command()=='stop' and not view.open)
    status(355,false,28);loop();loop();assert(command()=='tick' and not view.status.revoking)
end

-- V4 permission is independent of the displayed and newly sampled phases.
-- A preview never substitutes for the missing game sample on the wire.
do
    g={phase='unknown',round=0,current=9,max=12,reason='test',preview={current=9,max=12}}
    status(360,false,30);binds.F9();loop();loop()
    status(361,false,30);loop();loop()
    assert(view.open and view.status.ready and view.cfg.stopKey=='F7')
    dispatch('start');status(362,false,30);loop()
    assert(command()=='start' and read('frame.txt'):find(' unknown 0 0 0 ',1,true))
    assert(view.notice:find('自动恢复',1,true) and view.notice:find('F7',1,true))
    local function waiting(n,confirmed)
        status(n,true,31,true)
        if confirmed then write('status.txt',read('status.txt'):gsub('zeroConfirmed=false','zeroConfirmed=true')) end
        extend('gameWait=true\nwaitWarning=true\nstate='..(confirmed and 'await-game' or 'await-zero')..'\n')
        loop();loop()
        assert(view.status.gameWait and view.status.armed and view.status.zeroConfirmed==confirmed)
    end
    for n=363,402 do
        waiting(n,n>365)
        assert(command()=='tick' and read('frame.txt'):find(' unknown 0 0 0 ',1,true))
    end
    g={phase='playing',round=1,current=4,max=10,reason='test'}
    waiting(403,true)
    assert(command()=='tick' and read('frame.txt'):find(' playing 1 4 10 ',1,true))
    status(404,true,32);loop();loop();assert(view.status.armed and not view.status.gameWait)
    g={phase='unknown',round=1,current=0,max=0,reason='test'}
    waiting(405,false);binds.F7();waiting(406,false)
    assert(command()=='stop' and view.status.revoking and view.notice=='')
    status(407,false,33);loop();loop();assert(command()=='tick')
    status(408,false,33);loop();loop()
    dispatch('start');status(409,false,33)
    sampleHook=function() return {phase='paused',round=2,current=0,max=0} end
    loop();assert(command()=='start' and read('frame.txt'):find(' paused 2 0 0 ',1,true))
    status(410,false,34);loop();loop();status(411,false,34);loop();loop()
    -- Map change during a click may only submit unknown on the captured turn.
    dispatch('start');status(412,false,34)
    sampleHook=function() status(413,false,34);pre();post() end
    loop();assert(not view.open and read('frame.txt'):match('^%x+ 412 start .* unknown 1 0 0 '))
    loop();loop();assert(command()=='tick','map change replayed a Start')
end

-- Exercise the Link independently of the menu. V3 still requires a stable
-- playing/idle phase. Neither protocol can enable waves via in-memory edits.
do
    local function attempt(version,phase,round,maximum,replace)
        local link=require('link').new(dir);link.active=true
        local policy=settings.defaults()
        policy.protocol,policy.wave,policy.loss,policy.limitA=version,true,'each',20
        local game={phase='playing',round=3,current=5,max=10}
        for n=1,2 do status(n,false);link:step(link:capture(),policy,game) end
        game={phase=phase,round=round,current=0,max=maximum}
        status(3,false)
        if replace then write('status.txt',read('status.txt'):gsub(replace[1],replace[2])) end
        link:step(link:capture(),policy,game,'start')
        local data=read('frame.txt')
        assert(data:find(' 0 each 10 500 50 100 end\n',1,true),data)
        return command()
    end
    for _,phase in ipairs({'idle','paused','unknown','settling','loss','win','gameover','draw','postloss','finished'}) do
        assert(attempt(4,phase,3,0)=='start',phase)
        assert(attempt(3,phase,3,0)=='stop',phase)
    end
    assert(attempt(4,'playing',4,17)=='start' and attempt(3,'playing',4,17)=='stop')
    assert(attempt(3,'playing',3,10)=='start')
    for _,replace in ipairs({{'epoch=1','epoch=2'},{string.rep('a',32),string.rep('b',32)},
        {'zeroConfirmed=true','zeroConfirmed=false'},{'connected=true','connected=false'},
        {'server=true','server=false'},{'armed=false','armed=true'},{'ready=true','ready=false'}}) do
        assert(attempt(4,'unknown',0,0,replace)~='start',replace[1])
    end
end

for _,p in pairs(files) do remove(p) end
print('Lua integration: limits, preview, pre-sample mailbox tickets, draw replay, win lobby, session waits, filtered diagnostics and latched Stop/close OK')
