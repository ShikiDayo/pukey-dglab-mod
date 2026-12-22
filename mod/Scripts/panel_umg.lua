-- UE4SS game thread only. Each host owns all of its UObject references.
local Layer = {}
Layer.__index = Layer

local function alive(o) return o and o:IsValid() end
local function xy(x, y) return { X = x, Y = y } end
local zero = { Left = 0, Top = 0, Right = 0, Bottom = 0 }
local function rgba(r, g, b, a) return { R = r, G = g, B = b, A = a or 1 } end
local ink = { -- linear RGB
    clear = rgba(0, 0, 0, 0), white = rgba(1, 1, 1),
    night = rgba(.013, .006, .021, .98), card = rgba(.034, .016, .045),
    field = rgba(.069, .037, .087), hover = rgba(.14, .065, .145),
    rose = rgba(1, .24, .48), wine = rgba(.43, .021, .135),
    focus = rgba(.27, .046, .146), danger = rgba(.61, .028, .077),
    text = rgba(.98, .93, .97), muted = rgba(.61, .47, .63), gray = rgba(.59, .59, .59),
    faded = rgba(.36, .27, .39), mint = rgba(.24, .86, .65), gold = rgba(1, .65, .25),
}
Layer.ink = ink

local function place(canvas, item, x, y, w, h)
    local slot = canvas:AddChildToCanvas(item)
    slot:SetSize(xy(w, h))
    slot:SetPosition(xy(x, y))
    return slot
end

local function make(self, kind)
    local class = self.classes[kind]
    if not class then
        class = StaticFindObject("/Script/UMG." .. kind)
        assert(alive(class), "UMG class missing: " .. kind)
        self.classes[kind] = class
    end
    local obj = StaticConstructObject(class, self.tree)
    assert(alive(obj), "UMG construction failed: " .. kind)
    return obj
end

function Layer.create(hud, w, h)
    local player = FindFirstOf("LocalPlayer")
    local pc = alive(player) and player.PlayerController
    if not alive(pc) then return end
    local lib = StaticFindObject("/Script/UMG.Default__WidgetBlueprintLibrary")
    local widget = lib:Create(pc, StaticFindObject("/Script/CommonUI.CommonUserWidget"), pc)
    assert(alive(widget), "Cannot create UMG host")
    local tree = widget.WidgetTree
    if not alive(tree) then
        tree = StaticConstructObject(StaticFindObject("/Script/UMG.WidgetTree"), widget)
        widget.WidgetTree = tree
    end
    local self = setmetatable({pc = pc, host = widget, lib = lib, tree = tree, hud = hud,
        classes = {}, nodes = {}, buttons = {}, sliders = {}, width = w, height = h}, Layer)
    local root = make(self, "CanvasPanel")
    tree.RootWidget = root
    root:SetVisibility(4) -- SelfHitTestInvisible
    widget:SetVisibility(hud and 3 or 4) -- HUD subtree does not take clicks
    self.canvas = make(self, "CanvasPanel")
    self.slot = place(root, self.canvas, 0, 0, w, h)
    return self
end

function Layer:sheet()
    if self.page then self.page.canvas:RemoveFromParent() end
    self.page = setmetatable({pc = self.pc, tree = self.tree, classes = self.classes,
        nodes = {}, buttons = {}, sliders = {}, canvas = make(self, "CanvasPanel")}, Layer)
    self.page.canvas:SetVisibility(4)
    place(self.canvas, self.page.canvas, 0, 0, self.width, self.height)
    return self.page
end

