-- Pure matching rules: no directory walks or network requests on page turns.
local Exclusions = {}

function Exclusions.normalize_path(path)
    if type(path) ~= "string" or path:sub(1, 1) ~= "/" then return nil end
    local parts = {}
    for part in path:gmatch("[^/]+") do
        if part == ".." then
            if #parts == 0 then return nil end
            table.remove(parts)
        elseif part ~= "." then
            parts[#parts + 1] = part
        end
    end
    return "/" .. table.concat(parts, "/")
end

function Exclusions.parent(path)
    local normalized = Exclusions.normalize_path(path)
    if not normalized or normalized == "/" then return nil end
    local parent = normalized:match("^(.*)/[^/]+$")
    return parent == "" and "/" or parent
end

function Exclusions.folder_match(path, folder)
    path, folder = Exclusions.normalize_path(path), Exclusions.normalize_path(folder)
    if not path or not folder then return false end
    return folder == "/" or path == folder or path:sub(1, #folder + 1) == folder .. "/"
end

local function title_key(title)
    return type(title) == "string" and title:gsub("^%s+", ""):gsub("%s+$", ""):gsub("%s+", " ") or ""
end

local function catalog_id(value)
    local number = tonumber(value)
    if number and number > 0 and number < math.huge and number == math.floor(number) then
        return string.format("%.0f", number)
    end
end

function Exclusions.work_rule(ctx, path)
    if type(ctx) ~= "table" then return nil end
    local title = title_key(ctx.title)
    if title == "" then return nil end
    local ids = ctx.identifiers or {}
    return {
        title = title,
        media_type = ctx.media_type or "manga",
        identifiers = { anilist_id = catalog_id(ids.anilist_id), mal_id = catalog_id(ids.mal_id) },
        document_path = Exclusions.normalize_path(path),
    }
end

function Exclusions.work_match(rule, ctx, path)
    if type(rule) ~= "table" then return false end
    local normalized = Exclusions.normalize_path(path)
    if normalized and normalized == rule.document_path then return true end
    if type(ctx) ~= "table" or (ctx.media_type or "manga") ~= rule.media_type then return false end
    local left, right = rule.identifiers or {}, ctx.identifiers or {}
    local matched, has_ids = false, false
    for _, key in ipairs({ "anilist_id", "mal_id" }) do
        local a, b = catalog_id(left[key]), catalog_id(right[key])
        has_ids = has_ids or a ~= nil or b ~= nil
        if a and b then
            if a ~= b then return false end
            matched = true
        end
    end
    if matched then return true end
    -- Never let title similarity override conflicting or incomparable IDs.
    return not has_ids and title_key(ctx.title) ~= "" and title_key(ctx.title) == rule.title
end

function Exclusions.match(rules, path, ctx)
    rules = type(rules) == "table" and rules or {}
    for _, folder in ipairs(rules.folders or {}) do
        if Exclusions.folder_match(path, folder) then return "folder", folder end
    end
    for _, work in ipairs(rules.works or {}) do
        if Exclusions.work_match(work, ctx, path) then return "work", work.title end
    end
end

return Exclusions
