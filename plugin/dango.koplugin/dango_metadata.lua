local M = {}

local IMAGE_EXTENSIONS = {
    jpg = true,
    jpeg = true,
    png = true,
    webp = true,
    gif = true,
    bmp = true,
    avif = true,
    jxl = true,
    tif = true,
    tiff = true,
}

local VALID_MEDIA_TYPES = {
    manga = true,
    manhwa = true,
    manhua = true,
    novel = true,
    oneshot = true,
}

local function trim(s)
    if type(s) ~= "string" then
        return ""
    end
    return (s:gsub("^%s+", ""):gsub("%s+$", ""))
end

local function unescape_xml(s)
    if type(s) ~= "string" or s == "" then
        return ""
    end
    return (s
        :gsub("&amp;", "&")
        :gsub("&lt;", "<")
        :gsub("&gt;", ">")
        :gsub("&quot;", '"')
        :gsub("&apos;", "'")
        :gsub("&#(%d+);", function(n)
            local code = tonumber(n)
            if code and code >= 32 and code <= 126 then
                return string.char(code)
            end
            return ""
        end))
end

local function xml_tag_exact(xml, tag)
    local escaped = tag:gsub("([%^%$%(%)%%%.%[%]%*%+%-%?])", "%%%1")
    local close_pat = "</" .. escaped .. "%s*>"
    local search_pos = 1
    while true do
        local start_idx, name_end = xml:find("<" .. escaped, search_pos)
        if not start_idx then
            return nil
        end
        local next_char = xml:sub(name_end + 1, name_end + 1)
        if next_char == "" or next_char:match("[%s>/]") then
            local gt = xml:find(">", name_end + 1)
            if not gt then
                return nil
            end
            local open_inside = xml:sub(name_end + 1, gt - 1)
            if open_inside:sub(-1) == "/" then
                -- Skip self-closing empty tags like <Series/> or <Series />.
                search_pos = gt + 1
            else
                local close_start, close_end = xml:find(close_pat, gt + 1)
                if not close_start then
                    return nil
                end
                return xml:sub(gt + 1, close_start - 1)
            end
        else
            search_pos = name_end + 1
        end
    end
end

local function xml_tag(xml, tag)
    if type(xml) ~= "string" then
        return nil
    end
    local val = xml_tag_exact(xml, tag)
    if not val then
        val = xml_tag_exact(xml, tag:lower())
    end
    if not val then
        return nil
    end
    val = trim(unescape_xml(val))
    if val == "" then
        return nil
    end
    return val
end

local function parse_int(val)
    if type(val) == "number" then
        if val >= 0 and math.floor(val) == val then
            return val
        end
        return nil
    end
    if type(val) == "string" then
        local n = tonumber(trim(val))
        if n and n >= 0 and math.floor(n) == n then
            return n
        end
    end
    return nil
end

function M.normalize_media_type(raw)
    local t = trim(raw):lower()
    t = t:gsub("[%s%-]+", "_")
    if t == "light_novel" or t == "web_novel" or t == "webnovel" or t == "novela" or t == "novela_ligera" then
        return "novel"
    end
    if VALID_MEDIA_TYPES[t] then
        return t
    end
    return "manga"
end

function M.parse_chapter_number(label)
    if type(label) == "number" then
        return parse_int(label)
    end
    if type(label) ~= "string" then
        return nil
    end
    local s = trim(label)
    if s == "" then
        return nil
    end
    -- Normalize the accented uppercase character that ASCII case folding misses.
    local lower = s:lower():gsub("Í", "í")
    -- A fractional bonus chapter must not become an integer chapter.
    if lower:match("chapters?[%s%.#:_-]*%d+%.%d+")
        or lower:match("capítulos?[%s%.#:_-]*%d+%.%d+")
        or lower:match("capitulos?[%s%.#:_-]*%d+%.%d+")
        or lower:match("cap[%s%.#:_-]*%d+%.%d+")
        or lower:match("%f[%w]ch[%s%.#:_-]*%d+%.%d+")
        or lower:match("%f[%w]c%d+%.%d+")
        or lower:match("^#?%d+%.%d+$") then
        return nil
    end
    local explicit = lower:match("chapters?[%s%.#:_-]*(%d+)")
        or lower:match("capítulos?[%s%.#:_-]*(%d+)")
        or lower:match("capitulos?[%s%.#:_-]*(%d+)")
        or lower:match("cap[%s%.#:_-]*(%d+)")
        or lower:match("%f[%w]ch[%s%.#:_-]*(%d+)")
        or lower:match("%f[%w]c(%d+)")
        or lower:match("^#?(%d+)$")
    if explicit then
        return tonumber(explicit)
    end
    if not lower:match("^vol") and not lower:match("^v%d+$") then
        local trailing = lower:match("(%d+)%s*$")
        if trailing then
            return tonumber(trailing)
        end
    end
    return nil
