-- Read-only. Call sample on the game thread; never retain UE pointers across ticks.
local Game = {}
Game.__index = Game

-- Exact GA_MainGameState_* names. A loaded class, inactive spec or arbitrary new
-- state is NOT evidence that a battle is being played.
local phases = {
    Start = "playing", ["1stCheers"] = "playing", Cheer = "playing",
    ChoiseSkillItem = "playing", CoinFlip = "playing", CustomDeck = "playing",
    DrawCard = "playing", PlayDrinkToBoard = "playing", ReduceAlcohol = "playing",
    SelectGlassBartender = "playing", SelectGlassPlayer = "playing",
    SelectTrickCard = "playing", SelectedGlassBoth = "playing",
    ShuffleDrinksOnBoard = "playing", SuggestChangeRules = "playing",
    BustPlayer = "loss", BustBartender = "win", BustBoth = "draw", GameOver = "gameover",
    Ending = "idle", Ending_01 = "idle", Ending_02 = "idle",
}

local function address(o)
    if o and o:IsValid() then
        local id = o:GetAddress()
        if math.type(id) == "integer" and id ~= 0 then return id end
    end
end

local function inWorld(o, world)
    return address(o) and address(o:GetWorld()) == world
end

local function shown(world, class)
    for _, w in ipairs(FindAllOf(class) or {}) do
        if inWorld(w, world) and w:IsInViewport() then
            local v = w:GetVisibility() -- ESlateVisibility: 1=Collapsed, 2=Hidden
            if v ~= 1 and v ~= 2 then return true end
        end
    end
    return false
end

local function integer(x)
    return type(x) == "number" and math.tointeger(x) or nil
end

-- Only log a class token, never an instance path or an address.
local function class(o)
    return (o:GetFullName():match("^([%w_]+) ") or "?"):sub(1, 48)
end

local function outerMatch(o, world, reported)
    local level = false
    for _ = 1, 8 do
        o = o:GetOuter()
        local outer = address(o)
        if not outer then break end
        if outer == world then return true, level end
        local kind = class(o)
        if kind == "World" then break end
        if outer == reported and kind == "Level" then level = true end
    end
    return false
end

-- Neither a shared GameInstance nor GetPlayerController alone proves that a
-- persistent player belongs to the current match.
local function origin(o, s, role)
    if not address(o) then return "absent" end
    local reported = o:GetWorld()
    local id = address(reported)
    if id == s.world then return "direct" end
    local owned, level = outerMatch(o, s.world, id)
    if not id then return owned and "outer" or "unbound" end
    local kind = class(reported)
    local samePC = false
    if role or level then
        local ok, pc = pcall(function() return address(s.gs:GetPlayerController(o, 0)) end)
        samePC = ok and pc == s.pc
        if role == "playerCheck" and samePC and kind == "World" and not owned then
            s.playerWorld = id
        end
        if role then
            s[role] = kind .. (owned and ":outer" or ":other") ..
                (samePC and ":local" or (ok and ":other" or ":error"))
        end
    end
    if level and samePC and kind == "Level" and s.worldClass == "World" then
        return "context"
    end
    return "foreign"
end

-- The 27430232 player may report a different outer World, even during a live
-- toast. Require the engine to resolve the same *world-local* GameState too.
local function playerContext(s, pc, player)
    local here = s.gs:GetGameState(pc)
    local other = s.gs:GetGameState(player)
    if not inWorld(here, s.world) or not address(other) then return "missing" end
    if address(here) ~= address(other) then return "other" end
    return "local", address(here)
end

local function localGameState(s, pc)
    local ok, gs = pcall(function() return s.gs:GetGameState(pc) end)
    if not ok then return nil end -- optional API for an already world-bound player
    local readable, id = pcall(function()
        local id = address(gs)
        if id then return address(gs:GetWorld()) == s.world and id or false end
    end)
    if not readable then return false end
    return id -- false distinguishes a returned but unverified object from absence
end

local function bound(source)
    return source == "direct" or source == "outer" or source == "context"
end