function Layer:position(ax, ay, percent)
    if self.ax ~= ax or self.ay ~= ay then
        local anchor = xy(ax, ay)
        self.slot:SetAnchors({ Minimum = anchor, Maximum = anchor })
        self.slot:SetAlignment(anchor)
        self.slot:SetPosition(xy(16 - 32 * ax, 16 - 32 * ay))
        self.canvas:SetRenderTransformPivot(anchor)
        self.ax, self.ay = ax, ay
    end
    -- Stay inside the viewport after DPI changes/window resizes.
    local ok, scale = pcall(function()
        local layout = StaticFindObject("/Script/UMG.Default__WidgetLayoutLibrary")
        local size = layout:GetViewportSize(self.pc)
        local dpi = layout:GetViewportScale(self.pc)
        if dpi <= 0 or size.X <= 0 or size.Y <= 0 then return 1 end
        local w, h = size.X / dpi, size.Y / dpi
        return math.max(.1, math.min((w - 32) / self.width, (h - 32) / self.height,
            h / 750 * percent / 100))
    end)
    if not ok then scale = percent / 100 end
    if self.scale ~= scale then
        self.canvas:SetRenderScale(xy(scale, scale))
        self.scale = scale
    end
end

function Layer:time()
    local ok, t = pcall(function()
        return StaticFindObject("/Script/Engine.Default__GameplayStatics"):GetRealTimeSeconds(self.pc)
    end)
    return ok and type(t) == "number" and t or os.clock()
end

function Layer:cursor()
    local pc = self.pc
    if self.hud or pc.bShowMouseCursor then return end
    if not self.restore then
        self.restore = true
        self.look = pcall(function() pc:SetIgnoreLookInput(true) end)
        self.move = pcall(function() pc:SetIgnoreMoveInput(true) end)
        self.mode = pcall(function() self.lib:SetInputMode_GameAndUIEx(pc, nil, 0, false, false) end)
    end
    pc.bShowMouseCursor = true
end

function Layer:show()
    self.host:AddToViewport(self.hud and 850 or 1050)
end

function Layer:valid()
    return alive(self.host) and alive(self.pc) and self.host:IsInViewport()
end

function Layer:destroy()
    local pc = self.pc
    if self.restore and alive(pc) then
        self.restore = false
        if self.look then pcall(function() pc:SetIgnoreLookInput(false) end) end
        if self.move then pcall(function() pc:SetIgnoreMoveInput(false) end) end
        if self.mode then pcall(function() self.lib:SetInputMode_GameOnly(pc, false) end) end
        pcall(function() pc.bShowMouseCursor = false end)
    end
    if alive(self.host) then self.host:RemoveFromParent() end
end

local function box(self, radius)
    local b = make(self, "Border")
    b:SetPadding(zero)
    b:SetVisibility(3)
    if radius then
        pcall(function()
            local brush = b.Background
            brush.DrawAs = 4
            brush.OutlineSettings.RoundingType = 0
            brush.OutlineSettings.CornerRadii = { X = radius, Y = radius, Z = radius, W = radius }
            b:SetBrush(brush)
        end)
    end
    return b
end

function Layer:rect(id, x, y, w, h, color, radius, alpha)
    local n = self.nodes[id]
    if not n then
        n = { box = box(self, radius), y = y, width = w, height = h }
        if id == "bg" and not self.hud then n.box:SetVisibility(0) end
        n.slot = place(self.canvas, n.box, x, y, w, h)
        self.nodes[id] = n
    end
    if n.color ~= color or n.alpha ~= alpha then
        n.box:SetBrushColor(alpha and rgba(color.R, color.G, color.B, alpha) or color)
        n.color, n.alpha = color, alpha
    end
    if n.y ~= y then n.slot:SetPosition(xy(x, y)); n.y = y end
    if n.width ~= w or n.height ~= h then n.slot:SetSize(xy(w, h)); n.width, n.height = w, h end
end

local function caption(self, size, centered, bold, radius)
    local b, t = box(self, radius), make(self, "TextBlock")
    local font = t.Font
    font.Size = size
    if bold then pcall(function() font.TypefaceFontName = FName("Bold") end) end
    t:SetFont(font)
    if self.hud then
        pcall(function()
            t:SetShadowOffset(xy(1, 1))
            t:SetShadowColorAndOpacity(ink.night)
        end)
    end
    if centered then t:SetJustification(1) end
    b:SetVerticalAlignment(2)
    b:SetContent(t)
    return {box = b, label = t}
end