end

function M.extract_ids_from_text(text, ids)
    if type(text) ~= "string" or text == "" then
        return ids
    end
    ids = ids or {}
    local lower = text:lower()

    if not ids.anilist_id then
        local al = lower:match("anilist%.co/manga/(%d+)")
            or lower:match("%f[%w_]anilist_id%s*[:=]%s*(%d+)")
            or lower:match("%f[%w_]al_id%s*[:=]%s*(%d+)")
            or lower:match("%f[%w_]anilist%s*[:=%-]%s*(%d+)")
            or lower:match("%[al%s*=%s*(%d+)%]")
            or lower:match("%[al%-(%d+)%]")
        local al_num = al and tonumber(al)
        if al_num and al_num > 0 then
            ids.anilist_id = al_num
        end
    end

    if not ids.mal_id then
        local mal = lower:match("myanimelist%.net/manga/(%d+)")
            or lower:match("%f[%w_]mal_id%s*[:=]%s*(%d+)")
            or lower:match("%f[%w_]myanimelist%s*[:=%-]%s*(%d+)")
            or lower:match("%[mal%s*=%s*(%d+)%]")
            or lower:match("%[mal_id%s*=%s*(%d+)%]")
            or lower:match("%f[%w_]mal%s*[:=%-]%s*(%d+)")
            or lower:match("%[mal%-(%d+)%]")
        local mal_num = mal and tonumber(mal)
        if mal_num and mal_num > 0 then
            ids.mal_id = mal_num
        end
    end

    return ids
end

function M.clean_filename_title(filename)
    local name = filename:gsub("%.[^%.]+$", "")
    name = name:gsub("%b[]", " ")
    name = name:gsub("%s+", " ")
    return trim(name)
end

-- Volume subtitles are not part of the series identity sent to Dango.
function M.split_volume_title(title)
    if type(title) ~= "string" then
        return nil, nil
    end
    local lower = title:lower()
    for _, pattern in ipairs({
        "volumen?[%s%.#:_%-]*(%d+)",
        "vol[%s%.#:_%-]*(%d+)",
        "tomo[%s%.#:_%-]*(%d+)",
    }) do
        local start_pos, end_pos = lower:find(pattern)
        if start_pos then
            local volume = tonumber(lower:sub(start_pos, end_pos):match("%d+"))
            if volume and volume > 0 then
                local series = trim(title:sub(1, start_pos - 1):gsub("[%s%-%._:]+$", ""))
                return series ~= "" and series or nil, volume
            end
        end
    end
    return nil, nil
end

local function add_chapter(chapters, seen_chapters, chapter_num, page_1_based, label)
    if not chapter_num or not page_1_based or page_1_based < 1 then
        return
    end
    if seen_chapters[chapter_num] then
        return
    end
    seen_chapters[chapter_num] = true
    table.insert(chapters, {
        chapter = chapter_num,
        page = page_1_based,
        label = label or ("Chapter " .. tostring(chapter_num)),
    })
end

local function finalize_chapters(chapters)
    table.sort(chapters, function(a, b)
        if a.page ~= b.page then
            return a.page < b.page
        end
        return a.chapter < b.chapter
    end)
    local deduped = {}
    local last_page = -1
    for _, ch in ipairs(chapters) do
        if ch.page > last_page then
            table.insert(deduped, ch)
            last_page = ch.page
        end
    end
    return deduped