-- Never take the first stale instance after map travel. A unique unbound
-- subsystem may supply a display value; the actors are checked independently.
local function subsystem(s)
    local selected, unbound, count = nil, nil, 0
    for _, m in ipairs(FindAllOf("BCS_MainGameSubsystem") or {}) do
        local owner = origin(m, s)
        if bound(owner) then
            if selected then return nil, "many_main" end
            selected, s.mainOrigin = m, owner
        elseif owner == "unbound" then
            unbound, count = m, count + 1
        end
    end
    if selected then return selected end
    if count > 1 then return nil, "many_main" end
    if unbound then
        s.mainOrigin = "unbound"
        return unbound
    end
    return nil, "no_main"
end

local function scale(p)
    local current, max = integer(p.AlcoholCurrent), integer(p.AlcoholMax)
    if current and current >= 0 and current < 99999 and max and max > 0 and max < 99999 then
        return { current = current, max = max }
    end
end

-- Diagnostic fallback for a missing subsystem link. Never choose by array
-- order, use a generic drinker, or feed a separately found actor into advance.
local function detachedPreview(s)
    local player
    for _, o in ipairs(FindAllOf("BCS_Drinker_Player") or {}) do
        if bound(origin(o, s)) then
            if player then return end
            player = o
        end
    end
    if not player then return end
    local p = player.DrinkerStatus
    if address(p) then return scale(p) end
end

-- Some parent abilities stay active for the whole toast. Resolve the set,
-- never the first spec. No ordering of the UE array is implied.
local function resolve(s, names, seen)
    if #names == 0 then return "no_state" end
    local result, toast = nil, true
    for _, name in ipairs(names) do
        local phase = phases[name]
        if not phase then return "new_state" end
        if phase == "idle" then
            if #names > 1 then return "overlap" end
        elseif phase == "playing" then
            if name ~= "SelectedGlassBoth" and name ~= "Cheer" and name ~= "1stCheers" then toast = false end
        else
            if result and not ((result == "BustPlayer" and name == "GameOver") or
                    (result == "GameOver" and name == "BustPlayer")) then return "overlap" end
            if result ~= "GameOver" then result = name end
        end
    end
    if #names > 1 and not toast then
        -- Allow a short hand-off after shuffling. Don't merge arbitrary
        -- playing phases simply because they have the same output mode.
        if #names ~= 2 or not seen.ShuffleDrinksOnBoard or
                not (seen.SelectGlassPlayer or seen.SelectTrickCard) then return "overlap" end
    end
    s.ga = result or names[1]
    s.phase = phases[s.ga]
end

