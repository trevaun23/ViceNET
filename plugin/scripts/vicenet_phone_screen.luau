--!strict
-- ViceNet on the phone's own display, when it was opened from its icon on the game's phone: the same pages
-- ViceNet.exe sends for its panel, drawn into the display's render target, so they move and tilt with the phone.
-- The way the phone folder (vise-apps) and Trailer Hoes do it. Used by scripts\vicenet_apps.luau; opened with
-- ViceNet's hotkey, or when the display can't be had, that script draws its panel as before.

local Draw = require("ui_kit_draw")

local Screen = {}

local HASH = {
    ["HUD::SET_TEXT_RENDER_ID"] = "0xD72A98A81AAF321E",
    ["HUD::GET_DEFAULT_SCRIPT_RENDERTARGET_RENDER_ID"] = "0x92C93F43E72CA7D7",
    ["GRAPHICS::_ALLOCATE_RENDER_TARGET"] = "0x1C97BB4B57671734",
    ["GRAPHICS::_DEALLOCATE_RENDER_TARGET"] = "0xB349B42239365CDF",
    ["GRAPHICS::_UPDATE_RENDER_TARGET_ON_ENTITY"] = "0x8322B5196D98C143",
    ["HUD::_GET_ENTITY_RENDER_TARGET_ID"] = "0x05DB53CE80F94EE6",
}
-- the game's menu controls the phone hears, off while ViceNet is on it (as the phone folder does)
local BLOCK = {
    0x911CB09E, 0x0DC15ADD, 0x6319DB71, 0x4403F97F, 0xB1DA5574, 0x05CA7C52,
    0xAD7FCC5B, 0x1AF81D9E, 0xA65EBAB4, 0x65F9EC5B, 0x82A9B758, 0xDEB34313,
    0x43DBF61F, 0x37933367, 0xC7B5340A, 0x308588E6, 0x22A3B800, 0x156F7119,
    0xD596CFB0, 0x771D6E13, 0x7C0162C0, 0x4CF871D0,
}
local RT_W, RT_H = 690, 1206
-- Every letter is one of the game's script sprites, and the game shows 400 a frame: this many are ours. The display keeps
-- what was drawn on it, so a page is laid out in bands across it (the title, each
-- message, each contact, the text bar), every one with its own ground, and a frame draws as many of them as it can. This
-- way the limit is for a band, not for the page.
Screen.BUDGET = 335

local C = {
    wall = { 16, 18, 26, 1 },
    head = { 27, 29, 40, 1 },
    line = { 247, 178, 210, 1 },
    sel = { 62, 48, 84, 1 },
    accent = { 250, 72, 143, 1 },
    white = { 242, 245, 252, 1 },
    muted = { 160, 168, 186, 1 },
    good = { 140, 240, 168, 1 },
    warn = { 255, 184, 77, 1 },
    mine = { 43, 122, 240, 1 },
    theirs = { 44, 47, 58, 1 },
    field = { 38, 41, 52, 1 },
}
local FACES = { { 214, 92, 122, 1 }, { 92, 132, 214, 1 }, { 74, 160, 120, 1 }, { 190, 128, 62, 1 }, { 142, 104, 206, 1 },
    { 64, 154, 178, 1 } }

local W, H = 618, 1080
local PAD = 26

-- VISE's Luau has no utf8 library
local CHAR = "[%z\1-\127\194-\244][\128-\191]*"
local function ulen(s: string): number
    local _, n = string.gsub(s, "[^\128-\191]", "")
    return n
end
-- where the n-th letter starts
local function uat(s: string, n: number): number?
    local i = 0
    for at in string.gmatch(s, "()[^\128-\191]") do
        i += 1
        if i == n then
            return at :: any
        end
    end
    return nil
end
local function call(name: string, sig: string, ...: any): (boolean, ...any)
    return pcall(vise.native.call, (HASH :: any)[name] or name, sig, ...)