end

function M.chapters_from_toc(toc)
    if type(toc) ~= "table" or #toc == 0 then
        return {}
    end
    local chapters = {}
    local seen = {}
    for _, node in ipairs(toc) do
        if type(node) == "table" and type(node.page) == "number" and node.page >= 1 then
            local title = node.title or node.text or ""
            local ch_num = M.parse_chapter_number(title)
            if ch_num then
                add_chapter(chapters, seen, ch_num, node.page, title)
            end
        end
    end
    return finalize_chapters(chapters)
end

function M.parse_comicinfo_xml(xml)
    if type(xml) ~= "string" or xml == "" then
        return nil
    end

    local info = {
        title = xml_tag(xml, "Series") or xml_tag(xml, "Title"),
        volume = parse_int(xml_tag(xml, "Volume")),
        media_type = "manga",
        identifiers = {},
        chapters = {},
    }

    local tags_text = table.concat({
        xml_tag(xml, "Genre") or "",
        xml_tag(xml, "Tags") or "",
        xml_tag(xml, "Format") or "",
        xml_tag(xml, "Notes") or "",
    }, " "):lower()

    for _, candidate in ipairs({ "manhwa", "manhua", "novel", "oneshot" }) do
        if tags_text:find(candidate, 1, true) then
            info.media_type = candidate
            break
        end
    end

    M.extract_ids_from_text(xml_tag(xml, "Web") or "", info.identifiers)
    M.extract_ids_from_text(xml_tag(xml, "Notes") or "", info.identifiers)
    M.extract_ids_from_text(xml_tag(xml, "Tags") or "", info.identifiers)
    M.extract_ids_from_text(xml_tag(xml, "Summary") or "", info.identifiers)

    local pages_block = xml:match("<Pages[^>]*>(.-)</Pages>")
    if pages_block then
        local seen = {}
        for attrs in pages_block:gmatch("<Page%s+([^>]-)/?>") do
            local image_idx = attrs:match('Image%s*=%s*"(%d+)"') or attrs:match("Image%s*=%s*'(%d+)'")
            local bookmark = attrs:match('Bookmark%s*=%s*"([^"]*)"') or attrs:match("Bookmark%s*=%s*'([^']*)'")
            if image_idx and bookmark and trim(bookmark) ~= "" then
                local ch_num = M.parse_chapter_number(unescape_xml(bookmark))
                if ch_num then
                    add_chapter(info.chapters, seen, ch_num, tonumber(image_idx) + 1, unescape_xml(bookmark))
                end
            end
        end
    end
    info.chapters = finalize_chapters(info.chapters)

    if #info.chapters == 0 then
        local single_ch = parse_int(xml_tag(xml, "Number"))
        if single_ch then
            info.chapters = {
                { chapter = single_ch, page = 1, label = "Chapter " .. tostring(single_ch) },
            }
        end
    end

    return info
end

function M.parse_opf_xml(xml)
    if type(xml) ~= "string" or xml == "" then
        return nil
    end
    local info = {
        title = xml_tag(xml, "dc:title") or xml_tag(xml, "title"),
        volume = nil,
        media_type = "manga",
        identifiers = {},
    }
    local series = xml:match('<meta[^>]*name=["\']calibre:series["\'][^>]*content=["\']([^"\']+)["\']')
        or xml:match('<meta[^>]*content=["\']([^"\']+)["\'][^>]*name=["\']calibre:series["\']')
        or xml:match('<meta[^>]*property=["\']belongs%-to%-collection["\'][^>]*>([^<]+)</meta>')
    if series and trim(series) ~= "" then
        info.title = trim(unescape_xml(series))
    end
    local series_idx = xml:match('<meta[^>]*name=["\']calibre:series_index["\'][^>]*content=["\']([^"\']+)["\']')
        or xml:match('<meta[^>]*content=["\']([^"\']+)["\'][^>]*name=["\']calibre:series_index["\']')
        or xml:match('<meta[^>]*property=["\']group%-position["\'][^>]*>([^<]+)</meta>')
    if series_idx then
        info.volume = parse_int(series_idx)
    end
    local lower = xml:lower()
    for subject in lower:gmatch("<[%w_]*:?subject[^>]*>(.-)</[%w_]*:?subject>") do
        local normalized = M.normalize_media_type(unescape_xml(subject))
        if normalized ~= "manga" then info.media_type = normalized; break end
    end
    for _, candidate in ipairs({ "manhwa", "manhua", "novel", "oneshot" }) do
        if lower:find("<dc:subject>" .. candidate .. "</dc:subject>", 1, true) then
            info.media_type = candidate
            break
        end
    end
    M.extract_ids_from_text(unescape_xml(xml), info.identifiers)
    return info
