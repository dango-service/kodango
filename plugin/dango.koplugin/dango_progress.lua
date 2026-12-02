-- Page coverage is independent of chapter navigation. Opening the last page or
-- using the TOC does not prove that the intervening pages were displayed.
local M = {}

function M.signature(chapters, page_count)
    local parts = { tostring(page_count) }
    for _, chapter in ipairs(chapters) do
        parts[#parts + 1] = tostring(chapter.chapter) .. "@" .. tostring(chapter.page)
    end
    return table.concat(parts, ";")
end

function M.new(signature, stored)
    if type(stored) == "table" and stored.version == 1
        and stored.signature == signature and type(stored.chapters) == "table" then
        return stored
    end
    return { version = 1, signature = signature, chapters = {} }
end

function M.record(state, chapter, page)
    if type(page) ~= "number" or page < 1 or page ~= math.floor(page) then return end
    local key = tostring(chapter)
    local ranges = state.chapters[key] or {}
    local merged, first, last, inserted = {}, page, page, false
    for _, range in ipairs(ranges) do
        if range[2] < first - 1 then
            merged[#merged + 1] = range
        elseif range[1] > last + 1 then
            if not inserted then merged[#merged + 1] = { first, last }; inserted = true end
            merged[#merged + 1] = range
        else
            first, last = math.min(first, range[1]), math.max(last, range[2])
        end
    end
    if not inserted then merged[#merged + 1] = { first, last } end
    state.chapters[key] = merged
end

function M.complete(state, chapter, first, last)
    if not state or not first or not last or last < first then return false end
    for _, range in ipairs(state.chapters[tostring(chapter)] or {}) do
        if range[1] <= first and range[2] >= last then return true end
    end
    return false
end

return M