end
local function valid(h: any): boolean
    return type(h) == "string" and vise.native.handle_valid(h)
end
-- The game's letters on the phone have no Portuguese or Spanish accents beyond à ç é è ñ: those are drawn as the plain
-- letter with the accent on top, made of small blocks ("a" acute, "g" grave, "c" circumflex, "t" tilde, "u" two dots,
-- "o" ring, "z" cedilla).
local MARKS: { [string]: { string } } = {}
for mark, pairs_ in {
    a = "áa íi óo úu ýy ÁA ÉE ÍI ÓO ÚU ÝY",
    g = "ìi òo ùu ÀA ÈE ÌI ÒO ÙU",
    c = "âa êe îi ôo ûu ÂA ÊE ÎI ÔO ÛU",
    t = "ãa õo ÃA ÕO ÑN",
    u = "ëe ïi ÿy ÄA ËE ÏI ÖO ÜU",
    o = "åa ÅA",
    z = "ÇC",
} do
    for pair in string.gmatch(pairs_, "%S+") do
        MARKS[string.sub(pair, 1, -2)] = { string.sub(pair, -1), mark }
    end
end
MARKS["¿"], MARKS["¡"] = { "", "" }, { "", "" }
-- x and y of each block from the middle of the accent, in its own steps
local BLOCKS: { [string]: { { number } } } = {
    a = { { -0.5, 0.5 }, { 0.5, -0.5 } },
    g = { { -0.5, -0.5 }, { 0.5, 0.5 } },
    c = { { -1, 0.5 }, { 0, -0.5 }, { 1, 0.5 } },
    t = { { -1.3, 0.3 }, { -0.5, -0.4 }, { 0.4, 0.2 }, { 1.2, -0.4 } },
    u = { { -1, 0 }, { 1, 0 } },
    o = { { 0, 0 } },
    z = { { 0, 0 } },
}
local function plain(s: string): string
    if not string.find(s, "[\128-\255]") then
        return s
    end
    return (string.gsub(s, "[\194-\244][\128-\191]*", function(ch)
        local m = MARKS[ch]
        return if m ~= nil then m[1] else nil
    end))
end
Screen.plain = plain
local function letters(s: string): number
    local n = ulen(s)
    local _, spaces = string.gsub(s, " ", "")
    if string.find(s, "[\128-\255]") then
        for ch in string.gmatch(s, "[\194-\244][\128-\191]*") do
            local m = MARKS[ch]
            if m ~= nil and m[2] ~= "" then
                n += #BLOCKS[m[2]]
            end
        end
    end
    return n - spaces
end
-- at most n letters (spaces free), with "..." when cut
local function short(s: string, n: number): string
    if letters(s) <= n then
        return s
    end
    local out, left = {}, math.max(1, n - 3)
    for ch in string.gmatch(s, CHAR) do
        if ch ~= " " then
            if left <= 0 then
                break
            end
            left -= letters(ch)
        end
        table.insert(out, ch)
    end
    return string.gsub(table.concat(out), "%s+$", "") .. "..."
end
Screen.short = short

local function width(s: string, size: number, face: any): number
    return Draw.measure(plain(s), size, face)
