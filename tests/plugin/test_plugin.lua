local root = assert(arg[1], "plugin directory argument required")
package.path = root .. "/?.lua;" .. package.path
local function clone(value)
    if type(value) ~= "table" then return value end
    local out = {}; for key, item in pairs(value) do out[key] = clone(item) end; return out
end
local state
local function check(condition, message) if not condition then error(message or "assertion failed", 2) end end
local count = 0
local function test(name, fn)
    local ok, err = pcall(fn)
    if not ok then error("FAIL " .. name .. ": " .. tostring(err), 0) end
    count = count + 1; print("PASS " .. name)
end

-- KOReader's Archiver can only extract entries indexed by the same reader.
package.preload["ffi/archiver"] = function()
    local Reader = {}
    function Reader:new() return setmetatable({ entries = {} }, { __index = self }) end
    function Reader:open(path) self.path, self.index = path, 0; return state.archives[path] ~= nil end
    function Reader:iterate()
        return function()
            self.index = self.index + 1
            local entry = state.archives[self.path].entries[self.index]
            if entry then self.entries[entry.path] = entry end
            return entry
        end
    end
    function Reader:extractToMemory(path)
        check(self.entries[path], "extract called on an unindexed archive reader")
        return state.archives[self.path].contents[path]
    end
    function Reader:close() self.entries = {}; state.archive_closes = state.archive_closes + 1 end
    return { Reader = Reader }