end

function M.parse_nfo_xml(xml)
    if type(xml) ~= "string" or xml == "" then
        return nil
    end
    local ids = {}
    local al = parse_int(xml_tag(xml, "anilist_id") or xml_tag(xml, "anilistid") or xml_tag(xml, "al_id"))
    local mal = parse_int(xml_tag(xml, "mal_id") or xml_tag(xml, "malid"))
    if al and al > 0 then
        ids.anilist_id = al
    end
    if mal and mal > 0 then
        ids.mal_id = mal
    end
    M.extract_ids_from_text(xml, ids)

    return {
        title = xml_tag(xml, "series") or xml_tag(xml, "title") or xml_tag(xml, "sorttitle"),
        volume = parse_int(xml_tag(xml, "volume")),
        media_type = M.normalize_media_type(xml_tag(xml, "media_type") or xml_tag(xml, "type") or "manga"),
        identifiers = ids,
    }
end

-- ZIP entry enumeration is not page order. Match the numeric, case-insensitive
-- ordering used by CBZ readers without converting long digit runs to floats.
local function natural_less(a, b)
    local i, j = 1, 1
    while i <= #a and j <= #b do
        local ca, cb = a:sub(i, i):upper(), b:sub(j, j):upper()
        if ca:match("%d") and cb:match("%d") then
            local ra, rb = a:sub(i):match("^%d+"), b:sub(j):match("^%d+")
            local na, nb = ra:gsub("^0+", ""), rb:gsub("^0+", "")
            if #na ~= #nb then return #na < #nb end
            if na ~= nb then return na < nb end
            i, j = i + #ra, j + #rb
        else
            if ca ~= cb then return ca < cb end
            i, j = i + 1, j + 1
        end
    end
    if i <= #a or j <= #b then return i > #a end
    return a < b
end

function M.chapters_from_image_paths(paths)
    if type(paths) ~= "table" or #paths == 0 then
        return {}
    end
    table.sort(paths, natural_less)
    local chapters = {}
    local seen = {}
    local page_num = 0
    for _, rel_path in ipairs(paths) do
        local ext = rel_path:match("%.([^%.]+)$")
        if ext and IMAGE_EXTENSIONS[ext:lower()] then
            page_num = page_num + 1
            local folder = rel_path:match("^(.+)/[^/]+$")
            if folder then
                local leaf = folder:match("([^/]+)$") or folder
                local ch_num = M.parse_chapter_number(leaf)
                if ch_num then
                    add_chapter(chapters, seen, ch_num, page_num, leaf)
                end
            end
        end
    end
    return finalize_chapters(chapters)
end

function M.chapter_for_page(chapters, pageno)
    if type(chapters) ~= "table" or #chapters == 0 or type(pageno) ~= "number" then
        return nil, nil
    end
    local matched, matched_idx
    for i, entry in ipairs(chapters) do
        if entry.page <= pageno then
            matched = entry
            matched_idx = i
        else
            break
        end
    end
    return matched, matched_idx
end

local function read_file_text(path)
    if not path or path == "" then
        return nil
    end
    local f = io.open(path, "rb")
    if not f then
        return nil
    end
    local content = f:read("*a")
    f:close()
    return content
end