end
local function wrap(s: string, size: number, max_w: number): { string }
    local lines, line, lw = {}, "", 0
    local space = width("n n", size) - width("nn", size)
    for word in string.gmatch(s, "%S+") do
        local ww = width(word, size)
        while ww > max_w do -- a word wider than the line (a link): cut where it ends
            if line ~= "" then
                table.insert(lines, line)
                line, lw = "", 0
            end
            local cut = math.max(1, math.floor(ulen(word) * max_w / ww) - 1)
            local at = uat(word, cut + 1) or (#word + 1)
            table.insert(lines, string.sub(word, 1, at - 1))
            word = string.sub(word, at)
            ww = width(word, size)
        end
        if line ~= "" and lw + space + ww > max_w then
            table.insert(lines, line)
            line, lw = word, ww
        elseif line == "" then
            line, lw = word, ww
        else
            line ..= " " .. word
            lw += space + ww
        end
    end
    if line ~= "" then
        table.insert(lines, line)
    end
    return lines
end
Screen.wrap = wrap
-- the end of a typed line that fits
local function tail(s: string, size: number, max_w: number): string
    if width(s, size) <= max_w then
        return s
    end
    local n = ulen(s)
    local from = math.max(1, n - math.floor(n * max_w / width(s, size)) + 1)
    while from < n do
        local t = string.sub(s, uat(s, from) or 1)
        if width(t, size) <= max_w then
            return t
        end
        from += 1
    end
    return string.sub(s, uat(s, n) or 1)
end

-- ---------------------------------------------------------- the page, laid out once per change

type Op = { any }
type Band = { y0: number, y1: number, ops: { Op }, cost: number, sig: string, cursor: boolean }
local function it_is_contact(it: any): boolean
    return it.k == "c" or it.k == "C"
end

local function layout(v: any, top_row: number): ({ Band }, number)
    local bands: { Band } = {}
    local ops: { Op } = {}
    local left = Screen.BUDGET
    -- what is drawn from here on is the band from y0 to y1 (band_end sets them when they are not known yet)
    local function band(y0: number, y1: number)
        ops = { { "r", 0, y0, W, y1 - y0, C.wall } }
        left = Screen.BUDGET - 1
        table.insert(bands, { y0 = y0, y1 = y1, ops = ops, cost = 0, sig = "", cursor = false })
    end
    local function band_done()
        local b = bands[#bands]
        b.cost = Screen.BUDGET - left
        local parts = { tostring(b.y0), tostring(b.y1) }
        for _, o in ops do
            if o[1] == "c" then
                b.cursor = true
            end
            for i = 1, 9 do
                local f = o[i]
                table.insert(parts, if type(f) == "table" then table.concat(f, ",") else tostring(f))
            end
        end
        b.sig = table.concat(parts, "|")
    end
    local function rect(x, y, w, h, c)
        table.insert(ops, { "r", x, y, w, h, c })
        left -= 1
    end
    local function round(x, y, w, h, r, c)
        table.insert(ops, { "o", x, y, w, h, r, c })
        left -= 7
    end
    local function text(s, x, y, size, c, face, align, blink)
        -- y was measured for the kit's line box; the capitals' top is what both fonts share
        local yc = y + size * 0.21
        table.insert(ops, { "t", plain(s), x, yc, size, c, face, align, blink })
        left -= letters(s)
        if not string.find(s, "[\195][\128-\191]") then
            return
        end
        local x0 = if align == "center" then x - width(s, size, face) / 2 elseif align == "right" then x - width(s, size, face) else x
        local cap = Draw.cap_height(size, face)
        local before = ""
        for ch in string.gmatch(s, CHAR) do
            local m = MARKS[ch]
            if m ~= nil and m[2] ~= "" then
                local a = width(before, size, face)
                local mid = x0 + a + width(m[1], size, face) / 2
                local big = string.match(m[1], "%u") ~= nil
                local step = size * 0.085
                local my = if m[2] == "z" then yc + cap * 1.12 elseif big then yc - cap * 0.17 elseif m[1] == "i" then yc + cap * 0.05 else yc + cap * 0.08
                for _, b in BLOCKS[m[2]] do
                    table.insert(ops, { "r", mid + b[1] * step - step * 0.65, my + b[2] * step - step * 0.6, step * 1.3, step * 1.2, c })
                end
            end
            before ..= ch
        end
    end
    local function field(x, y, w, typed, hint)
        round(x, y, w, 62, 24, C.field)
        local s = if typed ~= "" then tail(short(typed, 400), 27, w - 60) else short(hint, 24)
        text(s, x + 22, y + 15, 27, if typed ~= "" then C.white else C.muted)
        local cx = if typed ~= "" then x + 24 + width(s, 27) else x + 20
        table.insert(ops, { "c", cx, y + 14, 2, 34, C.white })
        left -= 1
    end

    -- the title bar
    local sub = v.sub or ""
    local hh = if sub ~= "" then 132 else 104
    band(0, hh)
    rect(0, 0, W, hh, C.head)
    rect(0, hh - 3, W, 3, C.line)
    local role = if v.role ~= nil and v.role ~= "" then short(v.role, 12) else ""
    if v.clock ~= "" then
        text(v.clock, W - PAD, 48, 22, C.muted, nil, "right")
    end
    local room = W - PAD * 2 - (if v.clock ~= "" then width(v.clock, 22) + 16 else 0)
    local title = short(v.title, 26)
    while #title > 4 and width(title, 36, "bold") > room do
        title = short(title, letters(title) - 1 - (if string.sub(title, -3) == "..." then 0 else 2))
    end
    text(title, PAD, 38, 36, C.white, "bold")
    if sub ~= "" then
        local s = short(sub, if role ~= "" then 26 else 34)
        text(s, PAD, 84, 22, C.muted)
        if role ~= "" then
            text(role .. (if v.mgr then " M" else ""), W - PAD, 84, 22, C.good, "bold", "right")
        end
    end
    band_done()

    -- the bottom: a message from ViceNet, or the keys
    local bottom = H - 34
    local foot: { string }, foot_size, foot_step, foot_color = {}, 19, 25, C.muted
    if v.status ~= "" then
        foot, foot_size, foot_step, foot_color = wrap(short(v.status, 90), 22, W - PAD * 2), 22, 28, C.warn
    elseif v.hint ~= "" then
        foot = wrap(short(v.hint, 90), 19, W - PAD * 2)
    end
    bottom -= #foot * foot_step
    local foot_y = bottom
    if #foot > 0 then
        bottom -= 10
    end
    local function footer()
        for i, l in foot do
            text(l, W / 2, foot_y + (i - 1) * foot_step, foot_size, foot_color, nil, "center")
        end
    end
    local y0 = hh + 12

    if v.thread then
        local typed, hint, top = "", "Text message", nil
        local msgs, at = {}, {}
        for _, it in v.items do
            if it.k == "i" then
                typed, hint = it.a, it.b
            elseif it.k == "@" or it.k == "@!" then
                table.insert(at, it)
            elseif it.k == "n" then
                top = it.a
            else
                table.insert(msgs, it)
            end
        end
        local fy = bottom - 62
        local y = fy - 12
        band(y, H)
        field(PAD - 8, fy, W - PAD * 2 + 16, typed, hint)
        footer()
        band_done()
        local y_top = y0
        if top ~= nil then
            y0 += 30
        end
        if #at > 0 then
            -- who an @ can name: a window of five round the chosen one
            local sel = 1
            for i, it in at do
                if it.k == "@!" then
                    sel = i
                end
            end
            local n = math.min(5, #at)
            local first = math.clamp(sel - 2, 1, #at - n + 1)
            local y_end = y
            y -= n * 46 + 8
            band(y - 12, y_end)
            round(PAD, y, W - PAD * 2, n * 46 + 8, 20, C.head)
            for i = 0, n - 1 do
                local it = at[first + i]
                if it.k == "@!" then
                    round(PAD + 6, y + 4 + i * 46, W - PAD * 2 - 12, 46, 16, C.sel)
                end
                text("@" .. short(it.a, 20), PAD + 24, y + 13 + i * 46, 25, C.white)
            end
            y -= 12
            band_done()
        end
        local size, lh, max_w = 25, 32, 440
        for i = #msgs, 1, -1 do -- newest at the bottom
            local m = msgs[i]
            if m.k == "t" then
                if y - 48 < y0 then
                    break
                end
                band(y - 56, y)
                y -= 48
                round(PAD, y, 74, 44, 20, C.theirs)
                text("...", PAD + 24, y + 4, 28, C.white, "bold")
                y -= 8
                band_done()
            elseif m.k == "e" then
                local ls = wrap(short(m.a, 300), 21, W - 100)
                if y - #ls * 27 < y0 then
                    break
                end
                band(y - #ls * 27 - 12, y)
                y -= #ls * 27
                for k, l in ls do
                    text(l, W / 2, y + (k - 1) * 27, 21, C.muted, nil, "center")
                end
                y -= 12
                band_done()
            else
                local mine = m.k == "m>"
                local act = short(m.c, 40)
                local rows = {}
                for _, l in wrap(m.a, size, max_w) do
                    table.insert(rows, { l, C.white })
                end
                if act ~= "" then
                    for _, l in wrap(act, size, max_w) do
                        table.insert(rows, { l, if mine then C.white else C.good })
                    end
                end
                local sh = if m.b ~= "" then 26 else 0
                if #rows == 0 then
                    continue
                end
                local cut = y - (#rows * lh + 18) - sh < y0
                if cut then -- the oldest one on the screen: its last lines
                    local n = math.floor((y - y0 - 18) / lh)
                    if n < 2 then
                        break
                    end
                    if n < #rows then
                        rows = table.move(rows, #rows - n + 1, #rows, 1, {})
                    end
                    sh = 0
                end
                local bh = #rows * lh + 18
                band(if cut then y - bh else y - bh - sh - 8, y)
                local bw = 0
                for _, r in rows do
                    bw = math.max(bw, width(r[1], size))
                end
                bw += 36
                y -= bh
                local bx = if mine then W - PAD - bw else PAD
                round(bx, y, bw, bh, 20, if mine then C.mine else C.theirs)
                for k, r in rows do
                    text(r[1], bx + 18, y + 8 + (k - 1) * lh, size, r[2])
                end
                if sh > 0 then
                    y -= sh
                    text(m.b, if mine then W - PAD - 6 else PAD + 6, y, 18, C.muted, nil, if mine then "right" else "left")
                end
                band_done()
                if cut then
                    break
                end
                y -= 8
            end
        end
        -- what is left above the messages
        y = bands[#bands].y0
        band(hh, math.max(hh, y))
        if top ~= nil then
            text(short(top, 24), W / 2, y_top, 20, C.muted, nil, "center")
        end
        band_done()
        return bands, 1
    end

    band(bottom, H)
    footer()
    band_done()
    -- a list: contacts, rows, buttons, notes, a field
    local items = v.items
    local tall = { c = 140, C = 140, r = 60, R = 60, b = 66, B = 66, f = 78, n = 0 }
    local hs, sel = {}, 0
    for i, it in items do
        if it.k == "C" or it.k == "R" or it.k == "B" then
            sel = i
        end
        hs[i] = if it.k == "n" then #wrap(it.a, 24, W - PAD * 2) * 32 + 12 else (tall :: any)[it.k] or 0
    end
    local function rows_from(first: number): number
        local y, contacts, last = y0, 0, first - 1
        for i = first, #items do
            if y + hs[i] > bottom then
                break
            end
            if it_is_contact(items[i]) then
                contacts += 1
                if contacts > 6 then
                    break
                end
            end
            y += hs[i]
            last = i
        end
        return last
    end
    local first = math.clamp(top_row, 1, math.max(1, #items))
    if sel > 0 then
        if sel < first then
            first = sel
        end
        while first < sel and rows_from(first) < sel do
            first += 1
        end
    end
    while first > 1 and rows_from(first - 1) >= #items do -- the end of the list fills the page
        first -= 1
    end
    local last = rows_from(first)
    local share = 40 -- letters of a contact's line, before it is cut to its width
    local y = y0
    band(hh, y0)
    band_done()
    for i = first, last do
        local it, h = items[i], hs[i]
        band(y, y + h)
        local on = it.k == "C" or it.k == "R" or it.k == "B"
        if on then
            round(10, y, W - 20, h - 6, 20, C.sel)
            rect(10, y + 24, 5, h - 54 + (if it_is_contact(it) then 0 else 12), C.accent)
        end
        if it_is_contact(it) then
            local badge = tonumber(it.c) or 0
            local sum = 0
            for j = 1, #it.a do
                sum += string.byte(it.a, j)
            end
            table.insert(ops, { "s", PAD + 2, y + 32, 70, 70, FACES[sum % #FACES + 1] })
            left -= 1
            text(string.upper(string.sub(string.gsub(it.a, "[^%w]", ""), 1, 1)), PAD + 37, y + 45, 36, C.white, "bold", "center")
            local x, room2 = PAD + 90, W - PAD * 2 - 96
            if badge > 0 then
                local s = if badge > 99 then "99" else tostring(badge)
                local bw = math.max(38, width(s, 21, "bold") + 22)
                round(W - PAD - bw, y + 48, bw, 38, 19, C.accent)
                text(s, W - PAD - bw / 2, y + 55, 21, C.white, "bold", "center")
                room2 -= bw + 10
            end
            local rl = if it.role ~= "" then short(it.role, 11) .. (if it.mgr then " M" else "") else ""
            local rw = if rl ~= "" then width(rl, 20, "bold") + 12 else 0
            local nm = short(it.a, 24)
            while letters(nm) > 5 and width(nm, 29, "bold") > room2 - rw do
                nm = short(it.a, letters(nm) - 1)
            end
            text(nm, x, y + 33, 29, C.white, "bold")
            if rl ~= "" then
                text(rl, x + width(nm, 29, "bold") + 12, y + 40, 20, C.good, "bold")
            end
            local line = short(it.b, share)
            while letters(line) > 5 and width(line, 24) > room2 do
                line = short(it.b, letters(line) - 1)
            end
            text(line, x, y + 72, 24, if it.b == "typing..." then C.good elseif badge > 0 then C.white else C.muted)
        elseif it.k == "R" or it.k == "r" then
            text(short(it.a, 30), PAD + 6, y + 12, 27, C.white)
            if it.b ~= "" then
                text(short(it.b, 12), W - PAD - 6, y + 12, 27, C.accent, nil, "right")
            end
        elseif it.k == "B" or it.k == "b" then
            text(it.a, W / 2, y + 14, 28, C.good, "bold", "center")
        elseif it.k == "n" then
            for k, l in wrap(it.a, 24, W - PAD * 2) do
                text(l, PAD, y + 4 + (k - 1) * 32, 24, if it.b == "good" then C.good elseif it.b == "warn" then C.warn else C.muted)
            end
        elseif it.k == "f" then
            field(PAD - 8, y + 4, W - PAD * 2 + 16, it.a, it.b)
        end
        y += h
        band_done()
    end
    band(y, math.max(y, bottom))
    band_done()
    return bands, first
end
Screen.layout = layout

local function paint(ops: { Op }, blink: boolean)
    for _, o in ops do
        local k = o[1]
        if k == "t" then
            Draw.text(o[2], o[3], o[4], { size = o[5], color = o[6], face = o[7], align = o[8], capline = true } :: any)
        elseif k == "r" then
            Draw.rect(o[2], o[3], o[4], o[5], o[6])
        elseif k == "o" then
            Draw.round_rect(o[2], o[3], o[4], o[5], o[6], o[7])
        elseif k == "s" then
            Draw.shape("circle", o[2], o[3], o[4], o[5], o[6])
        elseif k == "c" and blink then
            Draw.rect(o[2], o[3], o[4], o[5], o[6])
        end
    end
end
Screen.paint = paint

-- ---------------------------------------------------------- the display

function Screen.new(log: (string) -> ()): any
    local self: any = {}
    local rt, on, was, fails, on_at, frames, put_at = -1, nil :: string?, -1, 0, 0.0, 0, -100
    local clock, said = 0.0, {} :: { [string]: boolean }
    local shown: any, top_row = nil, 1
    -- the page's bands from the top; todo: how many more frames each is drawn in (a frame can be lost)
    local bands, todo, seen = {} :: { Band }, {} :: { number }, {} :: { number }
    local blink, again = false, 1
    local back: number? = nil
    local my_frame = -2

    local function once(key: string, msg: string)
        if not said[key] then
            said[key] = true
            log(msg)
        end
    end
    local function exists(h: any): boolean
        if not valid(h) then
            return false
        end
        local ok, r = call("ENTITY::DOES_ENTITY_EXIST", "h->b", h)
        return ok and r == true
    end
    local function handset(): string?
        local ok, ped = call("PLAYER::PLAYER_PED_ID", "->h")
        if not ok or not valid(ped) then
            return nil
        end
        local okm, model = call("MOBILE::_GET_MOBILE_PHONE_MODEL_FOR_PED", "h->u32", ped)
        for _, name in { "ENTITY::_GET_ENTITY_ATTACHED_TO_PED_RIGHT_HAND", "ENTITY::_GET_ENTITY_ATTACHED_TO_PED_LEFT_HAND" } do
            local ok1, e = call(name, "h->h", ped)
            if ok1 and valid(e) then
                local ok2, m = call("ENTITY::GET_ENTITY_MODEL", "h->u32", e)
                if ok2 and okm and type(m) == "number" and m ~= 0 and m == model then
                    return e
                end
            end
        end
        return nil
    end
    local function display_of(e: any): number?
        local ok, id = call("HUD::_GET_ENTITY_RENDER_TARGET_ID", "h,i32->i32", e, 0)
        return if ok and type(id) == "number" then id else nil
    end
    local function put(e: any, id: number)
        call("GRAPHICS::_UPDATE_RENDER_TARGET_ON_ENTITY", "h,i32,i32->i32", e, 0, id)
    end

    -- a new page: a band that is on the display already, at the same place, stays as it is
    local function take(page: { Band })
        local clean: { [string]: number } = {}
        for i, b in bands do
            clean[b.sig] = todo[i]
        end
        table.sort(page, function(a, b)
            return a.y0 < b.y0
        end)
        local todo2, seen2 = {}, {}
        for i, b in page do
            todo2[i] = clean[b.sig] or 3
            seen2[i] = if clean[b.sig] ~= nil and clean[b.sig] < 3 then 1 else 0
        end
        bands, todo, seen, again = page, todo2, seen2, 1
    end
    -- Draws what this frame has sprites for: first the bands that are not on the display at all, then the ones still to
    -- be drawn again, then one band now and then, should one have been lost.
    local function draw_bands()
        local b2 = clock % 1 < 0.5
        if b2 ~= blink then
            blink = b2
            for i, b in bands do
                if b.cursor then
                    todo[i] = math.max(todo[i], 2)
                end
            end
        end
        if Draw.state.skipped then
            return -- a second tick in the same game frame draws nothing
        end
        local spent = 0
        local function draw(i: number): boolean
            local b = bands[i]
            if spent > 0 and spent + b.cost > Screen.BUDGET then
                return false
            end
            spent += b.cost
            paint(b.ops, blink)
            todo[i] = math.max(0, todo[i] - 1)
            seen[i] = 1
            return true
        end
        local drawn: { [number]: boolean } = {}
        for pass = 1, 2 do
            for i = 1, #bands do
                if todo[i] > 0 and not drawn[i] and (pass == 2 or seen[i] == 0) then
                    if not draw(i) then
                        return
                    end
                    drawn[i] = true
                end
            end
        end
        if spent == 0 and frames % 10 == 0 and #bands > 0 then
            again = again % #bands + 1
            draw(again)
        end
    end
    local function all_seen(): boolean
        for i = 1, #bands do
            if seen[i] == 0 then
                return false
            end
        end
        return #bands > 0
    end

    -- gives the phone its own display back
    function self.close()
        if on ~= nil and was > 0 and exists(on) then
            put(on, was)
        end
        if rt >= 0 then
            call("GRAPHICS::_DEALLOCATE_RENDER_TARGET", "i32->", rt)
        end
        rt, on, was, frames = -1, nil, -1, 0
        shown, top_row = nil, 1
        bands, todo, seen, again = {}, {}, {}, 1
    end

    -- The page v on the phone's display this tick; false: not possible, the panel is for the caller to draw.
    function self.tick(dt: number, v: any): boolean
        clock += dt
        if fails >= 3 then
            return false
        end
        local e = handset()
        if e == nil then
            if on ~= nil then
                self.close()
            end
            once("nophone", "the phone in the hand was not found: ViceNet's panel instead")
            return false
        end
        if rt < 0 then
            local ok, id = call("GRAPHICS::_ALLOCATE_RENDER_TARGET", "i32,i32,i32,b->i32", RT_W, RT_H, 28, false)
            if not ok or type(id) ~= "number" or id < 0 then
                fails += 1
                log("no render target for the phone's display (" .. tostring(id) .. "): ViceNet's panel instead")
                return false
            end
            rt = id
        end
        -- Put on the phone once the whole page is drawn into it (it is not ready at once), and once more three later. All scripts get the same render target id, and once the phone
        -- folder had the display the game no longer reads back our id for it although our page is on it (2026-12-19):
        -- so what it reads back is only logged, never a reason to leave.
        if on ~= nil and on ~= e then -- another handset: it gets the page at once
            on = nil
            put_at = -100
        end
        frames += 1
        if on ~= nil and frames == put_at + 3 then
            put(e, rt)
        end
        if on == nil and frames > 3 and (all_seen() or frames > 30) then
            local id = display_of(e)
            was = if id ~= nil and id ~= rt then id else -1
            put(e, rt)
            on, on_at, put_at = e, clock, frames
            once("on", string.format("on the phone's own display (render target %d, it had %s)", rt, tostring(id)))
        elseif on ~= nil and clock - on_at > 1 then
            once("reads", "the phone's display reads " .. tostring(display_of(e)))
        end

        for _, h in BLOCK do
            call("PAD::DISABLE_CONTROL_ACTION", "i32,u32,b->", 0, h, false)
        end
        -- the UI kit of this script (ViceNet's settings page) begins the frame before us: a second begin in the same
        -- game frame would draw nothing
        local st = Draw.state
        if st.frame == my_frame or st.frame == -1 then
            Draw.begin_frame(dt)
        end
        my_frame = st.frame
        if Draw.backend() ~= "game" then -- no sprites to draw with
            fails = 3
            once("backend", "the game's sprites can't be drawn: ViceNet's panel instead")
            self.close()
            return false
        end
        Draw.set_screen(RT_W, RT_H)
        local okd = true
        if v ~= shown then
            local title = if shown ~= nil then shown.title else nil
            local okl, o, first = pcall(layout, v, if title == v.title then top_row else 1)
            if okl then
                shown, top_row = v, first :: any
                take(o :: any)
            else
                okd = false
                once("layout", "a page could not be laid out: " .. tostring(o))
            end
        end
        if okd then
            if back == nil then
                local ok, id = call("HUD::GET_DEFAULT_SCRIPT_RENDERTARGET_RENDER_ID", "->i32")
                back = if ok and type(id) == "number" then id else 0
            end
            call("HUD::SET_TEXT_RENDER_ID", "i32->", rt)
            local ok, err = pcall(draw_bands)
            call("HUD::SET_TEXT_RENDER_ID", "i32->", back)
            if not ok then
                okd = false
                once("paint", "drawing failed: " .. tostring(err))
            end
        end
        local sw, sh = vise.ui.viewport_size()
        Draw.set_screen(tonumber(sw) or 1920, tonumber(sh) or 1080)
        Draw.end_frame()
        if not okd then
            fails = 3
            self.close()
            return false
        end
        return true
    end
    return self
end

return Screen