local function paint(n, value, color, fill)
    if n.text ~= value then n.label:SetText(FText(value)); n.text = value end
    if n.color ~= color then
        n.label:SetColorAndOpacity({ ColorUseRule = 0, SpecifiedColor = color })
        n.color = color
    end
    if n.fill ~= fill then n.box:SetBrushColor(fill); n.fill = fill end
end

function Layer:text(id, x, y, w, h, size, value, color, centered, bold)
    local n = self.nodes[id]
    if not n then
        n = caption(self, size, centered, bold)
        place(self.canvas, n.box, x, y, w, h)
        self.nodes[id] = n
    end
    paint(n, value, color or ink.text, ink.clear)
end

-- Toggle state latches even a very short click until the next game-thread tick.
local function latch(self, child)
    local cb = make(self, "CheckBox")
    pcall(function() cb.IsFocusable = false end)
    pcall(function() cb.HorizontalAlignment = 0 end)
    pcall(function()
        local style = cb.WidgetStyle
        style.CheckBoxType = 1
        style.Padding = zero
        for _, name in ipairs({"Checked", "Unchecked", "Background"}) do
            for _, suffix in ipairs({"Image", "HoveredImage", "PressedImage"}) do
                pcall(function() style[name .. suffix].DrawAs = 0 end)
            end
        end
        cb.WidgetStyle = style
    end)
    cb:SetContent(child)
    return cb
end

local function enable(n, value)
    if n.enabled ~= value then n.control:SetIsEnabled(value); n.enabled = value end
end

function Layer:button(id, x, y, w, h, value, enabled, focused, fill)
    local n = self.buttons[id]
    if not n then
        n = caption(self, 13, true, true, 9)
        n.control = latch(self, n.box)
        place(self.canvas, n.control, x, y, w, h)
        self.buttons[id] = n
    end
    enable(n, enabled)
    local bg = fill or ink.field
    if focused and not fill then bg = ink.focus end
    if enabled and n.control:IsHovered() then bg = fill and ink.wine or ink.hover end
    paint(n, focused and (">  " .. value) or value, enabled and ink.text or ink.muted, bg)
end

function Layer:slider(id, x, y, w, bounds, value, enabled)
    local n = self.sliders[id]
    if not n then
        local slider = make(self, "Slider")
        slider:SetMaxValue(bounds[2])
        slider:SetMinValue(bounds[1])
        slider:SetStepSize(bounds[3])
        slider:SetSliderBarColor(ink.faded)
        slider:SetSliderHandleColor(ink.rose)
        pcall(function() slider.IsFocusable = false end)
        place(self.canvas, slider, x, y, w, 38)
        n = { control = slider, min = bounds[1], step = bounds[3] }
        self.sliders[id] = n
    end
    enable(n, enabled)
    if n.value ~= value then n.control:SetValue(value); n.value = value end
end

-- Drain ALL latched controls; never replay a lower-priority command on a later tick.
function Layer:poll()
    local id, nextValue
    for key, n in pairs(self.buttons) do
        if n.control:IsChecked() then
            n.control:SetIsChecked(false)
            if n.enabled and (not id or key == "stop" or id == "start") then id = key end
        end
    end
    for key, n in pairs(self.sliders) do
        local v = n.control:GetValue()
        if math.abs(v - n.value) > .001 then
            if not id and n.enabled then
                id = key
                nextValue = n.min + math.floor((v - n.min) / n.step + .5) * n.step
            end
            n.value = nil -- re-sync to cfg even if clamped or rejected
        end
    end
    return id, nextValue
end

function Layer:qr(path, x, y, size)
    if self.path ~= path then
        if self.image then self.image:RemoveFromParent(); self.image = nil end
        self.path = path
        if path then
            local ok, tex = pcall(function()
                local lib = StaticFindObject("/Script/Engine.Default__KismetRenderingLibrary")
                return lib:ImportFileAsTexture2D(self.pc, path)
            end)
            if ok and alive(tex) then
                self.image = make(self, "Image")
                self.image:SetBrushFromTexture(tex, false)
                self.image:SetVisibility(3)
                place(self.canvas, self.image, x, y, size, size)
            end
        end
    end
    return self.image ~= nil
end

return Layer