local function state(s, previous)
    local components = FindAllOf("BCS_AbilitySystemComponent") or FindAllOf("AbilitySystemComponent") or {}
    s.scan = "components"
    local names, seen, conflict = {}, {}, false
    s.components, s.localComponents, s.specs, s.active = #components, 0, 0, 0
    for _, asc in ipairs(components) do
        if bound(origin(asc, s)) then
            s.localComponents = s.localComponents + 1
            if previous and address(asc) == previous then s.previousASC = previous end
            s.scan = "items"
            local items = asc.ActivatableAbilities.Items
            for i = 1, items:GetArrayNum() do
                s.specs = s.specs + 1
                s.scan = "count"
                local spec = items[i]
                local n = integer(spec.ActiveCount)
                if not n or n < 0 or n > 255 then return "bad_count" end
                if n > 0 then
                    s.active = s.active + 1
                    s.scan = "ability"
                    local ability = spec.Ability
                    if not address(ability) then return "no_ability" end
                    local name = ability:GetFullName():match("^GA_MainGameState_([%w_]+)_C ")
                    if name then
                        local id = address(asc)
                        local pending = spec.PendingRemove == true or spec.PendingRemove == 1
                        if seen[name] or n ~= 1 or pending or (s.asc and s.asc ~= id) then conflict = true end
                        s.asc = s.asc or id
                        seen[name], names[#names+1] = true, name
                        local tag = name:sub(1,40) .. (pending and "!" or "") .. (n ~= 1 and "x"..n or "")
                        if id ~= s.asc then tag = tag .. "*" end
                        s.stack = s.stack and (s.stack .. "+" .. tag):sub(1,200) or tag
                    end
                end
            end
        end
    end
    if s.localComponents == 0 then return "no_asc" end
    if conflict then return "overlap" end
    s.selected = seen.SelectedGlassBoth
    return resolve(s, names, seen)
end

local function expected(s)
    return s.p and (s.b and "draw" or "loss") or (s.b and "win" or nil)
end

local function bustResult(phase)
    return phase == "gameover" and "loss" or phase
end

local function read(s, r)
    s.step = "world"
    local lp = FindFirstOf("LocalPlayer")
    local pc = address(lp) and lp.PlayerController
    local world = address(pc) and pc:GetWorld()
    s.world = address(world)
    if not s.world then return "no_world" end
    s.pc, s.worldClass = address(pc), class(world)

    s.step = "clock"
    local gs = StaticFindObject("/Script/Engine.Default__GameplayStatics")
    if not address(gs) then return "no_statics" end
    s.gs = gs
    local paused = gs:IsGamePaused(pc)
    if type(paused) ~= "boolean" then return "no_pause" end
    s.time = gs:GetRealTimeSeconds(pc)
    if type(s.time) ~= "number" or not (s.time >= 0 and s.time < math.huge) then return "no_time" end
    if paused then s.pause = "pause" end

    s.step = "ui"
    if not paused and (shown(s.world, "WB_GameMenu_C") or shown(s.world, "WB_Setting_C")) then s.pause = "menu" end
    if s.pause and (not r or not s.guard) then return s.pause, "paused" end
    if shown(s.world, "WB_Title_C") then return "lobby", "idle" end
    if shown(s.world, "WB_SearchMode_C") then s.overlay = "lobby"
    elseif shown(s.world, "WB_Ending_C") or shown(s.world, "WB_ComicEvent_C") then s.overlay = "story" end
    -- An overlay cannot establish a result. Once observed, keep checking
    -- the underlying sources even when its timer can no longer continue.
    local after = r and r.result
    local afterLoss = after == "loss" or after == "gameover"
    if s.overlay and not after then return s.overlay, "idle" end

    s.step = "players"
    local main, missing = subsystem(s)
    s.main = address(main)
    if not s.main then return missing end
    if after and not bound(s.mainOrigin) then return "no_main" end
    local player = main.Player
    s.playerActor = address(player)
    local p = s.playerActor and player.DrinkerStatus
    s.player = address(p)
    if not s.player then return s.playerActor and "no_player_status" or "no_player" end
    s.step = "values"
    s.preview = scale(p)
    if not s.preview then return "bad_scale" end
    s.current, s.max = s.preview.current, s.preview.max
    s.p = p.bBusted
    if type(s.p) ~= "boolean" then return "bad_flags" end
    s.step = "bartender"
    local bartender = main.Bartender
    s.bartenderActor = address(bartender)
    local b = s.bartenderActor and bartender.DrinkerStatus
    s.bartender = address(b)
    if not s.bartender then return s.bartenderActor and "no_bartender_status" or "no_bartender" end
    if s.player == s.bartender then s.preview = nil; return "same_status" end
    s.step = "values"
    s.b = b.bBusted
    if type(s.b) ~= "boolean" then return "bad_flags" end

    -- Read both sources before applying the veto. Never use the opponent's
    -- scale to calculate intensity.
    s.step = "origin"
    s.playerOrigin = origin(player, s, "playerCheck")
    s.bartenderOrigin = origin(bartender, s, "bartenderCheck")
    if s.playerOrigin == "foreign" and s.playerWorld and
            s.mainOrigin == "direct" and s.bartenderOrigin == "direct" and s.worldClass == "World" then
        local ok, kind, id = pcall(playerContext, s, pc, player)
        s.context = ok and kind or "error"
        if id then s.gameState, s.playerOrigin = id, "gameState"
        else s.localOnly = true end
    end
    s.step = "abilities"
    local err = state(s, r and r.asc)
    if s.phase == "idle" and not after then return "ending", "idle" end
    if (not bound(s.playerOrigin) and not s.gameState and not s.localOnly) or not bound(s.bartenderOrigin) then
        s.scan = err or "active"
        if s.playerOrigin == "foreign" then return "player_world" end
        if s.bartenderOrigin == "foreign" then return "bartender_world" end
        return "unbound_players"
    end
    -- Either defeated actor can retain its flag after the round ASC unloads.
    -- While a loss still has its ASC, keep the existing postloss deadline.
    local emptyBar = after and s.overlay == "lobby" and err == "no_state"
    local flags = expected(s)
    local resultBar = emptyBar and r.verified and not s.localOnly and
        (after == "win" or (afterLoss and not s.previousASC))
    s.barTail = resultBar and flags == bustResult(after) and (r.ready or r.closed)
    if emptyBar and not s.previousASC and (not flags or s.barTail) then
        s.lobbyUnloaded = true
    elseif err and not (after and s.previousASC and err == "no_state" and (s.overlay or (not s.p and not s.b))) then
        s.scan = err; return err
    end
    s.scan = err or "active"
    if s.worldClass ~= "World" then return "world_type" end
    s.step = "ui"
    if s.lobbyUnloaded and not resultBar then return end
    if shown(s.world, "WB_GameOver_C") and s.phase ~= "gameover" then
        -- The generic screen can appear late on a genuine win. It is not
        -- evidence of any result, and advance still checks identity and time.
        if after ~= "win" or not (r.ready or r.closed) or s.phase ~= "win" or s.p or not s.b or s.localOnly then
            return "screen_conflict"
        end
    end
    if resultBar and s.lobbyUnloaded and
            not shown(s.world, "WB_Ending_C") and not shown(s.world, "WB_ComicEvent_C") then
        s.emptyBar = flags or "clean"
    end
    if s.lobbyUnloaded or s.barTail then return end
    local toastTail = afterLoss and s.phase == "playing" and s.p and
        (s.selected or s.ga == "Cheer" or s.ga == "1stCheers")
    if s.overlay and s.phase == "playing" and not toastTail then s.transition = s.overlay end
    if s.phase == "idle" or err == "no_state" or toastTail then
        s.phase = "postloss" -- internal transition; only an open loss can publish postloss
        s.transition = s.overlay or (s.scan == "no_state" and "between" or toastTail and "toast_tail" or "ending")
    end
    if s.selected and s.p and not s.b then
        local other = scale(b)
        s.singleBust = other and other.current < other.max and s.current >= s.max
    end
    local draw = s.phase == "draw" and s.p and s.b
    local replay = after == "draw" and s.ga == "Start" and not s.overlay and not s.p and not s.b and
        (r.nextDraw ~= nil or (r.ready and not r.closed))
    if bound(s.playerOrigin) and (draw or replay) then
        s.directGameState = localGameState(s, pc)
        s.checkDrawGameState = replay
    end
end

function Game.new(log)
    return setmetatable({ log = log, round = 0 }, Game)
end

function Game:reset()
    -- Monotonic within this mod session, even on a retry of the same game round.
    self.match, self.start, self.drink, self.lastLog = nil, nil, nil, nil
end

function Game:install()
    if self.installed then return end
    self.installed = true
    for _, event in ipairs({ "Start", "OnPlayerDrinkedForAchievement" }) do
        local ok = pcall(RegisterHook, "/Script/Bacchus.BCS_MainGameSubsystem:" .. event, function(ctx)
            -- A pre-hook never changes arguments or returns an override. A hook
            -- alone cannot start a round, confirm a drink amount or cause a loss.
            pcall(function()
                local id = address(ctx:get())
                if not id then return end
                if event == "Start" then self.start = id else self.drink = id end
                pcall(self.log, "game event=" .. event)
            end)
        end)
        pcall(self.log, "game hook=" .. event .. (ok and " ok" or " unavailable"))
    end
end

local sessionKeys = { "world", "pc", "main", "gameState", "playerWorld", "context" }
local roundKeys = { "playerActor", "bartenderActor", "player", "bartender" }

local function differ(r, s, keys, change)
    for _, key in ipairs(keys) do
        if r[key] ~= s[key] then change = change and change .. "," .. key or key end
    end
    return change
end

local function changed(r, s, newASC)
    local asc = not newASC and not s.lobbyUnloaded and r.asc ~= (s.asc or s.previousASC)
    return differ(r, s, roundKeys, differ(r, s, sessionKeys, asc and "asc" or nil))
end

local function identity(s)
    local r = { asc = s.asc }
    for _, key in ipairs(sessionKeys) do r[key] = s[key] end
    for _, key in ipairs(roundKeys) do r[key] = s[key] end
    return r
end

local function stop(r)
    -- A fault invalidates both kinds of telemetry but must not reopen an
    -- outcome. Only a fresh round can establish another result.
    if r then
        r.ready, r.bust, r.closed = false, nil, nil
        r.lobbyUnloaded, r.nextASC, r.nextDraw, r.recheckMax = nil, nil, nil, nil
        r.emptyBar = nil
    end
end

local function close(r, time, reason)
    r.ready, r.bust, r.time = false, nil, time
    r.closed = r.closed or reason
    r.nextDraw = nil
end

local function advance(self, s)
    local r = self.match
    local interrupted = s.guard
    local hooked = self.start == s.main
    if hooked then self.start = nil end
    local playing = s.phase == "playing"
    local clean = not s.p and not s.b
    local verified = not s.localOnly and bound(s.mainOrigin)
    local fromBar = r and r.fromBar
    local lastEmptyBar = r and r.emptyBar
    if r then r.emptyBar = nil end
    if interrupted then
        -- A background observation may have set r.ready. Recovery still
        -- needs clean play; a new Start must be visible and unambiguous.
        local starting = hooked or s.ga == "Start"
        if not verified or self.start or (playing and not clean) or
                (s.ga == "Start" and s.current >= s.max) or
                (starting and (not playing or s.overlay or s.pause)) then
            stop(r)
            return "unknown", "changed"
        end
    end
    -- scale() already checks the lower bound. After a drink at the bar the
    -- meter can be nonzero, but a full meter contradicts a clean entry.
    local entryScaleOK = not (fromBar or interrupted) or s.current < s.max
    local cleanStart = playing and s.ga == "Start" and clean and verified and entryScaleOK
    -- At the bar only a clean Start may replace the unloaded ASC. A Start
    -- behind the overlay reserves that ASC, never authorizing a result.
    local replacing = r and r.closed and r.lobbyUnloaded and cleanStart
    local pending = r and playing and r.nextASC == s.asc and entryScaleOK and
        (not r.recheckMax or (s.max == r.recheckMax and s.current == 0 and not s.previousASC)) and
        (not fromBar or (clean and verified)) and not (interrupted and (s.overlay or s.pause))
    local nextDraw = r and r.nextDraw
    local change = r and changed(nextDraw or r, s, replacing or pending)
    local directChanged = s.checkDrawGameState and (r.drawStateBroken or r.directGameState ~= s.directGameState)
    if directChanged then change = change and change .. ",directGameState" or "directGameState" end
    local drawStart = cleanStart and not s.overlay and s.current == 0
    -- A direct replay may recreate round objects without loading the bar.
    -- Hold at zero and require a second Start from the exact new sources.
    local proposing = change and not directChanged and drawStart and not nextDraw and r.result == "draw" and
        r.verified and r.ready and not r.closed and not differ(r, s, sessionKeys)
    s.changed = change
    if change and not proposing then
        -- A lost transition cannot prove a new round. Start can: require
        -- another clean poll from the new ASC, never just a hook or a timer.
        stop(r)
        if change == "asc" and r.verified and r.result ~= "draw" and s.current == 0 and
                not s.previousASC and cleanStart and not s.overlay and not s.pause and
                r.interrupted and s.time > r.time then
            r.nextASC, r.time, r.fromBar, r.recheckMax = s.asc, s.time, true, s.max
            return "unknown", "recheck_start"
        end
        return "unknown", "changed"
    end
    if r and s.time <= r.time then
        stop(r)
        return "unknown", "clock_stall"
    end
    if interrupted and s.pause then
        if not playing then stop(r); return "unknown", "conflict" end
        r.interrupted, r.time = true, s.time
        return "paused", s.pause
    end
    -- A delayed empty sample is safe only as zero. Observe a fresh *empty*
    -- poll before accepting any Start, even from the exact previous ASC.
    if r and r.barNeedsSample and not s.emptyBar and not pending then
        stop(r)
        return "unknown", "gap"
    end
    local resumingBar = fromBar and cleanStart and (r.ready or r.closed)
    if (replacing or pending or proposing or nextDraw or resumingBar) and s.time - r.time > 0.5 then
        stop(r)
        return "unknown", "gap"
    end
    if r and not pending then r.nextASC = nil end
    if proposing then
        close(r, s.time, "closed")
        r.nextDraw = identity(s)
        r.nextDraw.max = s.max
        return "finished", "draw_restart"
    end
    if nextDraw and (not drawStart or nextDraw.max ~= s.max) then
        stop(r)
        return "unknown", "conflict"
    end
    if s.lobbyUnloaded or s.barTail or (playing and s.transition) then
        if not (r.ready or r.closed) then return "unknown", "unarmed" end
        local gap = s.time - r.time > 0.5
        if gap and not (r.closed and lastEmptyBar and lastEmptyBar == s.emptyBar) then
            stop(r)
            return "unknown", "gap"
        end
        if not clean and not s.barTail then stop(r); return "unknown", "conflict" end
        if r.verified then
            close(r, s.time, "closed")
            if s.barTail or s.emptyBar then r.fromBar = true end
            s.barRecheck = gap and "pending" or (r.barNeedsSample and "confirmed" or nil)
            -- A delayed poll can still verify the same zero bar, but only
            -- a timely one clears the barrier before the next Start.
            r.emptyBar, r.barNeedsSample = s.emptyBar, gap or nil
            if s.lobbyUnloaded then
                r.lobbyUnloaded, r.nextASC = true, nil
            elseif cleanStart then
                r.lobbyUnloaded, r.nextASC = nil, s.asc
            else
                r.lobbyUnloaded = nil
            end
        else stop(r) end
        return "idle", s.overlay
    end
    if playing then
        local sameStart = r and r.replayStart and s.ga == "Start"
        local cleanHook = hooked and clean and verified and not sameStart
        if fromBar and not (cleanStart or pending) then
            stop(r)
            return "unknown", "await_start"
        end
        if not r or cleanHook or pending or nextDraw or ((r.result or interrupted) and s.ga == "Start" and not sameStart) then
            stop(r)
            if not clean then return "unknown", "late_join" end
            self.round = self.round + 1
            r = identity(s)
            self.match = r
        elseif r.result then
            -- A normal playing GA is not proof of a new round after a result.
            stop(r)
            return "unknown", "await_start"
        elseif not r.ready and (s.p or s.b) then
            return "unknown", "late_join"
        end
        r.replayStart = s.ga == "Start"
        -- No terminal GA yet. A sustained, observed solo bust may illustrate
        -- the pattern locally, but is NEVER a device loss or Game Over.
        if not s.singleBust or not r.ready or s.time - r.time > 0.5 then
            r.bust = nil
        elseif self.drink == s.main and r.below then
            r.bust = s.time
        end
        r.below = not s.p and not s.b and s.current < s.max
        r.ready, r.time, r.verified, r.interrupted = true, s.time, verified, nil
        if r.bust and s.time - r.bust >= 2 then
            s.outcome = "bust"
            -- A verified local toast can wait at zero for the terminal GA.
            -- The visual-only fallback must never grant that continuation.
            return s.localOnly and "unknown" or "settling", "await_result"
        end
        return "playing", "active"
    end

    if r then r.lobbyUnloaded, r.replayStart = nil, nil end
    if not r or not (r.ready or r.closed) then return "unknown", "unarmed" end
    if s.time - r.time > 0.5 then
        stop(r)
        return "unknown", "gap"
    end
    local flags = expected(s)
    if s.phase == "postloss" then
        if flags and flags ~= bustResult(r.result) then
            stop(r)
            return "unknown", "conflict"
        end
    else
        if not bound(s.mainOrigin) then stop(r); return "unknown", "no_main" end
        if flags ~= bustResult(s.phase) then
            stop(r)
            return "unknown", "conflict"
        end
        if r.result and s.phase ~= r.result and not (r.result == "loss" and s.phase == "gameover") then
            stop(r)
            return "unknown", "reversal"
        end
        if s.phase == "draw" then
            -- Pin the first confirmed draw, not the most recent readable value.
            -- A temporary break during the hold cannot be repaired by Start.
            if not r.result then r.directGameState = s.directGameState end
            if s.directGameState == false or r.directGameState ~= s.directGameState then
                r.drawStateBroken = true
            end
        end
        r.since = r.since or s.time
        r.result = s.phase
        r.verified = not s.localOnly
    end
    r.time = s.time
    if r.verified then
        local nonLoss = r.result == "win" or r.result == "draw"
        if s.time - r.since >= 30 then close(r, s.time, "expired")
        elseif nonLoss and s.phase == "postloss" then close(r, s.time, "closed") end
        -- A closed loss with clean flags at the bar is ordinary idle, not
        -- postloss continuation. A manually stopped user may arm there again.
        if s.overlay == "lobby" and (nonLoss or (r.closed and not flags and s.phase == "postloss")) then
            close(r, s.time, "closed")
            return "idle", "lobby"
        end
    elseif s.time - r.since >= 30 then
        stop(r)
        return "unknown", "player_world"
    end
    if r.closed then return "finished", r.closed end
    -- Transitions cannot establish a result or scale. Only a running timer
    -- may consume postloss, and it keeps the original outcome and deadline.
    s.outcome = r.result
    if s.phase == "postloss" then return "postloss", s.transition end
    return s.phase, "confirmed"
end

function Game:sample(waiting)
    local r = self.match
    local s = {guard = waiting or r and r.interrupted}
    local ok, reason, phase = pcall(read, s, r)
    if not ok then reason, phase = "read_" .. s.step, nil end
    -- Title, overlays and Ending alone bypass identity checks. Only the
    -- validated bar in advance() can return an interrupted session to idle.
    if r and s.guard and phase == "idle" then reason, phase = "unverified_idle", "unknown" end
    if reason then
        if r then r.emptyBar = nil end
        if r and r.result and (phase == "paused" or phase == "idle") then
            if r.world ~= s.world or r.pc ~= s.pc or s.worldClass ~= "World" then
                stop(r)
                phase, reason = "unknown", "changed"
            elseif s.time <= r.time then
                stop(r)
                phase, reason = "unknown", "clock_stall"
            elseif r.verified and (r.ready or r.closed) then
                close(r, s.time, "closed")
                -- The title screen is not a transition into the pending game.
                if phase == "idle" then
                    r.lobbyUnloaded, r.nextASC = nil, nil
                    if r.barNeedsSample then stop(r) end
                end
            else
                stop(r)
            end
        else
            stop(r)
            if phase == "idle" then self.match = nil end
        end
        phase = phase or "unknown"
        if phase == "unknown" then self.start = nil end
        if reason == "no_player" or reason == "no_main" or reason == "many_main" then
            local found, preview = pcall(detachedPreview, s)
            if found and preview then
                s.preview, s.playerOrigin = preview, "detached"
                s.current, s.max = preview.current, preview.max
            end
        end
    else
        phase, reason = advance(self, s)
        if s.localOnly and (reason == "active" or reason == "confirmed" or phase == "postloss") then
            phase, reason = "unknown", "player_world"
        end
    end
    -- A partial frame has no authority. Keep the last identities for the
    -- next complete poll, never its output, draft outcome or running timer.
    if phase == "unknown" and r and r.verified then r.interrupted = true end
    self.drink = nil
    local valid = reason == "active" or reason == "confirmed"
    local snapshot = {
        phase = phase, round = self.round, reason = reason,
        current = valid and s.current or 0, max = valid and s.max or 0,
        preview = phase == "unknown" and s.preview or nil,
        outcome = s.outcome, time = s.time,
    }
    local line = ("game round=%d phase=%s reason=%s ga=%s flags=%s/%s scale=%s/%s"):format(
        self.round, phase, reason, (s.ga or "-"):sub(1, 40),
        type(s.p) == "boolean" and tostring(s.p) or "-", type(s.b) == "boolean" and tostring(s.b) or "-",
        tostring(s.current), tostring(s.max))
    if s.playerOrigin then
        line = line .. " actors=" .. s.playerOrigin .. "/" .. (s.bartenderOrigin or "-")
    end
    if s.stack and s.stack ~= s.ga then line = line .. " stack=" .. s.stack end
    if s.context then line = line .. " context=" .. s.context end
    if s.changed then line = line .. " changed=" .. s.changed end
    if s.overlay then line = line .. " overlay=" .. s.overlay end
    if s.barRecheck then line = line .. " bar_recheck=" .. s.barRecheck end
    if s.outcome then line = line .. " outcome=" .. s.outcome end
    if s.scan and not valid then
        line = line .. (" scan=%s asc=%d/%d specs=%d active=%d"):format(
            s.scan, s.localComponents, s.components, s.specs, s.active)
    end
    if s.playerCheck or s.bartenderCheck or reason == "world_type" then
        line = line .. (" world=%s main=%s checks=%s/%s"):format(s.worldClass,
            s.mainOrigin, s.playerCheck or "-", s.bartenderCheck or "-")
    end
    if line ~= self.lastLog then
        self.lastLog = line
        pcall(self.log, line)
    end
    return snapshot
end

return Game