end
package.preload["datastorage"] = function() return { getSettingsDir = function() return "/test-settings" end } end
package.preload["luasettings"] = function()
    return { open = function()
        local settings = { data = clone(state.disk) }
        function settings:readSetting(key, default) local v = self.data[key]; if v == nil then return default end; return v end
        function settings:saveSetting(key, value) self.data[key] = value end
        function settings:flush()
            if state.fail_queue_flush then error("simulated queue disk failure") end
            if state.silent_fail_queue_flush then return self end
            state.disk = clone(self.data); state.operations[#state.operations + 1] = "queue"
        end
        return settings
    end }
end
package.preload["ui/widget/container/widgetcontainer"] = function() return { extend = function(_, o) return o end } end
package.preload["ui/widget/infomessage"] = function() return { new = function(_, o) return o end } end
package.preload["ui/widget/multiinputdialog"] = function() return { new = function(_, o)
    function o:onShowKeyboard() end
    function o:getFields()
        local out = {}
        for i, f in ipairs(self.fields or {}) do out[i] = f.text end
        return out
    end
    return o
end } end
package.preload["ui/uimanager"] = function() return {
    show = function(_, message) state.messages[#state.messages + 1] = message end,
    close = function(_, widget) state.closed = (state.closed or 0) + 1; state.last_closed = widget end,
    scheduleIn = function(_, delay, fn)
        local task = { delay = delay, run = fn }
        state.tasks[#state.tasks + 1] = task
        return task
    end,
    unschedule = function(_, fn)
        state.unscheduled = (state.unscheduled or 0) + 1
        for i = #state.tasks, 1, -1 do
            if state.tasks[i].run == fn then
                table.remove(state.tasks, i)
            end
        end
    end,
} end
package.preload["ui/network/manager"] = function() return { isConnected = function() return state.online end } end
package.preload["gettext"] = function() return function(value) return value end end
package.preload["logger"] = function() return { info = function() end, warn = function() end } end
package.preload["json"] = function() return {
    encode = function(payload) state.encoded = clone(payload); return "fixture-body" end,
    decode = function(body)
        if type(body) ~= "string" then error("invalid JSON") end
        local trimmed = body:match("^%s*(.-)%s*$")
        if trimmed:sub(1, 1) ~= "{" or trimmed:sub(-1) ~= "}" then error("invalid JSON") end
        local out = {}
        for _, key in ipairs({ "status", "token", "name", "username", "error" }) do
            local value = trimmed:match('"' .. key .. '"%s*:%s*"([^"]*)"')
            if value ~= nil then out[key] = value end
        end
        return out
    end,
} end
package.preload["ltn12"] = function() return { source = { string = function(body) return body end } } end
package.preload["socket"] = function() return { skip = function(n, ...) return select(n + 1, ...) end } end
package.preload["socketutil"] = function() return {
    set_timeout = function() state.timeouts = state.timeouts + 1 end,
    reset_timeout = function() state.resets = state.resets + 1 end,
} end
-- Limit the URL mock to these redirect fixtures; production uses LuaSocket.
package.preload["socket.url"] = function()
    local real_module = os.getenv("DANGO_TEST_SOCKET_URL")
    if real_module and real_module ~= "" then return dofile(real_module) end
    local function parse(url)
        local scheme, authority = url:match("^(%a[%w+.-]*)://([^/]+)")
        if not scheme then return nil end
        local user = authority:match("^(.-)@")
        if user then authority = authority:match("@(.*)$") end
        local host, port = authority:match("^([^:]+):(%d+)$")
        return { scheme = scheme, host = host or authority, port = port, user = user }
    end
    return { parse = parse, absolute = function(base, path)
        if path:match("^%a[%w+.-]*://") then return path end
        if path:sub(1, 2) == "//" then return base:match("^(%a+):") .. ":" .. path end
        if path:sub(1, 1) == "/" then return base:match("^(%a+://[^/]+)") .. path end
        return base:match("^(.*)/") .. "/" .. path
    end }
end
local transport = { request = function(req)
    state.requests[#state.requests + 1] = { url = req.url, method = req.method, headers = clone(req.headers), source = req.source }
    local response = table.remove(state.responses, 1) or { code = 202, body = '{"status":"queued"}' }
    if response.throw then error("simulated transport exception") end
    if response.error then return nil, response.error end
    if response.body then
        local ok, err = req.sink(response.body)
        if not ok then return nil, err end
    end
    return 1, response.code, response.headers or {}, "HTTP fixture"
end }
package.preload["socket.http"] = function() return transport end
package.preload["ssl.https"] = function() return transport end

local Metadata = require("dango_metadata")
local Progress = require("dango_progress")
local Dango = dofile(root .. "/main.lua")
dofile(root .. "/_meta.lua")
local function world(opts)
    opts = opts or {}
    state = { disk = { server_url = "https://dango.test", api_token = "fixture-token", auto_sync = false, queue = {} },
        book = {}, saved_book = {}, requests = {}, responses = {}, operations = {}, tasks = {}, messages = {},
        online = true, archives = {}, archive_closes = 0, timeouts = 0, resets = 0 }
    local document = { file = "/fiction/book.cbz", getPageCount = function() return opts.pages or 6 end }
    local toc = opts.toc or { { title = "Chapter 1", page = 1 }, { title = "Chapter 2", page = 4 } }
    local doc_settings = {
        readSetting = function(_, key, default) local v = state.book[key]; if v == nil then return default end; return v end,
        saveSetting = function(_, key, value) state.book[key] = value end,
        flush = function()
            if state.fail_book_flush then error("simulated book disk failure") end
            state.saved_book = clone(state.book); state.operations[#state.operations + 1] = "book"
        end,
    }
    local function instance()
        local d = setmetatable({ ui = { document = document, doc_settings = doc_settings,
            doc_props = { title = "Fixture manga" }, toc = { toc = toc }, view = { state = { page = 1 } } } }, { __index = Dango })
        d:init(); return d
    end
    return instance(), instance
end
local function archive(path, contents)
    local entries = {}; for name in pairs(contents) do entries[#entries + 1] = { path = name, mode = "file" } end
    table.sort(entries, function(a, b) return a.path < b.path end)
    state.archives[path] = { entries = entries, contents = contents }
end

test("ComicInfo and OPF extracted from the same indexed reader", function()
    world(); archive("/fiction/meta.cbz", {
        ["ComicInfo.xml"] = '<ComicInfo><Series>Canonical manga</Series><Web>https://anilist.co/manga/123</Web><Number>4</Number></ComicInfo>',
        ["content.opf"] = '<package><dc:title>Fallback</dc:title><dc:identifier>mal_id:456</dc:identifier></package>', ["1.jpg"] = "image" })
    local ctx = Metadata.resolve_document_context("/fiction/meta.cbz")
    check(ctx.title == "Canonical manga" and ctx.identifiers.anilist_id == 123 and ctx.identifiers.mal_id == 456)
    check(#ctx.chapters == 1 and ctx.chapters[1].chapter == 4 and state.archive_closes == 1)
end)
test("KCC EPUB OPF identity and native TOC", function()
    world(); archive("/fiction/book.epub", { ["OEBPS/content.opf"] = '<package><dc:title>KCC Series</dc:title><dc:identifier>mal_id:456</dc:identifier></package>' })
    local ctx = Metadata.resolve_document_context("/fiction/book.epub", nil, { { title = "Chapter 12", page = 2 } })
    check(ctx.title == "KCC Series" and ctx.identifiers.mal_id == 456 and ctx.chapters[1].chapter == 12)
end)
test("Spanish EPUB volume title and accented chapter index", function()
    local path = "/fiction/Lord of the Mysteries - Volumen 3 (Viajero) [NOVA].epub"
    world(); archive(path, { ["content.opf"] = '<package><dc:title>Lord of the Mysteries - Volumen 3: Viajero</dc:title></package>' })
    local ctx = Metadata.resolve_document_context(path, nil, {
        { title = "Portada", page = 1 },
        { title = "Capítulo 483: Nueva Identidad", page = 2 },
        { title = "Capítulo 484: Asimétrico", page = 8 },
    })
    check(ctx.title == "Lord of the Mysteries" and ctx.volume == 3)
    check(#ctx.chapters == 2 and ctx.chapters[1].chapter == 483 and ctx.chapters[2].chapter == 484)
    check(Metadata.parse_chapter_number("Capítulo 483.5: Extra") == nil)
    check(Metadata.parse_chapter_number("CAPÍTULO 485: Abundante Información") == 485)
    local d = world(); d.ui.document.file = path; d.doc_context = ctx
    check(d:enqueueChapter(483, true))
    local payload = d.queue[1].payload
    check(payload.title == "Lord of the Mysteries" and payload.volume == 3 and payload.chapter == 483)
end)
test("MAL ID in filename overrides ambiguous title lookup", function()
    local path = "/fiction/Another title [mal=188063].epub"
    world(); archive(path, { ["content.opf"] = '<package><dc:title>Another title</dc:title></package>' })
    local ctx = Metadata.resolve_document_context(path)
    check(ctx.title == "Another title" and ctx.identifiers.mal_id == 188063)
    local d = world(); d.ui.document.file = path; d.doc_context = ctx
    check(d:enqueueChapter(1, true))
    check(state.disk.queue[1].payload.identifiers.mal_id == 188063)
end)

test("Spanish novel subjects preserve the novel format without inventing catalog IDs", function()
    local path = "/fiction/Lord of the Mysteries - Volumen 08 - Viajero II.epub"
    world(); archive(path, { ["content.opf"] = '<package><dc:title>Lord of the Mysteries — Volumen 08: Viajero II</dc:title><dc:identifier>urn:uuid:lotm-vol-08</dc:identifier><dc:subject>Fantasía</dc:subject><dc:subject>Novela Ligera</dc:subject><meta name="calibre:series" content="Lord of Mysteries"/></package>' })
    local ctx = Metadata.resolve_document_context(path)
    check(ctx.media_type == "novel" and ctx.title == "Lord of Mysteries")
    check(ctx.identifiers.anilist_id == nil and ctx.identifiers.mal_id == nil)
    local d = world(); d.ui.document.file = path; d.doc_context = ctx
    check(d:enqueueChapter(162, true))
    check(d.queue[1].payload.media_type == "novel" and d.queue[1].payload.chapter == 162)
end)

test("novel subject aliases are exact and do not misclassify graphic novels", function()
    for _, subject in ipairs({ "Novel", "Light Novel", "Web Novel", "Novela", "Novela Ligera" }) do
        local info = Metadata.parse_opf_xml('<package><dc:subject id="genre">' .. subject .. '</dc:subject></package>')
        check(info.media_type == "novel", "unrecognized novel subject: " .. subject)
    end
    check(Metadata.parse_opf_xml('<package><dc:subject>Graphic Novel</dc:subject></package>').media_type == "manga")
end)

test("reopening a recognized novel repairs its queued format without losing progress", function()
    local path = "/fiction/Lord of Mysteries.epub"
    local d = world(); d.ui.document.file = path
    archive(path, { ["content.opf"] = '<package><dc:title>Lord of Mysteries</dc:title><dc:subject>Novela Ligera</dc:subject></package>' })
    state.disk.queue = {
        { document_path = path, payload = { title = "Lord of Mysteries", media_type = "manga", chapter = 162 } },
        { document_path = "/fiction/comic.cbz", payload = { title = "Comic", media_type = "manga", chapter = 9 } },
    }
    d:onReaderReady()
    check(#state.disk.queue == 2 and state.disk.queue[1].payload.media_type == "novel")
    check(state.disk.queue[1].payload.chapter == 162 and state.disk.queue[2].payload.media_type == "manga")
end)
test("volume title can be extracted from filename when EPUB omits it", function()
    local path = "/fiction/Lord of the Mysteries - Volumen 3 (Viajero) [NOVA].epub"
    world(); archive(path, { ["content.opf"] = '<package><dc:title>Lord of the Mysteries</dc:title></package>' })
    local ctx = Metadata.resolve_document_context(path)
    check(ctx.title == "Lord of the Mysteries" and ctx.volume == 3)
end)
test("CBZ folders and images use natural numeric ordering", function()
    local chapters = Metadata.chapters_from_image_paths({ "Chapter 10/1.jpg", "chapter 2/10.jpg", "Chapter 1/1.jpg", "chapter 2/2.jpg" })
    check(chapters[1].chapter == 1 and chapters[2].chapter == 2 and chapters[2].page == 2 and chapters[3].chapter == 10 and chapters[3].page == 4)
end)
test("ComicInfo bookmarks remain zero based", function()
    local ctx = Metadata.parse_comicinfo_xml('<ComicInfo><Pages><Page Image="0" Bookmark="Chapter 1"/><Page Image="3" Bookmark="Chapter 2"/></Pages></ComicInfo>')
    check(ctx.chapters[1].page == 1 and ctx.chapters[2].page == 4)
end)
test("coverage preserves gaps and merges pages after revisiting", function()
    local s = Progress.new("fixture"); Progress.record(s, 1, 1); Progress.record(s, 1, 3)
    check(not Progress.complete(s, 1, 1, 3)); Progress.record(s, 1, 2)
    check(Progress.complete(s, 1, 1, 3) and #s.chapters["1"] == 1)
    check(not Progress.complete(Progress.new("changed-layout", s), 1, 1, 3))
end)
test("jumping to the next chapter does not mark unread pages", function()
    local d = world(); d:onReaderReady(); d:onPageUpdate(4)
    check(#state.disk.queue == 0)
end)
test("sequential reading queues completed chapter, including last", function()
    local d = world(); d:onReaderReady(); for page = 2, 6 do d:onPageUpdate(page) end
    check(#state.disk.queue == 2 and state.disk.queue[1].payload.chapter == 1 and state.disk.queue[2].payload.chapter == 2)
    d:onEndOfBook(); check(#state.disk.queue == 2, "end event duplicated a chapter")
end)
test("jumping to book end does not mark final chapter", function()
    local d = world(); d:onReaderReady(); d:onPageUpdate(6); d:onEndOfBook(); check(#state.disk.queue == 0)
end)
test("scrolling EPUB PosUpdate tracks pages and current chapter", function()
    local d = world(); d.ui.document.file = "/fiction/book.epub"; d:onReaderReady()
    d:onPosUpdate(100, 2); d:onPosUpdate(200, 3); d:onPosUpdate(300, 4)
    check(#state.disk.queue == 1 and d:currentPage() == 4 and d.last_chapter == 2)
end)
test("closing and reopening restores partial reading coverage", function()
    local d, instance = world(); d:onReaderReady(); d:onPageUpdate(2); d:onCloseDocument()
    state.book = clone(state.saved_book); local reopened = instance(); reopened.ui.view.state.page = 2; reopened:onReaderReady()
    reopened:onPageUpdate(3); reopened:onPageUpdate(4); check(#state.disk.queue == 1)
end)
test("EPUB rerender invalidates old page boundaries", function()
    local d = world(); d:onReaderReady(); d:onPageUpdate(2); d:onPageUpdate(3)
    d:onDocumentRerendered(); d.ui.toc.toc = { { title = "Chapter 1", page = 1 }, { title = "Chapter 2", page = 5 } }
    d:onPageUpdate(5); check(#state.disk.queue == 0)
end)
test("queue is durable before the per-book queued watermark", function()
    local d = world(); d:onReaderReady(); check(d:enqueueChapter(1, true))
    check(state.operations[1] == "queue" and state.operations[2] == "book")
end)
test("queue disk failure cannot advance the book watermark", function()
    local d = world(); d:onReaderReady(); state.fail_queue_flush = true
    check(not pcall(d.enqueueChapter, d, 1, true)); check(state.saved_book.dango_last_chapter == nil and #state.disk.queue == 0)
end)
test("KOReader silent write failure cannot acknowledge a chapter", function()
    local d = world(); d:onReaderReady(); state.silent_fail_queue_flush = true
    check(not pcall(d.enqueueChapter, d, 1, true)); check(state.saved_book.dango_last_chapter == nil and #state.disk.queue == 0)
end)
test("crash after queue persistence retains a deduplicated delivery", function()
    local d, instance = world(); d:onReaderReady(); state.fail_book_flush = true
    check(not pcall(d.enqueueChapter, d, 1, true)); check(#state.disk.queue == 1)
    state.fail_book_flush = false; state.book = clone(state.saved_book)
    local restarted = instance(); restarted:onReaderReady(); restarted:enqueueChapter(1, true); check(#state.disk.queue == 1)
end)
test("HTTP 400 payload is retained and manually repairable", function()
    local d = world(); d:onReaderReady(); d:enqueueChapter(1, true)
    state.responses = { { code = 400, body = "invalid metadata" } }; d:flushQueue(true)
    check(#state.disk.queue == 1 and state.disk.queue[1].rejected and not d.is_flushing)
    d:flushQueue(false); check(#state.requests == 1, "rejected entry retried automatically")
    check(state.messages[#state.messages].text:find("Last error: HTTP 400", 1, true))
    d.doc_context.title = "Corrected title"; d.doc_context.identifiers.mal_id = 456
    d:enqueueChapter(1, true); check(not state.disk.queue[1].rejected and state.disk.queue[1].payload.identifiers.mal_id == 456)
    d:flushQueue(false); check(#state.disk.queue == 0 and #state.requests == 2)
end)
test("rejected entry does not block subsequent valid books in the queue", function()
    local d = world()
    state.disk.queue = {
        { document_path = "/fiction/missing-id.epub", payload = { title = "Missing ID", media_type = "novel", chapter = 1 } },
        { document_path = "/fiction/valid.epub", payload = { title = "Valid Book", media_type = "novel", chapter = 1, identifiers = { mal_id = 456 } } },
        { document_path = "/fiction/valid.epub", payload = { title = "Valid Book", media_type = "novel", chapter = 2, identifiers = { mal_id = 456 } } },
    }
    state.responses = {
        { code = 400, body = '{"reason":"missing_identifiers"}' },
        { code = 202, body = '{"status":"queued"}' },
        { code = 202, body = '{"status":"queued"}' },
    }
    local sent, remaining = d:flushQueue(false)
    check(sent == 2 and remaining == 1 and #state.requests == 3 and #state.tasks == 0)
    check(state.disk.queue[1].rejected and state.disk.queue[1].payload.title == "Missing ID")
    check(state.messages[#state.messages].text:find("Sent 2, 1 still queued", 1, true))
    check(state.messages[#state.messages].text:find("missing_identifiers", 1, true))
    -- New chapters queued behind the retained rejected entry still sync.
    state.disk.queue[2] = { document_path = "/fiction/other.cbz", payload = { title = "Other", media_type = "manga", chapter = 3, identifiers = { anilist_id = 789 } } }
    state.responses = { { code = 202, body = '{"status":"queued"}' } }
    sent, remaining = d:flushQueue(false)
    check(sent == 1 and remaining == 1 and #state.requests == 4)
    check(state.disk.queue[1].rejected and state.disk.last_error:find("missing_identifiers", 1, true))
end)
test("reopening a book with newly added catalog IDs repairs rejected queued items", function()
    local path = "/fiction/Lord of Mysteries [mal=129988].epub"
    local d = world(); d.ui.document.file = path
    archive(path, { ["content.opf"] = '<package><dc:title>Lord of Mysteries</dc:title><dc:subject>Novela Ligera</dc:subject></package>' })
    state.disk.queue = {
        { document_path = path, rejected = true, last_error = "HTTP 400: missing_identifiers",
          payload = { title = "Lord of Mysteries", media_type = "manga", chapter = 10 } },
        { document_path = "/fiction/other.epub", rejected = true, last_error = "HTTP 400: missing_identifiers",
          payload = { title = "Other", media_type = "novel", chapter = 1 } },
    }
    d:onReaderReady()
    check(state.disk.queue[1].payload.media_type == "novel")
    check(state.disk.queue[1].payload.identifiers.mal_id == 129988 and not state.disk.queue[1].rejected)
    check(state.disk.queue[2].rejected and not state.disk.queue[2].payload.identifiers)
    local ids = Metadata.extract_ids_from_text("mal: 0 anilist: 0")
    check(ids.mal_id == nil and ids.anilist_id == nil)
end)
test("queue payloads and errors survive a new plugin instance", function()
    local d, instance = world(); d:onReaderReady(); d:enqueueChapter(1, true)
    state.responses = { { code = 422, body = "invalid chapter" } }; d:flushQueue(true)
    local restarted = instance(); check(#restarted.queue == 1 and restarted.queue[1].rejected and restarted.last_error:match("422"))
end)
test("HTML 200 and partial Dango acceptance cannot lose a payload", function()
    for _, body in ipairs({ "<html>login</html>", '{"status":"partial"}', "{}" }) do
        local d = world(); d:onReaderReady(); d:enqueueChapter(1, true)
        state.responses = { { code = 200, body = body } }; d:flushQueue(false)
        check(#state.disk.queue == 1 and not d.is_flushing)
    end
end)
test("HTTP 202 unchanged clears queued payload without retrying forever", function()
    local d = world(); d:onReaderReady(); d:enqueueChapter(1, true)
    state.responses = { { code = 202, body = '{"status":"unchanged"}' } }
    d:flushQueue(false)
    check(#state.disk.queue == 0 and #state.requests == 1)
    check(d.retry_count == 0 and state.disk.next_retry_at == 0 and state.disk.last_error == "")
end)
test("automatic errors honor backoff instead of blocking each page turn", function()
    local d = world(); d:onReaderReady(); d:enqueueChapter(1, true)
    state.responses = { { error = "timeout" } }; d:flushQueue(true)
    d:flushQueue(true); check(#state.requests == 1 and state.disk.next_retry_at > os.time())
end)
test("large queue is drained in bounded UI batches", function()
    local d = world(); d:onReaderReady(); for chapter = 1, 6 do d:enqueueChapter(chapter, true) end
    d:flushQueue(false); check(#state.requests == 3 and #state.disk.queue == 3 and #state.tasks > 0)
    table.remove(state.tasks, 1).run(); check(#state.requests == 4 and #state.disk.queue == 2)
end)
test("transport exceptions release the queue lock and retain data", function()
    local d = world(); d:onReaderReady(); d:enqueueChapter(1, true)
    state.responses = { { throw = true } }; d:flushQueue(true)
    check(not d.is_flushing and #state.disk.queue == 1 and state.timeouts == state.resets)
end)
test("Bearer never follows a different host, port, or HTTPS downgrade", function()
    for _, location in ipairs({ "https://other.test/collect", "//other.test/collect", "https://dango.test:8443/x", "http://dango.test/x", "https://user@dango.test/x" }) do
        local d = world(); state.responses = { { code = 302, headers = { location = location } } }
        check(not d:httpRequest("POST", "https://dango.test/api/v1/scrobble/reading", "payload"))
        check(#state.requests == 1 and state.timeouts == state.resets)
    end
end)
test("same-origin relative redirects retain the request body", function()
    local d = world(); state.responses = { { code = "307", headers = { location = "/new-endpoint" } }, { code = 202, body = '{"status":"queued"}' } }
    check(d:httpRequest("POST", "https://dango.test/api/v1/scrobble/reading", "payload"))
    check(#state.requests == 2 and state.requests[2].url == "https://dango.test/new-endpoint" and state.requests[2].source == "payload" and state.requests[2].headers.Authorization == "Bearer fixture-token")
end)
test("redirect loops stop after four requests", function()
    local d = world(); for i = 1, 5 do state.responses[i] = { code = 308, headers = { location = "/loop" } } end
    check(not d:httpRequest("POST", "https://dango.test/start", "payload")); check(#state.requests == 4)
end)
test("oversized HTTP response is bounded and does not consume a queued chapter", function()
    local d = world(); d:onReaderReady(); d:enqueueChapter(1, true)
    state.responses = { { code = 200, body = string.rep("x", 262145) } }; d:flushQueue(false)
    check(#state.disk.queue == 1 and state.timeouts == state.resets and not d.is_flushing)
end)
test("new connections use the unified API and retain configured legacy endpoints", function()
    for _, suffix in ipairs({ "", "/api/v1/scrobble/reading" }) do
        local d = world(); state.disk.server_url = "https://dango.test" .. suffix
        d:onReaderReady(); d:enqueueChapter(1, true)
        state.responses = { { code = 202, body = '{"status":"queued"}' } }
        d:flushQueue(true)
        local expected = suffix == "" and "/api/v1/scrobble" or suffix
        check(#state.requests == 1 and state.requests[1].url == "https://dango.test" .. expected)
        check(#state.disk.queue == 0)
    end
end)
test("auto-sync debounces rapid chapter completions and unschedules on close", function()
    local d = world(); state.disk.auto_sync = true
    d:onReaderReady()
    d:enqueueChapter(1, false)
    check(#state.tasks == 1 and state.tasks[1].delay == 5)
    check(type(state.disk.queue[1].payload.read_at) == "string" and state.disk.queue[1].payload.read_at:match("^%d%d%d%d%-%d%d%-%d%dT%d%d:%d%d:%d%dZ$"))
    d:enqueueChapter(2, false)
    check(state.unscheduled == 1 and #state.tasks == 1 and state.tasks[1].delay == 5)
    state.responses = { { code = 202, body = '{"status":"queued"}' }, { code = 202, body = '{"status":"queued"}' } }
    d:onCloseDocument()
    check(state.unscheduled == 2 and #state.requests == 1)
end)
test("localization translates UI strings for Spanish and Catalan and falls back to English", function()
    local l10n = require("dango_l10n")
    local prev = _G.G_reader_settings
    _G.G_reader_settings = { readSetting = function(_, k) if k == "language" then return "es_ES" end end }
    check(l10n("Server & API token") == "Servidor y token API")
    check(l10n("Dango settings saved.") == "Ajustes de Dango guardados.")
    _G.G_reader_settings = { readSetting = function(_, k) if k == "language" then return "ca" end end }
    check(l10n("Server & API token") == "Servidor i token API")
    _G.G_reader_settings = { readSetting = function(_, k) if k == "language" then return "en_US" end end }
    check(l10n("Server & API token") == "Server & API token")
    _G.G_reader_settings = prev
end)
test("extract_ids_from_text does not confuse mal_id with al_id substring", function()
    local metadata = require("dango_metadata")
    for _, sample in ipairs({
        "Karakai Jouzu no Takagi-san mal_id:108187",
        "[mal_id=108187] Takagi",
        "Notes: mal_id=108187",
        "https://myanimelist.net/manga/108187",
    }) do
        local ids = metadata.extract_ids_from_text(sample)
        check(ids.mal_id == 108187 and ids.anilist_id == nil)
    end
    local both = metadata.extract_ids_from_text("mal_id:108187 al_id:99549")
    check(both.mal_id == 108187 and both.anilist_id == 99549)
end)
test("PIN pairing exchanges 6-digit PIN without sending old Bearer token and flushes pending offline queue", function()
    local d = world()
    state.disk.auto_sync = true
    state.disk.retry_count = 3
    state.disk.next_retry_at = os.time() + 120
    state.disk.queue = {
        { document_path = "/fiction/book.cbz", payload = { title = "Fixture", media_type = "manga", chapter = 1, identifiers = { anilist_id = 123 } } },
    }
    state.responses = {
        { code = 200, body = '{"token":"dango_tok_paired_123456","name":"Kindle","username":"hicham"}' },
    }
    local ok, res = d:pairWithPin("https://new-dango.test/api/v1/scrobble/", "123-456", "My KOReader")
    check(ok and res.token == "dango_tok_paired_123456" and res.username == "hicham")
    check(#state.requests == 1 and state.requests[1].url == "https://new-dango.test/api/v1/auth/pin/claim")
    check(state.requests[1].headers.Authorization == nil, "old Bearer token must not be sent to PIN claim")
    check(state.encoded.pin == "123456" and state.encoded.name == "My KOReader")
    check(state.disk.server_url == "https://new-dango.test/api/v1/scrobble")
    check(state.disk.api_token == "dango_tok_paired_123456")
    check(state.disk.retry_count == 0 and state.disk.next_retry_at == 0)
    check(#state.tasks == 1 and state.tasks[1].delay == 0.5)
end)
test("failed PIN pairing preserves existing server URL and API token", function()
    local d = world()
    local ok_bad, err_bad = d:pairWithPin("https://new-dango.test", "12345", "KOReader")
    check(not ok_bad and err_bad:find("6-digit", 1, true) and #state.requests == 0)
    check(state.disk.server_url == "https://dango.test" and state.disk.api_token == "fixture-token")

    state.responses = { { code = 401, body = '{"error":"Invalid or expired pairing PIN"}' } }
    local ok_401, err_401 = d:pairWithPin("https://new-dango.test", "123 456", "KOReader")
    check(not ok_401 and err_401:find("HTTP 401", 1, true) and err_401:find("Invalid or expired pairing PIN", 1, true))
    check(state.disk.server_url == "https://dango.test" and state.disk.api_token == "fixture-token")

    state.responses = { { code = 200, body = '{"status":"ok"}' } }
    local ok_missing, err_missing = d:pairWithPin("https://new-dango.test", "123456", "KOReader")
    check(not ok_missing and err_missing:find("did not return an API token", 1, true))
    check(state.disk.server_url == "https://dango.test" and state.disk.api_token == "fixture-token")
end)
test("PIN dialog and settings shortcut carry over typed server URL and localize labels", function()
    local d = world()
    d:showSettingsDialog()
    local settings_dialog = state.messages[#state.messages]
    settings_dialog.fields[1].text = "https://typed.dango.test"
    settings_dialog.buttons[1][2].callback()
    local pin_dialog = state.messages[#state.messages]
    check(pin_dialog.fields[1].text == "https://typed.dango.test")
    pin_dialog.fields[2].text = "654 321"
    state.responses = {
        { code = 200, body = '{"token":"dango_tok_dialog_987","name":"KOReader","username":"hicham"}' },
    }
    pin_dialog.buttons[1][2].callback()
    check(state.disk.api_token == "dango_tok_dialog_987")
    check(state.messages[#state.messages].text:find("Paired with Dango (hicham) as KOReader.", 1, true))

    local l10n = require("dango_l10n")
    local prev = _G.G_reader_settings
    _G.G_reader_settings = { readSetting = function(_, k) if k == "language" then return "es_ES" end end }
    check(l10n("Pair with PIN") == "Vincular con PIN")
    _G.G_reader_settings = { readSetting = function(_, k) if k == "language" then return "ca" end end }
    check(l10n("Pair with PIN") == "Vincular amb PIN")
    _G.G_reader_settings = prev
end)
test("KOD-7 skips self-closing XML tags, preserves dotted parent dir paths, and repairs all media types", function()
    local parsed = Metadata.parse_comicinfo_xml('<ComicInfo><Series/><Series>Real Title</Series><Tags>Manhwa</Tags></ComicInfo>')
    check(parsed.title == "Real Title" and parsed.media_type == "manhwa", "expected self-closing <Series/> skipped")

    local d = world()
    local path = "/Series.2024/manhwa_book.cbz"
    d.ui.document.file = path
    archive(path, { ["ComicInfo.xml"] = '<ComicInfo><Series/><Series>Solo</Series><Tags>Manhwa</Tags></ComicInfo>' })
    state.disk.queue = {
        { document_path = path, payload = { title = "Solo", media_type = "manga", chapter = 5 } },
    }
    d:onReaderReady()
    check(state.disk.queue[1].payload.media_type == "manhwa", "expected manga repaired to manhwa on reopen")

    archive(path, { ["ComicInfo.xml"] = '<ComicInfo><Series>Solo</Series><Tags>Manga</Tags></ComicInfo>' })
    d:onReaderReady()
    check(state.disk.queue[1].payload.media_type == "manga", "expected manhwa repaired to manga on reopen")

    local ctx = Metadata.resolve_document_context("/Series.2024/episode01")
    check(type(ctx) == "table" and ctx.title ~= "Series", "extensionless path in dotted folder must not truncate directory")
end)
print(string.format("%d/%d KOReader plugin regressions passed (%s)", count, count, _VERSION))