local function read_zip_metadata(doc_path)
    local ok, Archiver = pcall(require, "ffi/archiver")
    if not ok or not Archiver or not Archiver.Reader then
        return nil, nil, {}
    end

    local reader = Archiver.Reader:new()
    if not reader:open(doc_path) then
        return nil, nil, {}
    end

    local comicinfo_path, opf_path
    local image_paths = {}
    for entry in reader:iterate() do
        if entry.path and entry.mode == "file" then
            local lower = entry.path:lower()
            if not comicinfo_path and (lower == "comicinfo.xml" or lower:match("/comicinfo%.xml$")) then
                comicinfo_path = entry.path
            elseif not opf_path and lower:match("%.opf$") then
                opf_path = entry.path
            else
                local ext = lower:match("%.([^%.]+)$")
                if ext and IMAGE_EXTENSIONS[ext] then
                    table.insert(image_paths, entry.path)
                end
            end
        end
    end
    local comicinfo_xml, opf_xml
    -- extractToMemory seeks through this reader's cached entry index. A new
    -- reader has no such index, even after open(), so reuse the indexed reader.
    if comicinfo_path then comicinfo_xml = reader:extractToMemory(comicinfo_path) end
    if opf_path then opf_xml = reader:extractToMemory(opf_path) end
    reader:close()

    return comicinfo_xml, opf_xml, image_paths
end

local function merge_sidecar_json(ctx, json_text)
    if type(json_text) ~= "string" or trim(json_text) == "" then
        return
    end
    local ok, json = pcall(require, "json")
    if not ok or not json then
        return
    end
    local parsed_ok, data = pcall(json.decode, json_text)
    if not parsed_ok or type(data) ~= "table" then
        return
    end

    if type(data.title) == "string" and trim(data.title) ~= "" then
        ctx.title = trim(data.title)
    elseif type(data.series) == "string" and trim(data.series) ~= "" then
        ctx.title = trim(data.series)
    end
    if type(data.media_type) == "string" and trim(data.media_type) ~= "" then
        ctx.media_type = M.normalize_media_type(data.media_type)
    end
    local vol = parse_int(data.volume)
    if vol and vol > 0 then
        ctx.volume = vol
    end
    if type(data.identifiers) == "table" then
        local al = parse_int(data.identifiers.anilist_id or data.identifiers.al_id or data.identifiers.anilist)
        local mal = parse_int(data.identifiers.mal_id or data.identifiers.myanimelist or data.identifiers.mal)
        if al and al > 0 then
            ctx.identifiers.anilist_id = al
        end
        if mal and mal > 0 then
            ctx.identifiers.mal_id = mal
        end
    end
    local direct_al = parse_int(data.anilist_id)
    local direct_mal = parse_int(data.mal_id)
    if direct_al and direct_al > 0 then
        ctx.identifiers.anilist_id = direct_al
    end
    if direct_mal and direct_mal > 0 then
        ctx.identifiers.mal_id = direct_mal
    end

    if type(data.chapters) == "table" and #data.chapters > 0 then
        local chapters = {}
        local seen = {}
        for _, row in ipairs(data.chapters) do
            if type(row) == "table" then
                local ch = parse_int(row.chapter)
                local page = parse_int(row.page)
                if not page then
                    local zero_idx = parse_int(row.image)
                    if zero_idx then
                        page = zero_idx + 1
                    end
                end
                if ch and page then
                    add_chapter(chapters, seen, ch, page, row.label or row.title)
                end
            end
        end
        if #chapters > 0 then
            ctx.chapters = finalize_chapters(chapters)
        end
    end
end

