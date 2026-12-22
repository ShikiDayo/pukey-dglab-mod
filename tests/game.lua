-- Offline Lua 5.4 simulation; do not load in UE4SS.
package.path = "mod/Scripts/?.lua;" .. package.path
local Game = require("game")
local checks = 0
local function eq(got, wanted)
    checks = checks + 1
    assert(got == wanted, ("wanted %s, got %s"):format(tostring(wanted), tostring(got)))
end

local function fixture(noHooks)
    local f = { hooks = {}, ui = {}, log = {}, time = 0, pause = false }
    local index = 0
    local function object(fields)
        index = index + 1
        local id = index
        fields = fields or {}
        fields.IsValid = function(o) return not o.invalid end
        fields.GetAddress = function() return id end
        fields.GetWorld = function(o) return o.world or f.world end
        fields.GetOuter = function(o) return o.outer end
        fields.GetFullName = fields.GetFullName or function(o) return (o.kind or "Object") .. " /Game/NotLogged" end
        return fields
    end
    f.object = object
    f.world = object { kind = "World" }
    f.pc = object()
    f.lp = object { PlayerController = f.pc }
    f.p = object { AlcoholCurrent = 5, AlcoholMax = 10, bBusted = false }
    f.b = object { AlcoholCurrent = 123, AlcoholMax = 456, bBusted = false }
    f.main = object { Player = object { DrinkerStatus = f.p }, Bartender = object { DrinkerStatus = f.b } }
    f.gs = object {
        GetPlayerController = function(_, o, index) eq(index, 0); return o.controller end,
        IsGamePaused = function(_, pc) eq(pc, f.pc); return f.pause end,
        GetRealTimeSeconds = function(_, pc) eq(pc, f.pc); return f.time end,
    }
    function f.spec(name, count)
        return { ActiveCount = count or 1, PendingRemove = false,
            Ability = object { GetFullName = function() return name .. " /Game/NotLogged" end } }
    end
    function f:set(name, player, bartender)
        self.p.bBusted, self.b.bBusted = player == true, bartender == true
        self.items = { self.spec("GA_MainGameState_" .. name .. "_C"), self.spec("GA_Trick_C"),
            self.spec("GA_MainGameState_GameOver_C", 0), GetArrayNum = function(items) return #items end }
        self.asc.ActivatableAbilities.Items = self.items
    end
    function f:add(name)
        self.items[#self.items+1] = self.spec("GA_MainGameState_" .. name .. "_C")
    end
    f.asc = object { ActivatableAbilities = {} }
    f:set("PlayDrinkToBoard")
    function f:widget(class, visible)
        self.ui[class] = { object {
            IsInViewport = function() return true end,
            GetVisibility = function() return visible and 0 or 1 end,
        } }
    end
    function FindFirstOf(class)
        if class == "BCS_MainGameSubsystem" then return f.main end
        if class == "LocalPlayer" then return f.lp end
    end
    function FindAllOf(class)
        if class == "BCS_MainGameSubsystem" then return f.mains or { f.main } end
        if class == "BCS_AbilitySystemComponent" then return f.components or { f.asc } end
        return f.ui[class]
    end
    function StaticFindObject(path)
        eq(path, "/Script/Engine.Default__GameplayStatics")
        return f.gs
    end
    function RegisterHook(path, hook)
        if noHooks then error("missing function") end
        local event = assert(path:match("^/Script/Bacchus%.BCS_MainGameSubsystem:(%w+)$"))
        assert(not f.hooks[event], "duplicate hook")
        f.hooks[event] = hook
        return 1, 2
    end
    function f:fire(event)
        eq(self.hooks[event]({ get = function() return self.main end }), nil)
    end
    f.g = Game.new(function(line) table.insert(f.log, line) end)
    f.g:install()
    f.g:install()
    eq(#f.log, 2)
    function f:tick(phase, reason, round, dt)
        self.time = self.time + (dt or 0.1)
        local x = self.g:sample(self.waiting)
        eq(x.phase, phase)
        if reason then eq(x.reason, reason) end
        if round then eq(x.round, round) end
        if phase == "unknown" or phase == "idle" or phase == "paused" or phase == "postloss" or phase == "settling" or phase == "finished" then
            eq(x.current, 0); eq(x.max, 0)
        else
            assert(x.round > 0)
            eq(x.current, self.p.AlcoholCurrent); eq(x.max, self.p.AlcoholMax)
        end
        eq(math.type(x.current), "integer"); eq(math.type(x.max), "integer")
        return x
    end
    return f
end

-- Missing data is never playable, even after a long wait.
for _, case in ipairs({
    {"no_main", function(f,v) f.main.invalid = v end},
    {"no_player", function(f,v) f.main.Player.invalid = v end},
    {"no_bartender_status", function(f,v) f.b.invalid = v end},
    {"no_asc", function(f,v) f.asc.invalid = v end},
    {"no_state", function(f,v) f.items[1].ActiveCount = v and 0 or 1 end},
    {"new_state", function(f,v) f:set(v and "UnknownInterlude" or "Cheer") end},
}) do
    local f = fixture()
    f:tick("playing", "active", 1)
    case[2](f,true); eq(f:tick("unknown", case[1]).outcome, nil)
    case[2](f,false); f:tick("playing", "active", 1)
    f.waiting = true
    case[2](f,true)
    for _ = 1, 120 do eq(f:tick("unknown", case[1], 1).outcome, nil) end
    case[2](f,false); f.p.AlcoholCurrent = 2
    eq(f:tick("playing", "active", 1).current, 2)
end
for _, damage in ipairs({
    function(f) f.world = f.object{kind="World"} end,
    function(f) f.main.Player = f.object{DrinkerStatus=f.p} end,
    function(f) f.main.Player.world = f.pc end,
    function(f) f.main.world = f.pc end,
    function(f) f.asc.world = f.pc end,
    function(f) f.main.Player.invalid = true; f.main.Bartender = f.object{DrinkerStatus=f.b} end,
    function(f) f.b.invalid = true; f:add("BustBoth"); f:add("BustPlayer") end,
    function(f) f.b.invalid = true; f.p.bBusted = true end,
    function(f) f.main.invalid = true; f:set("Start") end,
    function(f) f.p.AlcoholMax = 0 end,
    function(f) f:fire("Start") end,
    function(f) f.time = 0 end,
    function(f) f:add("BustPlayer"); f:add("BustBoth") end,
    function(f) f:set("Future"); f:add("BustPlayer") end,
    function(f) f:set("Future", true) end,
    function(f) f:widget("WB_GameOver_C", true) end,
    function(f) f.asc.ActivatableAbilities = nil end,
}) do
    local f = fixture()
    f:tick("playing")
    f.items[1].ActiveCount = 0
    eq(f:tick("unknown", "no_state").outcome, nil)
    damage(f)
    eq(f:tick("unknown").outcome, nil)
end
-- A background or pre-proof playing observation isn't the end of the gap.
for _, intermediate in ipairs({false, true}) do
    for _, damage in ipairs({
        function(f) f.main.Player = f.object{DrinkerStatus=f.p}; f:set("Ending") end,
        function(f) f.main.Player = f.object{DrinkerStatus=f.p}; f:widget("WB_SearchMode_C", true) end,
        function(f) f:widget("WB_Title_C", true) end,
        function(f) f.main.GetWorld = function() return nil end end,
        function(f) f.main.Bartender.invalid = true; f:set("Start") end,
        function(f) f.pause = true; f.main.Player = f.object{DrinkerStatus=f.p} end,
        function(f) f:fire("Start"); f:set("Cheer", true) end,
        function(f) f:fire("Start"); f:set("Cheer", false, true) end,
        function(f) f:fire("Start"); f:set("BustPlayer", true) end,
        function(f) f:set("Cheer", true) end,
    }) do
        local f = fixture()
        f:tick("playing", "active", 1)
        f.asc.invalid = true; eq(f:tick("unknown", "no_asc").outcome, nil)
        f.asc.invalid = false; f.waiting = true
        if intermediate then f:tick("playing", "active", 1) end
        damage(f); eq(f:tick("unknown").outcome, nil)
    end
end
do
    local f = fixture()
    f.main.Player.world, f.main.Player.controller = f.object{kind="World"}, f.pc
    f:tick("unknown", "player_world")
    f.main.Player.invalid = true; eq(f:tick("unknown").outcome, nil)
end
do
    local f = fixture()
    f.main.Player.world, f.main.Player.controller = f.object{kind="World"}, f.pc
    local gs = f.object(); f.gs.GetGameState = function() return gs end
    f:tick("playing", "active", 1)
    f.main.Player.invalid = true; eq(f:tick("unknown", "no_player").outcome, nil)
    gs = f.object(); eq(f:tick("unknown", "no_player").outcome, nil)
    f.main.Player.invalid = false; f:tick("unknown", "changed", 1)
    f:tick("unknown", "changed", 1) -- the new GameState cannot inherit a session
end
do
    local f = fixture()
    f:set("UnknownInterlude"); eq(f:tick("unknown", "new_state").outcome, nil)
    f:set("Cheer"); f:tick("playing")
    f.asc.invalid = true; eq(f:tick("unknown", "no_asc").outcome, nil)
    f.asc = f.object{ActivatableAbilities={}}; f:set("Cheer")
    eq(f:tick("unknown", "changed").outcome, nil)
end
do
    local f = fixture(true)
    f:tick("playing", "active", 1)
    f:set("Future"); eq(f:tick("unknown", "new_state").outcome, nil)
    f:set("Cheer"); f.pause = true; f:tick("paused", "pause", 1); f.pause = false
    f.waiting = true; f:set("Cheer"); f:tick("playing", "active", 1)
    f:set("Start"); f:tick("playing", "active", 2) -- not the suspended round
    f:tick("playing", "active", 2) -- waiting may survive several Start polls
    f.waiting = false
    f.items[1].ActiveCount = 0
    eq(f:tick("unknown", "no_state").outcome, nil)
    f:set("BustPlayer",true); eq(f:tick("unknown", "unarmed").outcome, nil)
end
do
    local f = fixture()
    f:tick("playing")
    f.main.invalid = true; eq(f:tick("unknown", "no_main").outcome, nil)
    f.main.invalid = false; f.main.GetWorld = function() return nil end
    eq(f:tick("unknown", "changed").outcome, nil)
end
do
    local f = fixture()
    f:tick("playing"); f:set("BustPlayer",true); f:tick("loss", "confirmed", 1)
    f.asc.invalid = true; eq(f:tick("unknown", "no_asc").outcome, nil)
    f.asc.invalid = false
    eq(f:tick("unknown", "unarmed", 1).outcome, nil)
    f:set("GameOver",true); eq(f:tick("unknown", "unarmed", 1).outcome, nil)
end

-- Active state and both live stats are required; inactive CDOs and unrelated
-- abilities are ignored. Neither a hook nor reaching the limit decides a loss.
do
    local f = fixture()
    f:fire("Start")
    f:tick("playing", "active", 1)
    local n = #f.log
    f:tick("playing")
    eq(#f.log, n)
    for _, scale in ipairs({ {7, 10}, {0, 9}, {10, 10}, {12, 10} }) do
        f.p.AlcoholCurrent, f.p.AlcoholMax = scale[1], scale[2]
        f:tick("playing", "active", 1)
    end
    f:fire("OnPlayerDrinkedForAchievement")
    f:set("Cheer", true)
    f:tick("playing", "active", 1)
    f:set("BustBoth", true, true)
    f:tick("draw", "confirmed", 1)
    f:set("GameOver", true)
    f:tick("unknown", "reversal", 1)
    f:set("Start")
    f:tick("unknown", "changed", 1) -- 12/10 is not a clean entry after a gap
    f.p.AlcoholCurrent = 0
    f:tick("playing", "active", 2)
    f:set("BustBartender", false, true)
    f:tick("win", "confirmed", 2)
    f:set("Ending_01")
    f:tick("finished", "closed", 2)
    f:fire("Start")
    f:fire("Start")
    f:set("CoinFlip")
    f:tick("playing", "active", 3)
    assert(not table.concat(f.log):find("NotLogged", 1, true))
end

-- Duplicate Start polls are a single entry, but a confirmed result always
-- separates them, even if a short round had no other observable playing GA.
do
    local f = fixture(true)
    f:set("Start"); f:tick("playing", "active", 1); f:tick("playing", "active", 1)
    f:set("BustPlayer", true); f:tick("loss", "confirmed", 1)
    f:set("Start"); f:tick("playing", "active", 2); f:tick("playing", "active", 2)
end

-- One deadline and one ID through loss -> gameover. Exactly 30 real seconds.
do
    local f = fixture(true)
    f:tick("playing", "active", 1, 1)
    f:set("BustPlayer", true)
    for _ = 1, 40 do f:tick("loss", "confirmed", 1, 0.25) end
    f:set("GameOver", true)
    f:widget("WB_GameOver_C", true)
    for _ = 1, 80 do f:tick("gameover", "confirmed", 1, 0.25) end
    f:tick("finished", "expired", 1, 0.25)
    f:tick("finished", "expired", 1)
    f:widget("WB_GameOver_C", false)
    f:set("Cheer")
    f:tick("unknown", "await_start", 1)
    f:set("GameOver", true)
    f:tick("unknown", "unarmed", 1)
end

-- Already-open result screens, story, surrender, contradictory flags.
for _, result in ipairs({ "BustPlayer", "GameOver", "BustBoth", "BustBartender" }) do
    local f = fixture()
    f:set(result, true)
    f:tick("unknown", "unarmed", 0)
    f:set("Cheer", true)
    f:tick("unknown", "late_join", 0)
    f:set("SelectTrickCard")
    f:tick("playing", "active", 1)
    f:set(result)
    f:tick("unknown", "conflict", 1)
    f:set(result, true)
    f:tick("unknown", "unarmed", 1)
end
do
    local f = fixture()
    f:tick("playing")
    f:set("BustPlayer", true, true)
    f:tick("unknown", "conflict")
    f:set("SelectGlassPlayer")
    f:tick("playing")
    f:widget("WB_GameOver_C", true)
    f:tick("unknown", "screen_conflict")
end

do
    local f = fixture()
    f:tick("playing", "active", 1)
    f:set("BustPlayer", true)
    f:tick("loss", "confirmed", 1)
    f:set("Start", true)
    f:tick("unknown", "late_join", 1)
    f:set("BustPlayer", true)
    f:tick("unknown", "unarmed", 1)
end

-- Known pause/title boundaries close the result. A broken source or clock
-- instead invalidates it and cannot resume the timer either.
for _, change in ipairs({
    { "paused", "pause", function(f,v) f.pause = v end },
    { "paused", "menu", function(f,v) f:widget("WB_GameMenu_C", v) end },
    { "paused", "menu", function(f,v) f:widget("WB_Setting_C", v) end },
    { "idle", "lobby", function(f,v) f:widget("WB_Title_C", v) end },
    { "unknown", "no_world", function(f,v) f.world.invalid = v end },
    { "unknown", "no_main", function(f,v) f.main.invalid = v end },
    { "unknown", "no_bartender", function(f,v) f.main.Bartender.invalid = v end },
    { "unknown", "no_player_status", function(f,v) f.p.invalid = v end },
    { "unknown", "no_asc", function(f,v) f.asc.invalid = v end },
    { "unknown", "no_state", function(f,v) f.items[1].ActiveCount = v and 0 or 1 end },
    { "unknown", "clock_stall", function(f,v) f.time = v and 0 or 4 end },
    { "unknown", "gap", function(f,v) if v then f.time = f.time + 1 end end },
}) do
    local f = fixture()
    f:tick("playing")
    f:set("GameOver", true)
    f:tick("gameover", "confirmed", 1)
    change[3](f, true)
    f:tick(change[1], change[2])
    change[3](f, false)
    local known = change[1] == "paused" or change[1] == "idle"
    eq(f:tick(known and "finished" or "unknown", known and "closed" or "unarmed", 1).outcome, nil)
end

do
    local f = fixture()
    f:tick("playing", "active", 1)
    f:set("BustPlayer", true)
    f:tick("loss", "confirmed", 1)
    f.g:reset()
    f:tick("unknown", "unarmed", 1)
    f:set("Start")
    f:tick("playing", "active", 2)
    f.world = f.main; f.world.kind = "World"
    f:tick("unknown", "changed", 2)
    f:set("BustPlayer", true)
    f:tick("unknown", "changed", 2)
    f.main.Player.world = f.pc
    eq(f:tick("unknown", "player_world", 2).preview.current, 5)
end

-- Regression: actors=foreign/- used to abort before reading 6/16.
-- GetWorld disagrees even when a unique local main has a Player reference.
do
    local f = fixture()
    local player, bartender = f.main.Player, f.main.Bartender
    f.p.AlcoholCurrent, f.p.AlcoholMax = 6, 16
    f.b.AlcoholCurrent, f.b.AlcoholMax = 2, 12
    f.lp.kind = "World"
    player.world, bartender.world = f.lp, f.lp
    local snap = f:tick("unknown", "player_world", 0)
    eq(snap.preview.current, 6); eq(snap.preview.max, 16)
    assert(f.log[#f.log]:find("actors=foreign/foreign scan=active asc=1/1 specs=3 active=2", 1, true))
    assert(f.log[#f.log]:find("world=World main=direct checks=World:other:other/World:other:other", 1, true))
    assert(not table.concat(f.log):find("NotLogged", 1, true))
    f.p.AlcoholCurrent = 7
    eq(f:tick("unknown", "player_world").preview.current, 7)
    f.pause = true; eq(f:tick("paused", "pause").preview, nil); f.pause = false
    f.p.invalid = true; eq(f:tick("unknown", "no_player_status").preview, nil); f.p.invalid = false
    player.outer, bartender.outer = f.world, f.world
    player.controller, bartender.controller = f.pc, f.pc
    f:tick("unknown", "player_world", 0) -- an actual second World is a veto
    f.lp.kind = "Level"
    f:tick("unknown", "player_world", 0) -- level outside the chain
    player.outer, bartender.outer, f.lp.outer = f.lp, f.lp, f.world
    player.controller = nil; f:tick("unknown", "player_world", 0)
    player.controller, player.outer = f.pc, nil; f:tick("unknown", "player_world", 0)
    player.outer = f.lp
    f:tick("playing", "active", 1)
    assert(f.log[#f.log]:find("actors=context/context", 1, true))
    f:set("BustPlayer", true)
    player.world = f.world; bartender.controller = nil
    f:tick("unknown", "bartender_world", 1)
    bartender.controller = f.pc
    f:tick("unknown", "unarmed", 1)
    f.gs.GetPlayerController = nil
    f:tick("unknown", "bartender_world", 1)
    f.asc.ActivatableAbilities = nil
    eq(f:tick("unknown", "read_abilities").preview.current, 7)
end

do
    local f = fixture()
    f.world.kind = "Package"
    eq(f:tick("unknown", "world_type", 0).preview.current, 5)
    f.world.kind = "World"
    f:tick("playing", "active", 1)
end

-- 7/16 in the real game with no direct world: display only until both
-- participants and GAS are positively linked to the local world.
do
    local f = fixture()
    local player, bartender = f.main.Player, f.main.Bartender
    f.p.AlcoholCurrent, f.p.AlcoholMax = 7, 16
    local function noWorld() return nil end
    player.GetWorld, bartender.GetWorld, f.main.GetWorld = noWorld, noWorld, noWorld
    local snap = f:tick("unknown", "unbound_players", 0)
    eq(snap.preview.current, 7); eq(snap.preview.max, 16)
    assert(f.log[#f.log]:find("actors=unbound/unbound scan=active", 1, true))
    f.p.AlcoholCurrent = 8
    eq(f:tick("unknown", "unbound_players").preview.current, 8)
    f.pause = true; eq(f:tick("paused", "pause").preview, nil); f.pause = false
    player.outer, bartender.outer = f.main, f.main
    f.main.outer = f.world
    f:tick("playing", "active", 1)
    bartender.world = f.pc
    bartender.GetWorld = function(o) return o.world end
    f:tick("unknown", "bartender_world")
    bartender.GetWorld = noWorld
    f.items[1].ActiveCount = 0
    eq(f:tick("unknown", "no_state").preview.max, 16)
    f.p.AlcoholMax = 0; eq(f:tick("unknown", "bad_scale").preview, nil)
    f.p.AlcoholMax = 16
    f.main.Bartender = nil; eq(f:tick("unknown", "no_bartender").preview.current, 8)
    f.main.Bartender = player; eq(f:tick("unknown", "same_status").preview, nil)
    f.main.Player = nil; eq(f:tick("unknown", "no_player").preview, nil)
    f.ui.BCS_Drinker_Player = { player }
    eq(f:tick("unknown", "no_player").preview.current, 8)
    f.ui.BCS_Drinker_Player = { player, player }
    eq(f:tick("unknown", "no_player").preview, nil)
    player.outer = nil; f.ui.BCS_Drinker_Player = { player }
    eq(f:tick("unknown", "no_player").preview, nil)
end

do
    local f = fixture()
    f.mains = { f.lp, f.main }
    eq(f:tick("unknown", "many_main").preview, nil)
    f.lp.world = f.pc
    f:tick("playing", "active", 1)
end

do
    local f = fixture()
    for _, x in ipairs({-2, 1.5, "10", 0/0, math.huge, 99999, false}) do
        f.p.AlcoholMax = x
        f:tick("unknown", "bad_scale")
        f.p.AlcoholMax, f.p.AlcoholCurrent = 10, x
        f:tick("unknown", "bad_scale")
        f.p.AlcoholCurrent = 0
    end
    f.p.AlcoholMax = 0
    f:tick("unknown", "bad_scale")
    f.p.AlcoholMax, f.b.bBusted = 10, "not a boolean"
    f:tick("unknown", "bad_flags")
    assert(not table.concat(f.log):find("not a boolean", 1, true))
    f:set("NewGameState")
    f:tick("unknown", "new_state")
    f:set("Start")
    f.items[3].ActiveCount = 1
    f:tick("unknown", "overlap")
    f.items[3].ActiveCount = 0
    f.items[1].ActiveCount = 2
    f:tick("unknown", "overlap")
    f.items[1].ActiveCount = nil
    f:tick("unknown", "bad_count")
    f.items[1].ActiveCount = 1
    f.items[1].PendingRemove = true
    f:tick("unknown", "overlap")
    f.items[1].PendingRemove = false
    f.items[1].Ability.invalid = true
    f:tick("unknown", "no_ability")
    f.asc.ActivatableAbilities = nil
    f:tick("unknown", "read_abilities")
    f.g.log = function() error("log failed") end
    f.lp.PlayerController = nil
    f:tick("unknown", "no_world")
end

-- Proton trace: matching PC, different reported World, solo bust during a
-- nested toast. The old log did NOT tell us which other stages were active.
local settings = require("settings")
local cfg = settings.defaults()
cfg.limitA,cfg.limitB,cfg.low,cfg.high,cfg.duration,cfg.interval,cfg.loss = 10,100,80,100,20,400,"each"

local function victory(current, max)
    local f = fixture()
    -- In the recording the Player reported another World, but both contexts
    -- resolved the very same local GameState. Preserve that proof as well.
    f.lp.kind = "World"
    f.main.Player.world, f.main.Player.controller = f.lp, f.pc
    local gs = f.object()
    f.gs.GetGameState = function() return gs end
    f.p.AlcoholCurrent, f.p.AlcoholMax = current or 8, max or 16
    f:set("Start"); f:tick("playing", "active", 1)
    f:set("SelectedGlassBoth"); f:add("Cheer"); f:tick("playing", "active", 1)
    f.b.bBusted = true; f:add("BustBartender")
    eq(f:tick("win", "confirmed", 1).outcome, "win")
    return f
end

-- Regression: an otherwise unchanged win gains a generic Game
-- Over screen after 15s. Its overlap never enters a loss or unknown state.
do
    local f, policy = victory(), settings.defaults()
    policy.loss = "each"
    for i = 1, 150 do
        if i == 150 then f:widget("WB_GameOver_C", true) end
        local g = f:tick("win", "confirmed", 1)
        eq(g.outcome, "win"); eq(settings.startPhase(g), false)
        eq(settings.trial({}, policy, g, {}), nil)
        local a, b = settings.preview(policy, g, {}); eq(a, 0); eq(b, 0)
    end
    for _ = 1, 29 do f:tick("win", "confirmed", 1) end
    f:widget("WB_SearchMode_C", true)
    local g = f:tick("idle", "lobby", 1)
    eq(g.outcome, nil); eq(settings.startPhase(g), true)
    f:widget("WB_SearchMode_C", false)
    eq(f:tick("finished", "closed", 1).outcome, nil)
    f:widget("WB_GameOver_C", false)
    f:set("Start"); f.p.AlcoholCurrent = 0
    eq(settings.startPhase(f:tick("playing", "active", 2)), true)
end

-- The narrow exception must never turn screen, flags, bad sources or a
-- stale observation into a valid win, even after a real win was observed.
for _, case in ipairs({
    {"screen_conflict", function(f) f.b.bBusted = false end},
    {"screen_conflict", function(f) f.p.bBusted = true end},
    {"screen_conflict", function(f) f:set("BustBoth", true, true) end},
    {"reversal", function(f) f:set("GameOver", true) end},
    {"overlap", function(f) f:add("BustBartender") end},
    {"new_state", function(f) f:add("NewGameState") end},
    {"bad_flags", function(f) f.b.bBusted = 1 end},
    {"bad_scale", function(f) f.p.AlcoholMax = 0 end},
    {"no_bartender", function(f) f.main.Bartender = nil end},
    {"player_world", function(f) f.main.Player.controller = nil end},
    {"screen_conflict", function(f) f.gs.GetGameState = function(_, o) return o end end},
    {"changed", function(f) local gs = f.object(); f.gs.GetGameState = function() return gs end end},
    {"player_world", function(f) f.main.Bartender.world = f.object { kind = "World" } end}, -- no independent proof
    {"no_main", function(f) f.main.GetWorld = function() end end},
    {"no_asc", function(f) f.asc.invalid = true end},
    {"changed", function(f) f.asc = f.object { ActivatableAbilities = f.asc.ActivatableAbilities } end},
    {"changed", function(f) f.main.Bartender = f.object { DrinkerStatus = f.b } end},
    {"changed", function(f) f.world = f.object { kind = "World" } end},
    {"no_time", function(f) f.time = 0/0 end},
    {"clock_stall", function() end, 0},
    {"clock_stall", function(f) f.time = 0 end},
    {"gap", function() end, 0.51},
}) do
    local f = victory()
    f:widget("WB_GameOver_C", true)
    case[2](f)
    eq(f:tick("unknown", case[1], 1, case[3]).outcome, nil)
end
for _, result in ipairs({"BustBartender", "BustBoth"}) do
    local f = fixture()
    f:tick("playing", "active", 1)
    f:set(result, result == "BustBoth", true)
    f:widget("WB_GameOver_C", true)
    eq(f:tick("unknown", "screen_conflict", 1).outcome, nil)
end
do
    local f = fixture()
    f:tick("playing", "active", 1)
    f:set("BustBoth", true, true); f:tick("draw", "confirmed", 1)
    f:widget("WB_GameOver_C", true)
    eq(f:tick("unknown", "screen_conflict", 1).outcome, nil)
end

do
    local f = victory()
    f:widget("WB_GameOver_C", true)
    f:fire("Start") -- a stray hook cannot override the existing terminal GA
    local last = f:tick("win", "confirmed", 1).time
    f:widget("WB_GameOver_C", false)
    f:set("DrawCard")
    f:tick("unknown", "await_start", 1)
    f:fire("Start")
    f.time = last
    f:tick("unknown", "clock_stall", 1, 0) -- nor bypass the clock check
    f:tick("unknown", "await_start", 1)
    f:set("Start"); f:tick("playing", "active", 2)
end

local function unloadAtBar()
    local f = victory()
    f:widget("WB_SearchMode_C", true)
    f.asc = f.object { ActivatableAbilities = {} }
    f:set("Start"); f.items[1].ActiveCount = 0
    f:tick("idle", "lobby", 1)
    f.pause = true; f:tick("paused", "pause", 1); f.pause = false
    f:tick("idle", "lobby", 1)
    return f
end

-- 05:36:56: confirmed BustBartender at 8/16, then 8/17 with the flag still set;
-- no active GA with 6 local ASCs, then the old ASC unloads (5 local ASCs).
local function stickyBar(f, playerLost)
    f:widget("WB_SearchMode_C", true)
    f.p.AlcoholMax = 17
    f:set("Ending", playerLost, not playerLost)
    f.items[1].ActiveCount = 0
    f.components = { f.asc }
    for i = 2, 6 do
        f.components[i] = f.object { ActivatableAbilities = { Items = { GetArrayNum = function() return 0 end } } }
    end
end

local function unloadRoundASC(f)
    table.remove(f.components, 1)
    f.asc = f.components[1]
end

local function addRoundASC(f)
    f.asc = f.object { ActivatableAbilities = {} }
    table.insert(f.components, f.asc)
end

-- Regression: the win expires, the old ASC unloads and a drink in
-- the bar raises the meter again. A new ASC appears with Start, no Start hook.
do
    local f, policy = victory(1, 17), settings.defaults()
    policy.loss = "each"
    policy.limitA, policy.limitB = 100, 60
    f:set("BustBartender", false, true)
    for _ = 1, 119 do
        local g = f:tick("win", "confirmed", 1, 0.25)
        eq(g.outcome, "win"); eq(settings.startPhase(g), false)
    end
    eq(f:tick("finished", "expired", 1, 0.25).outcome, nil)

    local function idleBar(asc, scale)
        eq(f.p.AlcoholCurrent, scale)
        local g = f:tick("idle", "lobby", 1)
        eq(g.outcome, nil); eq(g.preview, nil); eq(settings.startPhase(g), true)
        eq(settings.trial({}, policy, g, {}), nil)
        local a, b = settings.preview(policy, g, {}); eq(a, 0); eq(b, 0)
        assert(f.log[#f.log]:find("flags=false/true scale=" .. scale .. "/17", 1, true))
        assert(f.log[#f.log]:find("scan=no_state asc=" .. asc .. "/" .. asc, 1, true))
    end
    stickyBar(f); idleBar(6, 1)
    unloadRoundASC(f)
    f.p.AlcoholCurrent = 0; idleBar(5, 0)
    f.p.AlcoholCurrent = 1; idleBar(5, 1)
    addRoundASC(f)
    f:widget("WB_SearchMode_C", false)
    f:set("Start")
    local function playing(dt)
        local g = f:tick("playing", "active", 2, dt)
        eq(g.current, 1); eq(g.max, 17); eq(g.outcome, nil)
        eq(settings.startPhase(g), true)
        eq(settings.trial({}, policy, g, {}), nil)
        local a, b = settings.preview(policy, g, {}); eq(a, 6); eq(b, 4)
    end
    playing()
    f:set("PlayDrinkToBoard"); playing(0.534)
end

local function winBarStart(unloaded)
    local f = victory()
    stickyBar(f); f:tick("idle", "lobby", 1)
    if unloaded then
        unloadRoundASC(f); f:tick("idle", "lobby", 1)
        addRoundASC(f)
    end
    f:set("Start")
    return f
end

-- Clean flags and a real Start don't validate a full meter at this boundary.
-- Check the observation that proposes the ASC and the one that uses it.
for _, unloaded in ipairs({false, true}) do
    local denied = unloaded and "changed" or "await_start"
    for _, masked in ipairs({false, true}) do
        for _, current in ipairs({0, 1, 16, 17, 18}) do
            local f = winBarStart(unloaded)
            if masked then
                f.p.AlcoholCurrent = 1; f:tick("idle", "lobby", 1)
                f:set("PlayDrinkToBoard")
            end
            f.p.AlcoholCurrent = current
            f:widget("WB_SearchMode_C", false)
            if current < 17 then
                eq(f:tick("playing", "active", 2).outcome, nil)
                f:set("PlayDrinkToBoard")
                f.p.AlcoholCurrent = 18 -- not an entry check once bound
                eq(f:tick("playing", "active", 2).outcome, nil)
            else
                eq(f:tick("unknown", denied, 1).outcome, nil)
                f.p.AlcoholCurrent = 1; f:set("PlayDrinkToBoard")
                eq(f:tick("unknown", denied, 1).outcome, nil)
            end
        end
    end
    -- An invalid observation while still under the bar overlay must not
    -- preserve a prior reservation even if the meter is lower on exit.
    for _, ga in ipairs({"Start", "PlayDrinkToBoard"}) do
        local f = winBarStart(unloaded)
        f.p.AlcoholCurrent = 1; f:tick("idle", "lobby", 1)
        f.p.AlcoholCurrent = 17; f:set(ga)
        eq(f:tick(unloaded and "unknown" or "idle", unloaded and "changed" or "lobby", 1).outcome, nil)
        f.p.AlcoholCurrent = 1; f:set("PlayDrinkToBoard")
        f:widget("WB_SearchMode_C", false)
        eq(f:tick("unknown", denied, 1).outcome, nil)
    end
end

do
    for _, masked in ipairs({false, true}) do
        local f, policy = victory(), settings.defaults()
        policy.loss = "each"
        f.p.AlcoholMax = 17; f:tick("win", "confirmed", 1)
        stickyBar(f)
        local function idleBar(dt)
            local g = f:tick("idle", "lobby", 1, dt)
            eq(g.outcome, nil); eq(g.preview, nil); eq(settings.startPhase(g), true)
            eq(settings.trial({}, policy, g, {}), nil)
            local a, b = settings.preview(policy, g, {}); eq(a, 0); eq(b, 0)
        end
        idleBar(); assert(f.log[#f.log]:find("scan=no_state asc=6/6", 1, true))
        unloadRoundASC(f)
        idleBar(0.133); assert(f.log[#f.log]:find("scan=no_state asc=5/5", 1, true))
        f.pause = true
        for _ = 1, 5 do
            local g = f:tick("paused", "pause", 1, 0.25)
            eq(g.outcome, nil); eq(settings.startPhase(g), false)
        end
        f.pause = false; idleBar()
        f:widget("WB_GameMenu_C", true); f:tick("paused", "menu", 1)
        f:widget("WB_GameMenu_C", false); idleBar()
        f:set("Start"); f.p.AlcoholCurrent = masked and 8 or 1
        if masked then idleBar(); f:set("PlayDrinkToBoard") end
        f:widget("WB_SearchMode_C", false)
        local g = f:tick("playing", "active", 2)
        eq(g.outcome, nil); eq(settings.startPhase(g), true)
        if not masked then f:fire("Start") end -- still the same Start GA
        f:tick("playing", "active", 2)
    end
end

local function confirmedEmptyWinBar()
    local f = victory(5, 17)
    f:set("BustBartender", false, true)
    stickyBar(f); unloadRoundASC(f)
    f:tick("idle", "lobby", 1)
    return f
end

-- Regression: after a win at 5/17 and ~23s of result observation, the
-- unloaded bar stays empty across a 16s log interval (>0.5s between polls).
-- Recheck at 133ms, then bind a new ASC at 0/17 or with a drink from the bar.
do
    for _, entry in ipairs({{0, {16}, false}, {1, {0.501, 0.6}, true}, {5, {0.6, 1.5, 0.501}, false}, {16, {0.6}, false}}) do
        local f, policy, trial = victory(5, 17), settings.defaults(), {}
        policy.loss = "each"
        policy.limitA, policy.limitB = 100, 60
        f:set("BustBartender", false, true)
        for _ = 1, 91 do f:tick("win", "confirmed", 1, 0.25) end
        stickyBar(f); unloadRoundASC(f)
        local function idleBar(dt, recheck, empty)
            local g = f:tick("idle", "lobby", 1, dt)
            eq(g.outcome, nil); eq(g.preview, nil)
            eq(settings.startPhase(g), true)
            eq(settings.trial(trial, policy, g, {}), nil)
            local a, b = settings.preview(policy, g, {}); eq(a, 0); eq(b, 0)
            if empty then
                assert(f.log[#f.log]:find("flags=false/true scale=5/17", 1, true))
                assert(f.log[#f.log]:find("scan=no_state asc=5/5", 1, true))
            end
            if recheck then assert(f.log[#f.log]:find("bar_recheck=" .. recheck, 1, true)) end
        end
        idleBar(0.25, nil, true)
        for _, dt in ipairs(entry[2]) do idleBar(dt, "pending", true) end
        idleBar(0.133, "confirmed", true)
        addRoundASC(f); f:set("Start"); f.p.AlcoholCurrent = entry[1]
        if entry[3] then idleBar(); f:set("PlayDrinkToBoard") end
        f:widget("WB_SearchMode_C", false)
        local g = f:tick("playing", "active", 2)
        eq(g.outcome, nil); eq(settings.trial(trial, policy, g, {}), nil)
        eq(settings.startPhase(g), true)
        local a, b = settings.preview(policy, g, {})
        eq(a, math.floor(entry[1] * 100 / 17 + 0.5)); eq(b, math.floor(entry[1] * 60 / 17 + 0.5))
        if not entry[3] then
            f:fire("Start") -- a late hook during the same Start does not add another round
            f:tick("playing", "active", 2)
        end
        f:set("PlayDrinkToBoard"); f:tick("playing", "active", 2)
    end
end

-- Clean flags also qualify if they were already observed before the gap.
-- A change on the delayed observation itself is not the unchanged bar.
for _, unchanged in ipairs({false, true}) do
    local f = confirmedEmptyWinBar()
    if unchanged then f.b.bBusted = false; f:tick("idle", "lobby", 1) end
    f.b.bBusted = false
    f:tick(unchanged and "idle" or "unknown", unchanged and "lobby" or "gap", 1, 0.51)
    f:tick(unchanged and "idle" or "unknown", unchanged and "lobby" or "unarmed", 1)
    f:widget("WB_SearchMode_C", false); addRoundASC(f); f:set("Start")
    f:tick(unchanged and "playing" or "unknown", unchanged and "active" or "changed", unchanged and 2 or 1)
end

-- Only an uninterrupted recheck of the same empty bar grants the new ASC.
-- No number of delayed polls lets a changed flag or live state skip it.
for _, case in ipairs({
    {"gap", function(f) f.b.bBusted = false end, 0.51},
    {"clock_stall", function() end, 0},
    {"no_asc", function(f) f.components = {} end},
    {"gap", function(f) f:widget("WB_ComicEvent_C", true) end},
    {"screen_conflict", function(f) f:widget("WB_GameOver_C", true) end},
    {"no_state", function(f) f:widget("WB_SearchMode_C", false) end},
    {"changed", function(f) local gs = f.object(); f.gs.GetGameState = function() return gs end end},
    {"changed", function(f) f.main.Bartender.DrinkerStatus = f.object {bBusted = true} end},
    {"gap", function(f) addRoundASC(f); f:set("Start") end},
    {"gap", function(f) addRoundASC(f); f:set("Start"); f:widget("WB_SearchMode_C", false) end},
    {"changed", function(f) addRoundASC(f); f:set("PlayDrinkToBoard"); f:fire("Start") end},
    {"changed", function(f) addRoundASC(f); f:set("BustBartender", false, true) end},
}) do
    local f = confirmedEmptyWinBar()
    f:tick("idle", "lobby", 1, 0.51)
    f:tick("idle", "lobby", 1, 0.6)
    case[2](f)
    eq(f:tick("unknown", case[1], 1, case[3]).outcome, nil)
    f.components = { f.object { ActivatableAbilities = {} } }; f.asc = f.components[1]
    f:widget("WB_SearchMode_C", false); f:widget("WB_ComicEvent_C", false); f:widget("WB_GameOver_C", false)
    f:fire("Start"); f:set("Start"); f:tick("unknown", "changed", 1)
    f:set("PlayDrinkToBoard"); f:tick("unknown", "changed", 1)
end

-- An intervening fault cannot be repaired by reviving the old ASC address;
-- no result comes back either. A fresh Start cannot span a different gap.
do
    local f = victory()
    local old = f.asc
    stickyBar(f); unloadRoundASC(f)
    f:tick("idle", "lobby", 1); f:tick("idle", "lobby", 1, 0.51)
    f.asc = old; table.insert(f.components, old)
    f:widget("WB_SearchMode_C", false)
    f:set("Start"); f:tick("unknown", "gap", 1)
    f:tick("unknown", "gap", 1)
    f:set("BustBartender", false, true); eq(f:tick("unknown", "gap", 1).outcome, nil)
    f.g:reset() -- the map reset discards the denied binding, not the round counter
    f:tick("unknown", "unarmed", 1)
    f:set("Start"); f:tick("playing", "active", 2)
end
for _, current in ipairs({1, 17, 18}) do
    local f = confirmedEmptyWinBar()
    f:tick("idle", "lobby", 1, 0.51); f:tick("idle", "lobby", 1)
    addRoundASC(f); f:set("Start"); f.p.AlcoholCurrent = current
    f:widget("WB_SearchMode_C", false)
    f:tick("unknown", current < 17 and "gap" or "changed", 1, current < 17 and 0.51 or 0.1)
end

do
    local f = victory()
    stickyBar(f); f:tick("idle", "lobby", 1)
    f:widget("WB_SearchMode_C", false)
    f:set("Start"); f.p.AlcoholCurrent = 1
    f:tick("unknown", "gap", 1, 0.51) -- even with the original ASC and clean Start
    f:tick("playing", "active", 2) -- exact sources with a fresh clean rebind
end

for _, case in ipairs({
    {"no_state", function(f) f:widget("WB_SearchMode_C", false) end},
    {"no_state", function(f) f:widget("WB_SearchMode_C", false); f:widget("WB_Ending_C", true) end},
    {"no_asc", function(f) f.components = {} end},
    {"bad_flags", function(f) f.b.bBusted = 1 end},
    {"no_state", function(f) f.p.bBusted = true end},
    {"new_state", function(f) f:set("Mystery", false, true) end},
    {"overlap", function(f) f:set("Start", false, true); f:add("BustBartender") end},
    {"screen_conflict", function(f) f:widget("WB_GameOver_C", true) end},
    {"bad_scale", function(f) f.p.AlcoholMax = 0 end},
    {"no_main", function(f) f.main.GetWorld = function() end end},
    {"changed", function(f) f.main = f.object {Player = f.main.Player, Bartender = f.main.Bartender} end},
    {"changed", function(f) f.world = f.object {kind = "World"} end},
    {"changed", function(f) f.pc = f.object(); f.lp.PlayerController, f.main.Player.controller = f.pc, f.pc end},
    {"changed", function(f) local gs = f.object(); f.gs.GetGameState = function() return gs end end},
    {"no_state", function(f) f.gs.GetGameState = function() end end},
    {"changed", function(f) f.main.Bartender.DrinkerStatus = f.object {bBusted = true} end},
    {"player_world", function(f) f.main.Player.controller = nil end},
    {"clock_stall", function() end, 0},
    {"gap", function() end, 0.51},
}) do
    local f = victory()
    stickyBar(f); f:tick("idle", "lobby", 1); unloadRoundASC(f)
    case[2](f)
    eq(f:tick("unknown", case[1], 1, case[3]).outcome, nil)
end

for _, case in ipairs({
    {"DrawCard", false, false, 0}, -- even with a hook, no clean Start
    {"PlayDrinkToBoard", false, false, 8}, -- the old reading, with no observed Start
    {"Start", false, true, 1}, -- stale bust flag, not just a nonzero meter
    {"Start", false, false, 1, "PlayDrinkToBoard"}, -- competing active GA
    {"BustPlayer", true, false, 17},
    {"BustBartender", false, true, 8},
}) do
    for _, unloaded in ipairs({false, true}) do
        local f = victory()
        stickyBar(f); f:tick("idle", "lobby", 1)
        if unloaded then unloadRoundASC(f); f:tick("idle", "lobby", 1) end
        f:widget("WB_SearchMode_C", false)
        f:fire("Start"); f:set(case[1], case[2], case[3]); f.p.AlcoholCurrent = case[4]
        if case[5] then f:add(case[5]) end
        if not unloaded and case[1] == "BustBartender" then
            eq(f:tick("finished", "closed", 1).outcome, nil)
        else
            eq(f:tick("unknown", case[5] and "overlap" or nil, 1).outcome, nil)
        end
        f:set("DrawCard"); f:fire("Start")
        eq(f:tick("unknown", nil, 1).outcome, nil) -- a failed bind does not erase the guard
        f:set("BustPlayer", true)
        eq(f:tick("unknown", nil, 1).outcome, nil)
    end
end

-- Neither a loss/draw, nor a visual-only win, authorizes the bartender flag.
for _, outcome in ipairs({"loss", "draw", "visual_win"}) do
    local f = fixture()
    if outcome == "visual_win" then
        f.main.Player.world, f.main.Player.controller = f.object {kind = "World"}, f.pc
    end
    f:tick(outcome == "visual_win" and "unknown" or "playing")
    f:set(({loss="BustPlayer", draw="BustBoth", visual_win="BustBartender"})[outcome], outcome ~= "visual_win", outcome ~= "loss")
    f:tick(outcome == "visual_win" and "unknown" or outcome)
    stickyBar(f); unloadRoundASC(f)
    eq(f:tick("unknown", "no_state", 1).outcome, nil)
end

for _, masked in ipairs({false, true}) do
    local f = unloadAtBar()
    f:set("Start")
    if masked then
        f:tick("idle", "lobby", 1)
        f:set("PlayDrinkToBoard")
    end
    f:widget("WB_SearchMode_C", false)
    f:tick("playing", "active", 2) -- no intervening invalid-sample
    f:tick("playing", "active", 2)
end
for _, case in ipairs({
    {"changed", function(f) f:set("PlayDrinkToBoard") end},
    {"changed", function(f) f.world = f.object {kind = "World"} end},
    {"changed", function(f) f.main.Bartender = f.object {DrinkerStatus = f.b} end},
    {"changed", function(f) f.b.bBusted = true end},
    {"gap", function() end, 0.6},
    {"clock_stall", function() end, 0},
}) do
    local f = unloadAtBar()
    f:widget("WB_SearchMode_C", false)
    f:set("Start")
    case[2](f)
    f:tick("unknown", case[1], 1, case[3])
end

-- Start can already be visible in GAS before the bar/ending overlay closes.
-- Remember that proof without allowing any output or a new ID under the overlay.
for _, result in ipairs({"win", "loss"}) do
    for _, screen in ipairs({"WB_SearchMode_C", "WB_Ending_C"}) do
        local f = result == "win" and victory() or fixture()
        if result == "loss" then
            f:tick("playing", "active", 1)
            f:set("BustPlayer", true); f:tick("loss", "confirmed", 1)
        end
        local why = screen == "WB_SearchMode_C" and "lobby" or "story"
        f:widget(screen, true)
        f:fire("Start"); f:set("Start")
        f:tick("idle", why, 1)
        f:set("PlayDrinkToBoard"); f:tick("idle", why, 1)
        f:widget(screen, false)
        for _ = 1, 3 do f:tick("playing", "active", 2) end
    end
end
for _, case in ipairs({
    {"changed", function(f) f.asc = f.object {ActivatableAbilities = f.asc.ActivatableAbilities} end},
    {"changed", function(f) f.main.Player = f.object {DrinkerStatus = f.p} end},
    {"late_join", function(f) f.p.bBusted = true end},
    {"new_state", function(f) f:add("Mystery") end},
    {"gap", function() end, 0.6},
}) do
    local f = victory()
    f:widget("WB_SearchMode_C", true)
    f:set("Start"); f:tick("idle", "lobby", 1)
    f:widget("WB_SearchMode_C", false)
    f:set("PlayDrinkToBoard")
    case[2](f)
    f:tick("unknown", case[1], 1, case[3])
    if case[1] ~= "changed" then
        f:set("PlayDrinkToBoard"); f:tick("unknown", "await_start", 1)
    end
end

do
    local f = victory()
    f:widget("WB_SearchMode_C", true)
    f:set("Start"); f:tick("idle", "lobby", 1)
    f:widget("WB_Title_C", true); f:tick("idle", "lobby", 1)
    f:widget("WB_Title_C", false); f:widget("WB_SearchMode_C", false)
    f:set("PlayDrinkToBoard"); f:tick("unknown", "await_start", 1)
end

-- A paused result is closed for both loss policies. A later real GameOver
-- may be recognized as the same outcome, but cannot start any timer anew.
for _, mode in ipairs({"each", "gameover"}) do
    local f, t, policy = fixture(), {}, settings.defaults()
    policy.loss = mode
    f:tick("playing", "active", 1)
    f:set("BustPlayer", true)
    eq(settings.trial(t, policy, f:tick("loss", "confirmed", 1), {}) ~= nil, mode == "each")
    f.pause = true
    eq(settings.trial(t, policy, f:tick("paused", "pause", 1), {}), nil)
    for _ = 1, 90 do f:tick("paused", "pause", 1, 0.5) end
    f.pause = false
    eq(f:tick("finished", "closed", 1).outcome, nil)
    f:widget("WB_ComicEvent_C", true)
    f:set("Ending_02"); f:tick("finished", "closed", 1)
    f:set("GameOver", true); f:widget("WB_GameOver_C", true)
    local g = f:tick("finished", "closed", 1)
    eq(g.outcome, nil)
    eq(settings.trial(t, policy, g, {}), nil)
    eq(settings.trial({}, policy, g, {}), nil) -- even with a new HUD timer state
    local a, b = settings.preview(policy, g, {}); eq(a, 0); eq(b, 0)
    f:widget("WB_ComicEvent_C", false); f:widget("WB_GameOver_C", false)
    f:set("Start"); f:tick("playing", "active", 2)
    f:set(mode == "each" and "BustPlayer" or "GameOver", true)
    eq(settings.trial(t, policy, f:tick(mode == "each" and "loss" or "gameover", "confirmed", 2), {}).seconds,
        policy.duration)
end

for _, closedBy in ipairs({"closed", "expired"}) do
    local f = fixture()
    f:tick("playing", "active", 1, 1)
    f:set("BustPlayer", true); f:tick("loss", "confirmed", 1, 0.25)
    if closedBy == "closed" then
        f.pause = true; f:tick("paused", "pause", 1); f.pause = false
    else
        for _ = 1, 119 do f:tick("loss", "confirmed", 1, 0.25) end
    end
    f:tick("finished", closedBy, 1, 0.25)
    f:widget("WB_SearchMode_C", true)
    f:set("Ending"); f.items[1].ActiveCount = 0 -- same ASC, no active state, clean flags
    local g = f:tick("idle", "lobby", 1)
    eq(settings.startPhase(g), true)
    eq(settings.trial({}, cfg, g, {}), nil)
    f:widget("WB_SearchMode_C", false)
    f:set("GameOver", true)
    eq(settings.trial({}, cfg, f:tick("finished", closedBy, 1), {}), nil)
    f:set("Start"); f:tick("playing", "active", 2)
end

do
    local f = fixture()
    f:tick("playing", "active", 1)
    f:set("BustBoth", true, true); f:tick("draw", "confirmed", 1)
    f:widget("WB_Ending_C", true)
    f:set("Ending_01", true, true)
    eq(settings.trial({}, cfg, f:tick("finished", "closed", 1), {}), nil)
    f:widget("WB_Ending_C", false)
    f:set("BustBoth", true, true)
    eq(f:tick("finished", "closed", 1).outcome, nil)
    f:set("GameOver", true)
    eq(f:tick("unknown", "reversal", 1).outcome, nil)
end

local function restart(f, keepASC)
    if not keepASC then
        f.asc = f.object { ActivatableAbilities = {} }
        f.components = { f.asc }
        for i = 2, 7 do
            f.components[i] = f.object { ActivatableAbilities = { Items = { GetArrayNum = function() return 0 end } } }
        end
    else
        f.p = f.object { AlcoholCurrent = 0, AlcoholMax = 16, bBusted = false }
        f.b = f.object { bBusted = false }
        local player = f.main.Player
        f.main.Player = f.object { DrinkerStatus = f.p, world = player.world, controller = player.controller }
        f.main.Bartender = f.object { DrinkerStatus = f.b }
    end
    f:set("Start")
    f.items[3] = nil -- the trace had only Start and an unrelated active spec
    f.p.AlcoholCurrent = 0
end

-- Neither observed draw replay showed the bar. The changed sources were not
-- logged, so exercise both ASC and actor/stat renewal within the same game.
for _, viaGameState in ipairs({false, true}) do
    local f, policy = fixture(), settings.defaults()
    policy.loss = "each"
    if viaGameState then
        f.main.Player.world, f.main.Player.controller = f.object {kind = "World"}, f.pc
        local gs = f.object()
        f.gs.GetGameState = function() return gs end
    end
    f:set("Start"); f:tick("playing", "active", 1)
    for round, trace in ipairs({{17, 8.95}, {21, 17.81}}) do
        f.p.AlcoholCurrent, f.p.AlcoholMax = trace[1], 16
        f:set("BustBoth", true, true)
        local g = f:tick("draw", "confirmed", round)
        eq(g.outcome, "draw"); eq(settings.startPhase(g), false)
        eq(settings.trial({}, policy, g, {}), nil)
        local a, b = settings.preview(policy, g, {}); eq(a, 0); eq(b, 0)
        local restartAt = g.time + trace[2]
        while f.time + 0.125 < restartAt do f:tick("draw", "confirmed", round, 0.125) end
        restart(f, round == 2)
        g = f:tick("finished", "draw_restart", round, restartAt - f.time)
        eq(g.outcome, nil); eq(settings.startPhase(g), false)
        eq(settings.trial({}, policy, g, {}), nil)
        a, b = settings.preview(policy, g, {}); eq(a, 0); eq(b, 0)
        local expected = round == 1 and "asc" or "playerActor,bartenderActor,player,bartender"
        assert(f.log[#f.log]:find("changed=" .. expected, 1, true))
        assert(f.log[#f.log]:find("asc=7/7 specs=2 active=2", 1, true))
        g = f:tick("playing", "active", round + 1, 0.133)
        eq(g.current, 0); eq(g.max, 16); eq(g.outcome, nil)
        eq(settings.startPhase(g), true)
        eq(settings.trial({}, policy, g, {}), nil)
        a, b = settings.preview(policy, g, {}); eq(a, 0); eq(b, 0)
        f:fire("Start") -- a late hook must not increment the round a second time
        f:tick("playing", "active", round + 1)
        f:set("PlayDrinkToBoard"); f.p.AlcoholCurrent = 5
        f:tick("playing", "active", round + 1)
    end
end

-- World, controller and subsystem are not round-bound; neither is the
-- proof tying a player from another reported world to this GameState.
for _, case in ipairs({
    {"changed", function(f) f.world = f.object {kind = "World"} end},
    {"changed", function(f) f.pc = f.object(); f.lp.PlayerController, f.main.Player.controller = f.pc, f.pc end},
    {"changed", function(f) f.main = f.object {Player = f.main.Player, Bartender = f.main.Bartender} end},
    {"changed", function(f) local gs = f.object(); f.gs.GetGameState = function() return gs end end},
    {"changed", function(f) f.main.Player.world = f.object {kind = "World"} end},
    {"changed", function(f) f.gs.GetGameState = function() return nil end end},
    {"bartender_world", function(f) f.main.Player.world = f.world; f.main.Bartender.world = f.object {kind = "World"} end},
    {"changed", function(f) f.p.AlcoholCurrent = 1 end},
    {"changed", function(f) f.b.bBusted = true end},
    {"changed", function(f) f:set("DrawCard") end},
    {"changed", function(f) f:widget("WB_SearchMode_C", true) end},
    {"new_state", function(f) f:add("Mystery") end},
    {"overlap", function(f) f:add("Start") end},
    {"screen_conflict", function(f) f:widget("WB_GameOver_C", true) end},
    {"clock_stall", function() end, 0},
    {"gap", function() end, 0.51},
}) do
    local f = fixture()
    f.main.Player.world, f.main.Player.controller = f.object {kind = "World"}, f.pc
    local gs = f.object()
    f.gs.GetGameState = function() return gs end
    f:tick("playing", "active", 1)
    f:set("BustBoth", true, true); f:tick("draw", "confirmed", 1)
    restart(f)
    case[2](f)
    eq(f:tick("unknown", case[1], 1, case[3]).outcome, nil)
end

-- Direct actors still need a continuous world-local GameState if the API can
-- supply it. Check both Start polls; renewal cannot hide a session change.
for _, staged in ipairs({false, true}) do
    for _, breakState in ipairs({
        function(f) return f.object() end,
        function(f) return f.object {world = f.object {kind = "World"}} end,
        function() return nil end,
        function() error("GetGameState no longer available") end,
    }) do
        local f = fixture()
        local gs = f.object()
        f.gs.GetGameState = function(_, context) eq(context, f.pc); return gs end
        f:tick("playing", "active", 1)
        f:set("BustBoth", true, true); f:tick("draw", "confirmed", 1)
        restart(f)
        if staged then f:tick("finished", "draw_restart", 1) end
        f.gs.GetGameState = function() return breakState(f) end
        f:tick("unknown", "changed", 1)
        assert(f.log[#f.log]:find("directGameState", 1, true))
    end
end

for _, mode in ipairs({"stable", "no_api", "appears", "reverts", "same_asc", "stable_same_asc", "foreign"}) do
    local f = fixture()
    local gs = f.object()
    if mode == "foreign" then gs.world = f.object {kind = "World"} end
    local calls = 0
    f.gs.GetGameState = function(_, context)
        calls = calls + 1
        eq(context, f.pc)
        if mode == "no_api" then error("missing API") end
        if mode ~= "appears" then return gs end
    end
    f:tick("playing", "active", 1)
    eq(calls, 0) -- ordinary direct play does not require the optional API
    f:set("BustBoth", true, true); f:tick("draw", "confirmed", 1)
    if mode == "reverts" then
        local original = gs
        gs = f.object(); f:tick("draw", "confirmed", 1)
        gs = original; f:tick("draw", "confirmed", 1)
    end
    if mode == "same_asc" or mode == "stable_same_asc" then
        f:set("Start"); f.p.AlcoholCurrent = 0
        if mode == "same_asc" then gs = f.object() end
    else
        restart(f)
    end
    if mode == "stable" or mode == "no_api" then
        f:tick("finished", "draw_restart", 1)
        f:tick("playing", "active", 2)
    elseif mode == "stable_same_asc" then
        f:tick("playing", "active", 2)
    else
        if mode == "appears" then f.gs.GetGameState = function() return gs end end
        f:tick("unknown", "changed", 1)
    end
end

for _, result in ipairs({"playing", "paused", "fault", "win", "loss", "gameover"}) do
    local f = fixture()
    f:tick("playing", "active", 1)
    if result == "paused" or result == "fault" then
        f:set("BustBoth", true, true); f:tick("draw", "confirmed", 1)
        if result == "paused" then
            f.pause = true; f:tick("paused", "pause", 1); f.pause = false
        else
            f:add("Mystery"); f:tick("unknown", "new_state", 1)
        end
    elseif result ~= "playing" then
        f:set(({win = "BustBartender", loss = "BustPlayer", gameover = "GameOver"})[result],
            result ~= "win", result == "win")
        f:tick(result, "confirmed", 1)
    end
    restart(f)
    f:fire("Start") -- even a hook cannot authorize this source change
    eq(f:tick("unknown", "changed", 1).outcome, nil)
end

-- A zero boundary is not permission to accept yet another set of sources,
-- an unverified state, or an interruption before the next observation.
for _, case in ipairs({
    {"unknown", "changed", function(f) restart(f) end},
    {"unknown", "changed", function(f) f.main.Player = f.object {DrinkerStatus = f.p} end},
    {"unknown", "changed", function(f) f.main.Bartender.DrinkerStatus = f.object {bBusted = false} end},
    {"unknown", "conflict", function(f) f:set("DrawCard") end},
    {"unknown", "conflict", function(f) f.p.AlcoholCurrent = 1 end},
    {"unknown", "conflict", function(f) f.p.AlcoholMax = 17 end},
    {"unknown", "conflict", function(f) f.b.bBusted = true end},
    {"unknown", "gap", function() end, 0.51},
    {"unknown", "clock_stall", function() end, 0},
    {"paused", "pause", function(f) f.pause = true end},
    {"idle", "lobby", function(f) f:widget("WB_Title_C", true) end},
}) do
    local f = fixture()
    f:tick("playing", "active", 1)
    f:set("BustBoth", true, true); f:tick("draw", "confirmed", 1)
    restart(f)
    f:tick("finished", "draw_restart", 1)
    case[3](f)
    eq(f:tick(case[1], case[2], 1, case[4]).outcome, nil)
    f.pause = false; f:widget("WB_Title_C", false)
    f:set("BustPlayer", true)
    f:tick("unknown", nil, 1)
end

for _, change in ipairs({
    function(f) f.world = f.object {kind = "World"} end,
    function(f) f.main.Player = f.object {DrinkerStatus = f.p} end,
    function(f) f.main.Bartender.DrinkerStatus = f.object {bBusted = false} end,
}) do
    local f = fixture()
    f:tick("playing", "active", 1)
    f:set("Start"); f.p.AlcoholCurrent = 0
    change(f)
    f:fire("Start")
    f:tick("unknown", "changed", 1)
end

-- Genuine losses of continuity on a closed result still stop. No reset of
-- the closed/result state can reissue a loss without a fresh playing round.
for _, case in ipairs({
    {"gap", function() end, 0.6},
    {"clock_stall", function() end, 0},
    {"no_asc", function(f) f.asc.invalid = true end},
    {"changed", function(f) f.main = f.object { Player = f.main.Player, Bartender = f.main.Bartender } end},
    {"conflict", function(f) f.b.bBusted = true end},
    {"reversal", function(f) f:set("BustPlayer", true) end},
}) do
    local f = fixture()
    f:tick("playing", "active", 1)
    f:set("GameOver", true); f:tick("gameover", "confirmed", 1)
    f.pause = true; f:tick("paused", "pause", 1); f.pause = false
    f:tick("finished", "closed", 1)
    f:widget("WB_ComicEvent_C", true)
    case[2](f)
    eq(f:tick("unknown", case[1], 1, case[3]).outcome, nil)
    f:widget("WB_ComicEvent_C", false)
    f.asc.invalid = false
    f:set("GameOver", true)
    eq(f:tick("unknown", case[1] == "changed" and "changed" or "unarmed", 1).outcome, nil)
end

local function toast(context)
    local f = fixture()
    f.lp.kind = "World"
    f.main.Player.world, f.main.Player.controller = f.lp, f.pc
    f.gs.GetGameState = function(_,o)
        if context == "error" then error("missing API") end
        if context == "missing" then return nil end
        if o == f.pc or context == "local" then return f.asc end
        return f.b
    end
    f.p.AlcoholCurrent,f.p.AlcoholMax = 16,17
    f.b.AlcoholCurrent,f.b.AlcoholMax = 13,18
    f:set("SelectedGlassBoth"); f:add("Cheer")
    if context == "local" then f:tick("playing", "active", 1)
    else f:tick("unknown", "player_world", 1) end
    assert(f.log[#f.log]:find("context="..context,1,true))
    f:fire("OnPlayerDrinkedForAchievement")
    f.p.AlcoholCurrent,f.p.bBusted = 20,true
    return f
end

-- Regression: the bar appears 26.38s after BustPlayer. The player's flag
-- outlives the old ASC by at least 11s, then Start replaces it without a hook.
local function lossBar(result, current, maximum)
    local f = toast("local")
    local state = f.asc -- the local GameState identity stays fixed across ASC replacement
    f.gs.GetGameState = function() return state end
    f.p.AlcoholCurrent, f.p.AlcoholMax = current or 20, maximum or 15
    f:add(result)
    local phase = result == "BustPlayer" and "loss" or "gameover"
    local timer = {}
    assert(settings.trial(timer, cfg, f:tick(phase, "confirmed", 1), {}))
    if phase == "loss" then
        for _ = 1, 104 do f:tick(phase, "confirmed", 1, 0.25) end
    end
    stickyBar(f, true)
    f.p.AlcoholCurrent, f.p.AlcoholMax = 0, maximum or 15
    local g = f:tick("postloss", "lobby", 1, 0.38)
    eq(g.outcome, phase)
    eq(settings.trial(timer, cfg, g, {}) ~= nil, phase == "gameover")
    unloadRoundASC(f)
    return f, timer
end
for _, result in ipairs({"BustPlayer", "GameOver"}) do
    local f, timer = lossBar(result)
    local bar = f:tick("idle", "lobby", 1, 0.125)
    eq(bar.outcome, nil); eq(bar.preview, nil)
    eq(settings.trial(timer, cfg, bar, {}), nil)
    assert(f.log[#f.log]:find("scan=no_state asc=5/5", 1, true))
    for i = 1, 101 do
        if i == 44 then f.p.AlcoholMax = 16 end
        eq(f:tick("idle", "lobby", 1, 0.25).outcome, nil)
    end
    addRoundASC(f); f:widget("WB_SearchMode_C", false); f:set("Start")
    f:tick("playing", "active", 2)
    f:set("PlayDrinkToBoard"); f:tick("playing", "active", 2)
end
do
    local f = lossBar("BustPlayer")
    f.main.invalid = true; eq(f:tick("unknown", "no_main").outcome, nil)
    f.main.invalid = false; f.waiting = true
    f:tick("unknown", "no_state", 1) -- no trusted result after the interruption
    addRoundASC(f); f:set("Start") -- cannot replace its binding under an unacknowledged hold
    eq(f:tick("unknown").outcome, nil)
end
-- Regression: loss, unloaded bar, delayed poll, conflicting GameOver screen,
-- then Start on a new ASC and PlayDrinkToBoard ~125 ms later. No map reset.
for _, fault in ipairs({"none", "actor", "stage", "scale", "max", "clock", "hidden", "late", "another"}) do
    local f = lossBar("BustPlayer", 25, 24)
    f:tick("idle", "lobby", 1); f:tick("idle", "lobby", 1, 6)
    f:widget("WB_GameOver_C", true); f:tick("unknown", "screen_conflict", 1)
    f.waiting = true; f:widget("WB_GameOver_C", false)
    for _ = 1, 65 do f:tick("unknown", "no_state", 1) end
    addRoundASC(f); f:widget("WB_SearchMode_C", false); f:set("Start")
    if fault == "hidden" then f:widget("WB_SearchMode_C", true) end
    eq(f:tick("unknown", fault == "hidden" and "changed" or "recheck_start", 1).outcome, nil)
    f:widget("WB_SearchMode_C", false); f:set("PlayDrinkToBoard")
    if fault == "actor" then f.main.Player = f.object{DrinkerStatus=f.p}
    elseif fault == "scale" then f.p.AlcoholCurrent = 24
    elseif fault == "max" then f.p.AlcoholMax = 25
    elseif fault == "stage" then f:set("BustPlayer", true)
    elseif fault == "another" then addRoundASC(f); f:set("PlayDrinkToBoard") end
    if fault == "none" then
        local g = f:tick("playing", "active", 2, 0.125)
        eq(g.current, 0); eq(g.max, 24)
        f:tick("playing", "active", 2)
    else
        eq(f:tick("unknown", nil, 1, fault == "late" and 0.6 or fault == "clock" and 0 or 0.125).outcome, nil)
        f:set("BustPlayer",true); eq(f:tick("unknown", nil, 1).outcome, nil)
    end
end
-- A stalled bar still needs a fresh empty poll before a new ASC can bind.
for _, recheck in ipairs({false, true}) do
    local f = lossBar("GameOver")
    f:tick("idle", "lobby", 1); f:tick("idle", "lobby", 1, 0.6)
    if recheck then f:tick("idle", "lobby", 1) end
    addRoundASC(f); f:widget("WB_SearchMode_C", false); f:set("Start")
    f:tick(recheck and "playing" or "unknown", recheck and "active" or "gap", recheck and 2 or 1)
end
for _, case in ipairs({
    {"no_state", function(f) f.b.bBusted = true end},
    {"no_state", function(f) f:widget("WB_SearchMode_C", false) end},
    {"screen_conflict", function(f) f:widget("WB_GameOver_C", true) end},
    {"changed", function(f) local gs = f.object(); f.gs.GetGameState = function() return gs end end},
    {"gap", function() end, 0.51},
}) do
    local f = lossBar("GameOver")
    case[2](f)
    eq(f:tick("unknown", case[1], 1, case[3]).outcome, nil)
end

-- Regression: 20/17, confirmed loss, comic at +3.466s for ~39s,
-- BustPlayer again, GameOver much later, clean Start at 0/18.
do
    local f,t = toast("local"),{}
    f:add("BustPlayer")
    local g = f:tick("loss","confirmed",1)
    local start = g.time
    eq(settings.trial(t,cfg,g,{}).seconds,20)
    for i=1,300 do
        local elapsed = i == 35 and 3.466 or i/10
        if i == 35 then f:widget("WB_ComicEvent_C",true) end
        g = f:tick(i<300 and "loss" or "finished",i<300 and "confirmed" or "expired",1,start+elapsed-f.time)
        local trial = settings.trial(t,cfg,g,{})
        eq(trial ~= nil,i<200)
        if i == 35 then
            assert(math.abs(trial.seconds-16.534)<0.001)
            eq(trial.percent,80)
            assert(f.log[#f.log]:find("overlay=story",1,true))
        end
    end
    f:tick("finished","expired",1)
    f:widget("WB_ComicEvent_C",false)
    eq(settings.trial(t,cfg,f:tick("finished","expired",1),{}),nil)
    f:set("GameOver",true)
    eq(settings.trial(t,cfg,f:tick("finished","expired",1),{}),nil)
    f:set("Start"); f.p.AlcoholCurrent,f.p.AlcoholMax=0,18
    f:tick("playing","active",2)
end
for _,widget in ipairs({"WB_ComicEvent_C","WB_Ending_C","WB_SearchMode_C"}) do
    local f,t = fixture(),{}
    local why = widget == "WB_SearchMode_C" and "lobby" or "story"
    f:tick("playing"); f:set("BustPlayer",true); f:widget(widget,true)
    eq(f:tick("idle",why).outcome,nil) -- no loss from an overlay alone
    f = toast("local"); f:add("GameOver")
    eq(settings.trial(t,cfg,f:tick("gameover","confirmed",1),{}).seconds,20)
    f:widget(widget,true)
    f:set("SelectedGlassBoth",true); f:add("Cheer")
    local g = f:tick("postloss",why,1,0.25)
    eq(g.outcome,"gameover"); eq(settings.trial({},cfg,g,{}),nil)
    eq(settings.trial(t,cfg,g,{}).seconds,19.75)
    f:set("Ending_01")
    eq(settings.trial(t,cfg,f:tick("postloss",why,1,0.25),{}).seconds,19.5)
    f.items[1].ActiveCount=0
    eq(settings.trial(t,cfg,f:tick("postloss",why,1,0.25),{}).seconds,19.25)
    f:widget(widget,false)
    eq(settings.trial(t,cfg,f:tick("postloss","between",1,0.25),{}).seconds,19)
    f:set("Start"); f.p.AlcoholCurrent=0
    eq(settings.trial(t,cfg,f:tick("playing","active",2),{}),nil)
end
do
    local f = toast("local")
    for i=1,8 do f:tick("playing", "active",1,0.25) end
    f:tick("settling","await_result",1,0.25)
    f:add("BustPlayer"); f:tick("loss","confirmed",1)
    f:widget("WB_SearchMode_C", true)
    f:set("Ending"); f.items[1].ActiveCount=0; f.b.ActivatableAbilities=f.asc.ActivatableAbilities; f.components={f.b}
    f:tick("idle","lobby",1)
end
for _,event in ipairs({"cancel","pause","conflict","gap","new","reset","change","missing_asc"}) do
    local f,t = toast("local"),{}
    f:add("BustPlayer"); assert(settings.trial(t,cfg,f:tick("loss"),{}))
    f:widget("WB_ComicEvent_C",true)
    f:set("Ending")
    assert(settings.trial(t,cfg,f:tick("postloss","story"),{}))
    local g
    if event == "cancel" then g=f:tick("postloss","story")
    elseif event == "pause" then f.pause=true; g=f:tick("paused","pause")
    elseif event == "conflict" then f:set("BustBoth",true,true); g=f:tick("unknown","reversal")
    elseif event == "gap" then g=f:tick("unknown","gap",1,0.6)
    elseif event == "new" then f:set("Start"); g=f:tick("idle","story")
    elseif event == "reset" then f.g:reset(); g=f:tick("idle","story")
    elseif event == "missing_asc" then
        f.items[1].ActiveCount=0; f.b.ActivatableAbilities=f.asc.ActivatableAbilities; f.components={f.b}
        g=f:tick("unknown","no_state")
    else f.main.Player.DrinkerStatus=f.lp; f.lp.AlcoholCurrent,f.lp.AlcoholMax,f.lp.bBusted=20,17,true
        g=f:tick("unknown","changed") end
    eq(settings.trial(t,cfg,g,{},event=="cancel"),nil)
    eq(settings.trial(t,cfg,g,{}),nil)
end
for _,context in ipairs({"local","error","other","missing"}) do
    local f = toast(context)
    f:add("BustPlayer")
    local phase = context == "local" and "loss" or "unknown"
    local g = f:tick(phase, context == "local" and "confirmed" or "player_world", 1)
    eq(g.outcome,"loss")
    assert(f.log[#f.log]:find("stack=SelectedGlassBoth+Cheer+BustPlayer",1,true))
    local t = {}
    local trial = settings.trial(t,cfg,g,{})
    eq(trial.seconds,20); eq(trial.percent,80)
    local a,b = settings.preview(cfg,g,{},trial); eq(a,8); eq(b,80)
    g = f:tick(phase,nil,1,0.41)
    trial = settings.trial(t,cfg,g,{})
    eq(trial.percent,100)
    a,b = settings.preview(cfg,g,{},trial); eq(a,10); eq(b,100)
    f:add("GameOver")
    for i=1,40 do
        g = f:tick(context == "local" and "gameover" or "unknown",nil,1,0.5)
        eq(g.outcome,"gameover")
        trial = settings.trial(t,cfg,g,{})
        eq(trial ~= nil,i<40)
    end
    a,b = settings.preview(cfg,g,{},trial); eq(a,0); eq(b,0)
    f:widget("WB_SearchMode_C", true)
    g = f:tick(context == "local" and "gameover" or "unknown",nil,1)
    eq(settings.trial(t,cfg,g,{}),nil)
    f:widget("WB_SearchMode_C", false)
    f:set("Start"); f.p.AlcoholCurrent = 0
    f:tick(context == "local" and "playing" or "unknown",nil,2)
end
do
    local f = toast("missing")
    for i=1,8 do eq(f:tick("unknown","player_world",1,0.25).outcome,nil) end
    local g = f:tick("unknown","await_result",1,0.25)
    eq(g.outcome,"bust")
    local t = {}
    eq(settings.trial(t,cfg,g,{}).percent,80)
    eq(settings.trial(t,cfg,g,{},true),nil)
    eq(settings.trial(t,cfg,g,{}),nil)
    f.b.bBusted = true; f:add("BustBoth")
    g = f:tick("unknown","player_world",1); eq(g.outcome,"draw")
    eq(settings.trial({},cfg,g,{}),nil)
end
do
    local f = toast("local")
    f:tick("playing","active")
    f.b.bBusted = true
    for _=1,10 do eq(f:tick("playing","active",1,0.25).outcome,nil) end
    f:add("BustBoth")
    local g = f:tick("draw","confirmed",1)
    eq(settings.trial({},cfg,g,{}),nil)
end
do
    local f = toast("other")
    f.gs.GetGameState = function() return f.asc end
    f:add("BustPlayer")
    f:tick("unknown","changed",1)
    f:tick("unknown","changed",1)
end
do
    local f = fixture()
    f:set("ShuffleDrinksOnBoard"); f:add("SelectTrickCard")
    f:tick("playing","active",1)
    f:set("BustPlayer",true); f:add("SelectedGlassBoth")
    f:tick("loss","confirmed",1)
    f:add("BustBoth"); f:tick("unknown","overlap")
    f:set("SelectedGlassBoth"); f:add("SelectedGlassBoth"); f:tick("unknown","overlap")
    f:set("SelectedGlassBoth"); f:add("Cheer"); f.items[4].PendingRemove = true
    f:tick("unknown","overlap")
    f:set("DrawCard"); f:add("Cheer"); f:tick("unknown","overlap")
    f:set("SelectedGlassBoth"); f:add("Mystery"); f:tick("unknown","new_state")
    f:set("SelectedGlassBoth")
    f.b.ActivatableAbilities = {Items = {f.spec("GA_MainGameState_BustPlayer_C"),GetArrayNum=function()return 1 end}}
    f.components = {f.asc,f.b}; f:tick("unknown","overlap")
    assert(f.log[#f.log]:find("stack=SelectedGlassBoth+BustPlayer*",1,true))
end
print(("game: %d offline assertions passed"):format(checks))