function M.resolve_document_context(doc_path, doc_props, doc_toc)
    local filename = (doc_path and doc_path:match("([^/\\]+)$")) or ""
    local stem = doc_path and doc_path:gsub("%.[^%./\\]+$", "") or ""
    local dir = doc_path and doc_path:match("^(.*)[/\\][^/\\]+$") or ""
    local ext = (filename:match("%.([^%.]+)$") or ""):lower()

    local ctx = {
        title = "",
        media_type = "manga",
        volume = nil,
        identifiers = {},
        chapters = {},
        source = "filename",
    }

    if ext == "cbz" or ext == "zip" or ext == "epub" then
        local comicinfo_xml, opf_xml, image_paths = read_zip_metadata(doc_path)
        if comicinfo_xml then
            local parsed = M.parse_comicinfo_xml(comicinfo_xml)
            if parsed then
                ctx.title = parsed.title or ""
                ctx.volume = parsed.volume
                ctx.media_type = parsed.media_type or "manga"
                ctx.identifiers = parsed.identifiers or {}
                ctx.chapters = parsed.chapters or {}
                ctx.source = "ComicInfo.xml"
            end
        end
        if opf_xml then
            local opf = M.parse_opf_xml(opf_xml)
            if opf then
                if ctx.title == "" and opf.title and opf.title ~= "" then
                    ctx.title = opf.title
                end
                if not ctx.volume and opf.volume and opf.volume > 0 then
                    ctx.volume = opf.volume
                end
                if ctx.media_type == "manga" and opf.media_type and opf.media_type ~= "manga" then
                    ctx.media_type = opf.media_type
                end
                if not ctx.identifiers.anilist_id and opf.identifiers.anilist_id then
                    ctx.identifiers.anilist_id = opf.identifiers.anilist_id
                end
                if not ctx.identifiers.mal_id and opf.identifiers.mal_id then
                    ctx.identifiers.mal_id = opf.identifiers.mal_id
                end
                if ctx.source == "filename" then
                    ctx.source = "content.opf"
                end
            end
        end
        if ext ~= "epub" and #ctx.chapters == 0 and #image_paths > 0 then
            ctx.chapters = M.chapters_from_image_paths(image_paths)
            if #ctx.chapters > 0 and ctx.source == "filename" then
                ctx.source = "cbz_folders"
            end
        end
    end

    if #ctx.chapters == 0 and type(doc_toc) == "table" and #doc_toc > 0 then
        ctx.chapters = M.chapters_from_toc(doc_toc)
        if #ctx.chapters > 0 and ctx.source == "filename" then
            ctx.source = "epub_toc"
        end
    end

    if dir ~= "" then
        merge_sidecar_json(ctx, read_file_text(dir .. "/dango.json"))
    end
    if stem ~= "" then
        local nfo = M.parse_nfo_xml(read_file_text(stem .. ".nfo"))
        if nfo then
            if nfo.title and nfo.title ~= "" then
                ctx.title = nfo.title
            end
            if nfo.volume and nfo.volume > 0 then
                ctx.volume = nfo.volume
            end
            if nfo.media_type then
                ctx.media_type = nfo.media_type
            end
            if nfo.identifiers.anilist_id then
                ctx.identifiers.anilist_id = nfo.identifiers.anilist_id
            end
            if nfo.identifiers.mal_id then
                ctx.identifiers.mal_id = nfo.identifiers.mal_id
            end
            if ctx.source == "filename" then
                ctx.source = "nfo"
            end
        end

        local sidecar_json = read_file_text(stem .. ".json")
        if sidecar_json then
            merge_sidecar_json(ctx, sidecar_json)
            if ctx.source == "filename" then
                ctx.source = "sidecar.json"
            end
        end
    end

    if type(doc_props) == "table" then
        if ctx.title == "" then
            ctx.title = trim(doc_props.series or doc_props.display_title or doc_props.title or "")
        end
        if not ctx.volume and doc_props.series_index then
            ctx.volume = parse_int(doc_props.series_index)
        end
        M.extract_ids_from_text(doc_props.description or "", ctx.identifiers)
        M.extract_ids_from_text(doc_props.identifiers or "", ctx.identifiers)
    end

    M.extract_ids_from_text(doc_path or "", ctx.identifiers)
    if ctx.title == "" and filename ~= "" then
        ctx.title = M.clean_filename_title(filename)
    end

    -- EPUBs may identify a volume instead of the series used by trackers.
    local series_title, title_volume = M.split_volume_title(ctx.title)
    if series_title then
        ctx.title = series_title
    end
    if not ctx.volume and title_volume then
        ctx.volume = title_volume
    end
    local filename_title, filename_volume = M.split_volume_title(M.clean_filename_title(filename))
    if not ctx.volume and filename_volume then
        ctx.volume = filename_volume
    end
    if ctx.title == "" and filename_title then
        ctx.title = filename_title
    end

    return ctx
end

return M
