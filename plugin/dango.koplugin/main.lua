local DataStorage = require("datastorage")
local InfoMessage = require("ui/widget/infomessage")
local LuaSettings = require("luasettings")
local MultiInputDialog = require("ui/widget/multiinputdialog")
local NetworkMgr = require("ui/network/manager")
local UIManager = require("ui/uimanager")
local WidgetContainer = require("ui/widget/container/widgetcontainer")
local http = require("socket.http")
local https = require("ssl.https")
local json = require("json")
local logger = require("logger")
local ltn12 = require("ltn12")
local socket = require("socket")
local socketutil = require("socketutil")
local urlutil = require("socket.url")
local _ = require("dango_l10n")

local Metadata = require("dango_metadata")
local Progress = require("dango_progress")
local Exclusions = require("dango_exclusions")

local SETTINGS_PATH = DataStorage:getSettingsDir() .. "/dango.lua"
local AUTO_FLUSH_DEBOUNCE_SECONDS = 5

local Dango = WidgetContainer:extend{
    name = "dango",
    is_doc_only = false,
}

local function trim(s)
    if type(s) ~= "string" then
        return ""
    end
    return (s:gsub("^%s+", ""):gsub("%s+$", ""))
end

local function normalize_server_url(url)
    local cleaned = trim(url)
    cleaned = cleaned:gsub("/+$", "")
    return cleaned
end

local function normalize_pin(pin)
    local cleaned = trim(pin):gsub("[%s%-]+", "")
    if cleaned:match("^%d%d%d%d%d%d$") then
        return cleaned
    end
    return nil
end

local function equal_settings(a, b)
    if type(a) ~= type(b) then return false end
    if type(a) ~= "table" then return a == b end
    for key, value in pairs(a) do if not equal_settings(value, b[key]) then return false end end
    for key in pairs(b) do if a[key] == nil then return false end end
    return true
end

local function base_server_url(server_url)
    local cleaned = normalize_server_url(server_url)
    cleaned = cleaned:gsub("/api/v1/scrobble/reading$", "")
    cleaned = cleaned:gsub("/api/v1/webhooks/reading$", "")
    cleaned = cleaned:gsub("/api/v1/webhook/reading$", "")
    cleaned = cleaned:gsub("/api/v1/scrobble$", "")
    return cleaned
end

local function build_scrobble_endpoint(server_url)
    local lower = server_url:lower()
    if lower:match("/api/v1/scrobble/reading$")
        or lower:match("/api/v1/webhook/reading$")
        or lower:match("/api/v1/webhooks/reading$")
        or lower:match("/api/v1/scrobble$") then
        return server_url
    end
    return server_url .. "/api/v1/scrobble"
end

function Dango:reloadSettings()
    self.settings = LuaSettings:open(SETTINGS_PATH)
    self.server_url = normalize_server_url(self.settings:readSetting("server_url", ""))
    self.api_token = trim(self.settings:readSetting("api_token", ""))
    self.enabled = self.settings:readSetting("enabled", true)
    self.auto_sync = self.settings:readSetting("auto_sync", true)
    self.scrobble_last_on_end = self.settings:readSetting("scrobble_last_on_end", true)
    self.last_error = self.settings:readSetting("last_error", "")
    self.last_sync_at = self.settings:readSetting("last_sync_at", 0)
    self.next_retry_at = self.settings:readSetting("next_retry_at", 0)
    self.retry_count = self.settings:readSetting("retry_count", 0)
    self.exclusions = self.settings:readSetting("exclusions", {})
    if type(self.exclusions) ~= "table" then self.exclusions = {} end
    if type(self.exclusions.folders) ~= "table" then self.exclusions.folders = {} end
    if type(self.exclusions.works) ~= "table" then self.exclusions.works = {} end
    self.queue = self.settings:readSetting("queue", {})
    if type(self.queue) ~= "table" then
        self.queue = {}
    end
end

function Dango:init()
    self:reloadSettings()
    self.is_flushing = false
    self.flush_scheduled = false
    self.flush_timer = nil
    self.doc_context = nil
    self.last_chapter = nil
    self.last_chapter_idx = nil
    self.total_pages = 0
    self.coverage = nil
    self.current_page = nil

    if self.ui and self.ui.menu then
        self.ui.menu:registerToMainMenu(self)
    end
end

function Dango:saveSettings()
    self.settings:saveSetting("server_url", self.server_url)
    self.settings:saveSetting("api_token", self.api_token)
    self.settings:saveSetting("enabled", self.enabled)
    self.settings:saveSetting("auto_sync", self.auto_sync)
    self.settings:saveSetting("scrobble_last_on_end", self.scrobble_last_on_end)
    self.settings:saveSetting("last_error", self.last_error or "")
    self.settings:saveSetting("last_sync_at", self.last_sync_at or 0)
    self.settings:saveSetting("next_retry_at", self.next_retry_at or 0)
    self.settings:saveSetting("retry_count", self.retry_count or 0)
    self.settings:saveSetting("exclusions", self.exclusions)
    self.settings:saveSetting("queue", self.queue)
    self.settings:flush()
    -- LuaSettings:flush returns self even if util.writeToFile could not open
    -- its destination. Read back the durable state before advancing a book's
    -- watermark or treating a queue edit as persisted.
    local persisted = LuaSettings:open(SETTINGS_PATH)
    if not equal_settings(self.settings.data, persisted.data) then
        error("Dango settings could not be saved; queued chapter was not acknowledged")
    end
end

function Dango:isConfigured()
    return self.server_url ~= "" and self.api_token ~= ""
end

function Dango:currentDocumentExcluded()
    local path = self.ui and self.ui.document and self.ui.document.file
    -- Folder rules can be checked without opening an archive for metadata.
    local reason, label = Exclusions.match(self.exclusions, path)
    if reason then return reason, label end
    if #self.exclusions.works > 0 then
        return Exclusions.match(self.exclusions, path, self:ensureBookContext())
    end
end

function Dango:nextSendableEntry()
    for index, entry in ipairs(self.queue) do
        if not entry.rejected and not Exclusions.match(self.exclusions, entry.document_path, entry.payload) then
            return index, entry
        end
    end
end

function Dango:firstRejectedEntry()
    for index, entry in ipairs(self.queue) do
        if entry.rejected and not Exclusions.match(self.exclusions, entry.document_path, entry.payload) then
            return index, entry
        end
    end
end

function Dango:exclusionsChanged()
    self:saveSettings()
    self.last_chapter, self.last_chapter_idx = nil, nil
    if self.enabled and self.auto_sync and self:isConfigured() and self:isNetworkConnected()
        and self:nextSendableEntry() then
        self:scheduleFlush(0.25)
    end
end

function Dango:addExcludedFolder(path)
    local folder = Exclusions.normalize_path(path)
    if not folder then return false end
    self:reloadSettings()
    for _, existing in ipairs(self.exclusions.folders) do
        if existing == folder then return true end
    end
    table.insert(self.exclusions.folders, folder)
    self:exclusionsChanged()
    return true
end

function Dango:currentFolder()
    if self.ui and self.ui.document then
        return Exclusions.parent(self.ui.document.file)
    end
    -- FileManager's chooser owns the path currently visible in the browser.
    -- Do not use a saved last directory while another book is open.
    local chooser = self.ui and self.ui.file_chooser
    return Exclusions.normalize_path(chooser and chooser.path)
end

function Dango:folderHasExclusion(folder)
    if not folder then return false end
    for _, existing in ipairs(self.exclusions.folders) do
        if existing == folder then return true end
    end
    return false
end

function Dango:currentWorkExclusion()
    local path = self.ui and self.ui.document and self.ui.document.file
    if not path then return nil end
    local ctx = self:ensureBookContext()
    for _, rule in ipairs(self.exclusions.works) do
        if Exclusions.work_match(rule, ctx, path) then return rule end
    end
end

function Dango:toggleCurrentFolderExclusion()
    self:reloadSettings()
    local folder = self:currentFolder()
    if not folder then return false end
    local excluded = self:folderHasExclusion(folder)
    if excluded then
        for index = #self.exclusions.folders, 1, -1 do
            if self.exclusions.folders[index] == folder then table.remove(self.exclusions.folders, index) end
        end
        self:exclusionsChanged()
    else
        self:addExcludedFolder(folder)
    end
    local message = excluded and string.format(_("Folder exclusion removed: %s"), folder)
        or string.format(_("Folder and subfolders excluded: %s"), folder)
    local inherited, parent = Exclusions.match({ folders = self.exclusions.folders }, folder)
    if excluded and inherited then
        message = message .. "\n" .. string.format(_("Still excluded by parent folder: %s"), parent)
    end
    UIManager:show(InfoMessage:new{ text = message, timeout = 4 })
    return true
end

function Dango:toggleCurrentWorkExclusion()
    self:reloadSettings()
    local path = self.ui and self.ui.document and self.ui.document.file
    if not path then return false end
    local ctx = self:ensureBookContext()
    local rule = Exclusions.work_rule(ctx, path)
    if not rule then
        UIManager:show(InfoMessage:new{ text = _("No work identity could be detected for the current document.") })
        return false
    end
    local removed = false
    for index = #self.exclusions.works, 1, -1 do
        if Exclusions.work_match(self.exclusions.works[index], ctx, path) then
            table.remove(self.exclusions.works, index)
            removed = true
        end
    end
    if not removed then table.insert(self.exclusions.works, rule) end
    self:exclusionsChanged()
    local message = removed and string.format(_("Work exclusion removed: %s"), ctx.title)
        or string.format(_("Work excluded: %s\nPending chapters are paused, not deleted."), ctx.title)
    local reason, folder = self:currentDocumentExcluded()
    if removed and reason == "folder" then
        message = message .. "\n" .. string.format(_("Still excluded by folder: %s"), folder)
    end
    UIManager:show(InfoMessage:new{ text = message, timeout = 4 })
    return true
end

function Dango:showExcludedFolderDialog()
    local dialog
    dialog = MultiInputDialog:new{
        title = _("Exclude another folder"),
        fields = {{ text = self:currentFolder() or "",
            hint = _("Absolute folder path (e.g. /mnt/us/documents/Private)") }},
        buttons = {{
            { text = _("Cancel"), callback = function() UIManager:close(dialog) end },
            { text = _("Exclude"), callback = function()
                if self:addExcludedFolder(trim(dialog:getFields()[1])) then
                    UIManager:close(dialog)
                else
                    UIManager:show(InfoMessage:new{ text = _("Enter an absolute folder path starting with /.") })
                end
            end },
        }},
    }
    UIManager:show(dialog)
    dialog:onShowKeyboard()
end

function Dango:exclusionMenuItems()
    self:reloadSettings()
    local items = {
        { text_func = function()
                self:reloadSettings()
                if not (self.ui and self.ui.document) then return _("Exclude current work") end
                local ctx = self:ensureBookContext()
                local title = ctx and ctx.title or ""
                return self:currentWorkExclusion() and string.format(_("Allow current work: %s"), title)
                    or string.format(_("Exclude current work: %s"), title)
            end,
            enabled_func = function() return self.ui and self.ui.document ~= nil end,
            callback = function() self:toggleCurrentWorkExclusion() end },
        { text_func = function()
                self:reloadSettings()
                local folder = self:currentFolder()
                if not folder then return _("Exclude current folder and subfolders") end
                return self:folderHasExclusion(folder) and string.format(_("Allow current folder: %s"), folder)
                    or string.format(_("Exclude current folder and subfolders: %s"), folder)
            end,
            enabled_func = function() return self:currentFolder() ~= nil end,
            callback = function() self:toggleCurrentFolderExclusion() end },
        { text = _("Exclude another folder..."),
            callback = function() self:showExcludedFolderDialog() end },
    }
    -- Capture values rather than list indices: another menu action may reload settings.
    for folder_index = 1, #self.exclusions.folders do
        local selected = self.exclusions.folders[folder_index]
        items[#items + 1] = { text = string.format(_("Allow folder: %s"), selected), callback = function()
            self:reloadSettings()
            for index = #self.exclusions.folders, 1, -1 do
                if self.exclusions.folders[index] == selected then table.remove(self.exclusions.folders, index) end
            end
            self:exclusionsChanged()
        end }
    end
    for work_index = 1, #self.exclusions.works do
        local selected = self.exclusions.works[work_index]
        items[#items + 1] = { text = string.format(_("Allow work: %s"), selected.title), callback = function()
            self:reloadSettings()
            for index = #self.exclusions.works, 1, -1 do
                if equal_settings(self.exclusions.works[index], selected) then table.remove(self.exclusions.works, index) end
            end
            self:exclusionsChanged()
        end }
    end
    return items
end

function Dango:isNetworkConnected()
    if NetworkMgr.isConnected then
        local ok, connected = pcall(NetworkMgr.isConnected, NetworkMgr)
        if ok and connected ~= nil then
            return connected
        end
    end
    if NetworkMgr.isOnline then
        local ok, online = pcall(NetworkMgr.isOnline, NetworkMgr)
        if ok and online ~= nil then
            return online
        end
    end
    return true
end

function Dango:getLastScrobbledChapter()
    if self.ui and self.ui.doc_settings then
        return self.ui.doc_settings:readSetting("dango_last_chapter")
    end
    return nil
end

function Dango:setLastScrobbledChapter(chapter)
    if self.ui and self.ui.doc_settings and chapter then
        self.ui.doc_settings:saveSetting("dango_last_chapter", chapter)
        self.ui.doc_settings:flush()
    end
end

function Dango:getDocumentToc()
    if self.ui and self.ui.toc then
        if self.ui.toc.fillToc then pcall(self.ui.toc.fillToc, self.ui.toc) end
        if type(self.ui.toc.toc) == "table" and #self.ui.toc.toc > 0 then
            return self.ui.toc.toc
        end
    end
    if self.ui and self.ui.document and self.ui.document.getToc then
        local ok, toc = pcall(self.ui.document.getToc, self.ui.document)
        if ok and type(toc) == "table" and #toc > 0 then
            return toc
        end
    end
    return nil
end

function Dango:ensureBookContext()
    if self.doc_context then
        if #self.doc_context.chapters == 0 then
            local toc = self:getDocumentToc()
            if toc then
                local chs = Metadata.chapters_from_toc(toc)
                if #chs > 0 then
                    self.doc_context.chapters = chs
                    if self.doc_context.source == "filename" then
                        self.doc_context.source = "epub_toc"
                    end
                end
            end
        end
        return self.doc_context
    end
    if not self.ui or not self.ui.document then
        return nil
    end
    local doc_path = self.ui.document.file
    local doc_props = self.ui.doc_props
    local doc_toc = self:getDocumentToc()
    self.doc_context = Metadata.resolve_document_context(doc_path, doc_props, doc_toc)
    self.total_pages = (self.ui.document.getPageCount and self.ui.document:getPageCount()) or 0
    return self.doc_context
end

function Dango:currentPage()
    if self.current_page then return self.current_page end
    if self.ui and self.ui.rolling and self.ui.rolling.current_page and self.ui.rolling.current_page > 0 then
        return self.ui.rolling.current_page
    end
    if self.ui and self.ui.view and self.ui.view.state and self.ui.view.state.page then
        return self.ui.view.state.page
    end
    if self.ui and self.ui.document and self.ui.document.getCurrentPage then
        return self.ui.document:getCurrentPage()
    end
    return nil
end

function Dango:ensureCoverage(ctx)
    local signature = Progress.signature(ctx.chapters, self.total_pages)
    if not self.coverage or self.coverage.signature ~= signature then
        local stored = self.ui and self.ui.doc_settings and self.ui.doc_settings:readSetting("dango_page_coverage")
        self.coverage = Progress.new(signature, stored)
    end
    -- Keep the in-memory doc settings current for KOReader's ordinary autosave;
    -- do not force a flash write on every page turn.
    if self.ui and self.ui.doc_settings then
        self.ui.doc_settings:saveSetting("dango_page_coverage", self.coverage)
    end
end

function Dango:isChapterComplete(ctx, idx)
    local chapter = idx and ctx.chapters[idx]
    if not chapter then return false end
    local next_chapter = ctx.chapters[idx + 1]
    local last = next_chapter and next_chapter.page - 1 or self.total_pages
    return Progress.complete(self.coverage, chapter.chapter, chapter.page, last)
end

function Dango:resolveChapterAtPage(ctx, pageno)
    if ctx and #ctx.chapters > 0 then
        local ch, idx = Metadata.chapter_for_page(ctx.chapters, pageno)
        if ch then
            return ch.chapter, idx
        end
    end
    if self.ui and self.ui.toc and self.ui.toc.getTocTitleByPage then
        local ok, toc_title = pcall(self.ui.toc.getTocTitleByPage, self.ui.toc, pageno)
        if ok and type(toc_title) == "string" and toc_title ~= "" then
            local ch_num = Metadata.parse_chapter_number(toc_title)
            if ch_num then
                return ch_num, nil
            end
        end
    end
    return nil, nil
end

function Dango:onReaderReady()
    self:reloadSettings()
    self.doc_context = nil
    self.last_chapter = nil
    self.last_chapter_idx = nil
    self.current_page = nil
    self.coverage = nil

    if not self.enabled then
        return
    end

    if not self:currentDocumentExcluded() then
        local ctx = self:ensureBookContext()
        if ctx then
            local path = self.ui and self.ui.document and self.ui.document.file
            local changed = false
            local ctx_ids = ctx.identifiers
            local has_ctx_ids = ctx_ids and ((ctx_ids.anilist_id and ctx_ids.anilist_id > 0) or (ctx_ids.mal_id and ctx_ids.mal_id > 0))
            for _, item in ipairs(self.queue) do
                if item.document_path == path and item.payload then
                    if ctx.media_type and ctx.media_type ~= "" and item.payload.media_type ~= ctx.media_type then
                        item.payload.media_type = ctx.media_type
                        changed = true
                    end
                    if has_ctx_ids then
                        local ids = item.payload.identifiers
                        local had_id = type(ids) == "table"
                            and ((ids.anilist_id and ids.anilist_id > 0) or (ids.mal_id and ids.mal_id > 0))
                        local added_id = false
                        if ctx_ids.anilist_id and ctx_ids.anilist_id > 0 and not (ids and ids.anilist_id and ids.anilist_id > 0) then
                            item.payload.identifiers = item.payload.identifiers or {}
                            item.payload.identifiers.anilist_id = ctx_ids.anilist_id
                            added_id = true
                        end
                        if ctx_ids.mal_id and ctx_ids.mal_id > 0 and not (ids and ids.mal_id and ids.mal_id > 0) then
                            item.payload.identifiers = item.payload.identifiers or {}
                            item.payload.identifiers.mal_id = ctx_ids.mal_id
                            added_id = true
                        end
                        if added_id then
                            if not had_id and item.rejected then
                                item.rejected, item.last_error = nil, nil
                            end
                            changed = true
                        end
                    end
                end
            end
            if changed then self:saveSettings() end
        end
        local page = self:currentPage()
        if ctx and page then self:onPageUpdate(page) end
    end

    if self.auto_sync and self:nextSendableEntry() and self:isConfigured() and self:isNetworkConnected() then
        self:scheduleFlush(1.0)
    end
end

function Dango:enqueueChapter(chapter_num, force)
    self:reloadSettings()
    if not self.enabled or not chapter_num or chapter_num < 0 then
        return false
    end
    if self:currentDocumentExcluded() then return false end
    local ctx = self:ensureBookContext()
    if not ctx or not ctx.title or ctx.title == "" then
        logger.warn("Dango: skipping scrobble, document title is missing")
        return false
    end

    local last_queued = self:getLastScrobbledChapter()
    if not force and last_queued and chapter_num <= last_queued then
        return false
    end

    local replacement
    local document_path = self.ui and self.ui.document and self.ui.document.file
    for _, item in ipairs(self.queue) do
        local p = item.payload
        local same_book = item.document_path and item.document_path == document_path
            or not item.document_path and p and p.title == ctx.title
        if p and same_book and p.chapter == chapter_num and p.media_type == ctx.media_type then
            if force then replacement = item; break end
            return false
        end
    end

    local now = os.time()
    local payload = {
        title = ctx.title,
        media_type = ctx.media_type or "manga",
        chapter = chapter_num,
        read_at = os.date("!%Y-%m-%dT%H:%M:%SZ", now),
    }
    if ctx.volume and ctx.volume > 0 then
        payload.volume = ctx.volume
    end
    if ctx.identifiers and (ctx.identifiers.anilist_id or ctx.identifiers.mal_id) then
        payload.identifiers = {}
        if ctx.identifiers.anilist_id then
            payload.identifiers.anilist_id = ctx.identifiers.anilist_id
        end
        if ctx.identifiers.mal_id then
            payload.identifiers.mal_id = ctx.identifiers.mal_id
        end
    end

    if replacement then
        replacement.payload, replacement.rejected, replacement.last_error = payload, nil, nil
        replacement.queued_at = now
    else
        table.insert(self.queue, { payload = payload, queued_at = now, document_path = document_path })
    end
    -- First persist the recoverable payload. A crash after the book watermark
    -- is written must never leave a chapter with no durable queued delivery.
    self:saveSettings()
    self:setLastScrobbledChapter(math.max(last_queued or 0, chapter_num))
    logger.info("Dango: queued chapter", chapter_num, "for", ctx.title)

    if self.auto_sync and self:isConfigured() and self:isNetworkConnected() then
        self:scheduleFlush(AUTO_FLUSH_DEBOUNCE_SECONDS, false, true)
    end
    return true
end

function Dango:onPageUpdate(pageno)
    if not self.enabled or type(pageno) ~= "number" or pageno < 1 then
        return
    end
    if self:currentDocumentExcluded() then return end
    local ctx = self:ensureBookContext()
    if not ctx then
        return
    end
    self.current_page = pageno
    self:ensureCoverage(ctx)

    local new_ch, new_idx = self:resolveChapterAtPage(ctx, pageno)
    if not new_ch then
        return
    end

    if self.last_chapter and new_ch ~= self.last_chapter and self:isChapterComplete(ctx, self.last_chapter_idx) then
        self:enqueueChapter(self.last_chapter)
    end

    if new_idx then Progress.record(self.coverage, new_ch, pageno) end

    self.last_chapter = new_ch
    self.last_chapter_idx = new_idx

    if self.scrobble_last_on_end and self.total_pages > 0 and pageno >= self.total_pages then
        if new_idx == #ctx.chapters and self:isChapterComplete(ctx, new_idx) then
            self:enqueueChapter(new_ch)
        end
    end
end

function Dango:onPosUpdate(_, pageno)
    if not pageno and self.ui and self.ui.document and self.ui.document.getCurrentPage then
        pageno = self.ui.document:getCurrentPage()
    end
    self:onPageUpdate(pageno)
end

function Dango:onDocumentRerendered()
    -- EPUB page boundaries change with fonts, margins and orientation. Coverage
    -- from a different pagination cannot demonstrate that these pages were read.
    self.doc_context, self.coverage, self.current_page = nil, nil, nil
    self.last_chapter, self.last_chapter_idx = nil, nil
end

function Dango:onEndOfBook()
    if not self.enabled or not self.scrobble_last_on_end then
        return
    end
    if self:currentDocumentExcluded() then return end
    local ctx = self:ensureBookContext()
    if not ctx then
        return
    end
    if #ctx.chapters > 0 then
        local final_ch = ctx.chapters[#ctx.chapters]
        if final_ch and self:isChapterComplete(ctx, #ctx.chapters) then
            self:enqueueChapter(final_ch.chapter)
        end
    end
end

function Dango:cancelScheduledFlush()
    if self.flush_timer and UIManager.unschedule then
        UIManager:unschedule(self.flush_timer)
    end
    self.flush_timer = nil
    self.flush_scheduled = false
end

function Dango:onCloseDocument()
    self:cancelScheduledFlush()
    if self.ui and self.ui.doc_settings and self.coverage then
        self.ui.doc_settings:saveSetting("dango_page_coverage", self.coverage)
        self.ui.doc_settings:flush()
    end
    self:reloadSettings()
    if self.enabled and self.auto_sync and self:nextSendableEntry() and self:isConfigured() and self:isNetworkConnected() then
        self:flushQueue(true)
    end
    self.doc_context = nil
    self.last_chapter = nil
    self.last_chapter_idx = nil
    self.total_pages = 0
    self.coverage, self.current_page = nil, nil
end

function Dango:onNetworkConnected()
    self:reloadSettings()
    if self.enabled and self.auto_sync and #self.queue > 0 and self:isConfigured() then
        self:scheduleFlush(2.0)
    end
end

function Dango:scheduleFlush(delay, manual, debounce)
    self.flush_manual = self.flush_manual or manual
    if debounce and self.flush_scheduled then
        self:cancelScheduledFlush()
    elseif self.flush_scheduled then
        return
    end
    self.flush_scheduled = true
    local timer_fn
    timer_fn = function()
        if self.flush_timer == timer_fn then
            self.flush_timer = nil
            self.flush_scheduled = false
        end
        local explicit = self.flush_manual
        self.flush_manual = nil
        self:flushQueue(true, explicit)
    end
    self.flush_timer = timer_fn
    UIManager:scheduleIn(delay or 0.5, timer_fn)
end

local function origin(url)
    local parsed = urlutil.parse(url)
    if not parsed or not parsed.host or parsed.user or parsed.password or parsed.userinfo then return nil end
    local scheme = (parsed.scheme or ""):lower()
    if scheme ~= "http" and scheme ~= "https" then return nil end
    local port = tonumber(parsed.port or (scheme == "https" and 443 or 80))
    if not port then return nil end
    return scheme .. "://" .. parsed.host:lower() .. ":" .. tostring(port)
end

function Dango:httpRequest(method, url, body_str, opts)
    local allowed_origin = origin(url)
    if not allowed_origin then return false, nil, "Invalid Dango HTTP/HTTPS URL" end
    local response_chunks = {}
    local headers = {
        ["Accept"] = "application/json",
        ["User-Agent"] = "Kodango/0.1.0",
    }
    if not (opts and opts.skip_auth) and self.api_token ~= "" then
        headers["Authorization"] = "Bearer " .. self.api_token
    end
    local source
    if body_str then
        headers["Content-Type"] = "application/json"
        headers["Content-Length"] = tostring(#body_str)
        source = ltn12.source.string(body_str)
    end

    local function do_req(target_url)
        response_chunks = {}
        if body_str then
            source = ltn12.source.string(body_str)
        end
        local req = {
            url = target_url,
            method = method,
            headers = headers,
            source = source,
            sink = function(chunk)
                if chunk then
                    self.response_bytes = self.response_bytes + #chunk
                    if self.response_bytes > 262144 then return nil, "Dango response is too large" end
                    response_chunks[#response_chunks + 1] = chunk
                end
                return 1
            end,
            redirect = false,
        }
        local transport = http
        if target_url:lower():match("^https://") then
            transport = https
            req.protocol = "any"
            req.options = "all"
        end
        self.response_bytes = 0
        socketutil:set_timeout(5, 12)
        local ok, code, resp_headers, status = pcall(function()
            return socket.skip(1, transport.request(req))
        end)
        socketutil:reset_timeout()
        return ok, code, resp_headers, status
    end

    for hop = 0, 3 do
        local req_ok, code, resp_headers, status = do_req(url)
        if not req_ok then return false, nil, tostring(code) end
        local status_code = tonumber(code)
        if not status_code then return false, nil, tostring(status or code or "network error") end
        if status_code == 301 or status_code == 302 or status_code == 307 or status_code == 308 then
            local location = resp_headers and (resp_headers.location or resp_headers.Location)
            if not location or hop == 3 then return false, status_code, "Missing or excessive Dango redirects" end
            local next_url = urlutil.absolute(url, location)
            if origin(next_url) ~= allowed_origin then
                return false, status_code, "Refused redirect outside the configured Dango origin; configure its final URL"
            end
            url = next_url
        else
            return status_code >= 200 and status_code < 300, status_code, table.concat(response_chunks)
        end
    end
end

function Dango:postScrobble(payload)
    local url = build_scrobble_endpoint(self.server_url)
    local ok, code, body = self:httpRequest("POST", url, json.encode(payload))
    if not ok then return false, code, body end
    local decoded, result = pcall(json.decode, body)
    if not decoded or type(result) ~= "table" or (result.status ~= "queued" and result.status ~= "unchanged") then
        return false, code, "Dango did not confirm full queue acceptance: " .. tostring(body)
    end
    return true, code, body
end

function Dango:testConnection()
    self:reloadSettings()
    if not self:isConfigured() then
        UIManager:show(InfoMessage:new{
            text = _("Configure Server URL and API Token first."),
        })
        return
    end
    local url = base_server_url(self.server_url) .. "/api/v1/auth/me"
    local ok, status_code, detail = self:httpRequest("GET", url, nil)
    if ok then
        self.last_error = ""
        self:saveSettings()
        UIManager:show(InfoMessage:new{
            text = string.format(_("Connected to Dango (HTTP %d).\n%s"), status_code, detail or ""),
            timeout = 4,
        })
    else
        local err_msg = status_code and string.format("HTTP %d: %s", status_code, detail or "") or tostring(detail)
        self.last_error = err_msg
        self:saveSettings()
        UIManager:show(InfoMessage:new{
            text = string.format(_("Dango connection failed:\n%s"), err_msg),
        })
    end
end

function Dango:flushQueue(silent, manual)
    self:reloadSettings()
    manual = manual or not silent
    if self.is_flushing then
        return 0, #self.queue
    end
    if #self.queue == 0 then
        if not silent then
            UIManager:show(InfoMessage:new{
                text = _("Dango queue is empty."),
                timeout = 2,
            })
        end
        return 0, 0
    end
    if not self:nextSendableEntry() then
        local rejected_idx, rejected_entry = self:firstRejectedEntry()
        if rejected_entry then
            local err = rejected_entry.last_error or (self.last_error ~= "" and self.last_error) or _("Chapter needs manual correction or retry")
            if not silent then
                UIManager:show(InfoMessage:new{
                    text = string.format(_("Sent %d, %d still queued.\nLast error: %s"), 0, #self.queue, err),
                    timeout = 5,
                })
            end
            return 0, #self.queue
        end
        if not silent then
            UIManager:show(InfoMessage:new{ text = _("All queued chapters are excluded. Allow their work or folder to resume syncing.") })
        end
        return 0, #self.queue
    end
    if not self:isConfigured() then
        if not silent then
            UIManager:show(InfoMessage:new{
                text = _("Configure Dango Server URL and API Token first."),
            })
        end
        return 0, #self.queue
    end
    if silent and (not self:isNetworkConnected() or (not self.enabled and not manual)) then
        return 0, #self.queue
    end
    if not manual and os.time() < self.next_retry_at then
        self:scheduleFlush(self.next_retry_at - os.time())
        return 0, #self.queue
    end

    self.is_flushing = true
    local sent = 0
    local last_error
    local transient_error = false
    local attempted = 0

    local ran, unexpected = pcall(function()
        while #self.queue > 0 and attempted < (silent and 1 or 3) do
            local entry_index, entry = self:nextSendableEntry()
            if not entry then break end
            attempted = attempted + 1
            local called, ok, status_code, detail = pcall(self.postScrobble, self, entry.payload)
            if not called then ok, status_code, detail = false, nil, tostring(ok) end
            if ok then
                table.remove(self.queue, entry_index)
                sent = sent + 1
                self.last_error = ""
                self.last_sync_at = os.time()
                self.next_retry_at, self.retry_count = 0, 0
                self:saveSettings()
            elseif status_code == 400 or status_code == 422 then
                logger.warn("Dango: retaining rejected payload (HTTP", status_code, "):", detail)
                last_error = string.format("HTTP %d: %s", status_code, detail or ""):sub(1, 2048)
                entry.rejected, entry.last_error = true, last_error
                self.last_error = last_error
                self:saveSettings()
            else
                transient_error = true
                last_error = (status_code and string.format("HTTP %d: %s", status_code, detail or "") or tostring(detail)):sub(1, 2048)
                self.last_error = last_error
                self.retry_count = math.min(self.retry_count + 1, 6)
                self.next_retry_at = os.time() + math.min(300, 5 * 2 ^ self.retry_count)
                self:saveSettings()
                logger.info("Dango: sync deferred (", last_error, "), remaining:", #self.queue)
                break
            end
        end
    end)

    self.is_flushing = false
    if not ran then
        transient_error = true
        last_error = tostring(unexpected)
        self.last_error = last_error
        logger.warn("Dango: queue persistence failed:", last_error)
    end
    local next_entry = select(2, self:nextSendableEntry())
    local rejected_idx, rejected_entry = self:firstRejectedEntry()
    if ran and #self.queue > 0 and self.last_error == "" and rejected_entry then
        self.last_error = last_error or rejected_entry.last_error or _("Chapter needs manual correction or retry")
        pcall(self.saveSettings, self)
    end
    if ran and next_entry and (manual or (self.enabled and self.auto_sync)) then
        local delay = transient_error and math.max(1, self.next_retry_at - os.time()) or 0.25
        self:scheduleFlush(delay, not transient_error and manual)
    end

    if not silent then
        local msg
        if #self.queue == 0 then
            msg = string.format(_("Dango sync complete: %d sent."), sent)
        elseif not next_entry and not rejected_entry then
            msg = string.format(_("Sent %d. Remaining chapters are paused by exclusions."), sent)
        elseif last_error or rejected_entry then
            local err = last_error or (rejected_entry and rejected_entry.last_error) or (self.last_error ~= "" and self.last_error) or "unreachable"
            msg = string.format(_("Sent %d, %d still queued.\nLast error: %s"), sent, #self.queue, err)
        else
            msg = string.format(_("Sent %d, %d still queued."), sent, #self.queue)
        end
        UIManager:show(InfoMessage:new{
            text = msg,
            timeout = 5,
        })
    end

    return sent, #self.queue
end

function Dango:pairWithPin(server_url, raw_pin, device_name)
    local cleaned_url = normalize_server_url(server_url or "")
    local base_url = base_server_url(cleaned_url)
    if cleaned_url == "" or origin(base_url) == nil then
        return false, _("Enter a valid Dango Server URL (http:// or https://).")
    end
    local pin = normalize_pin(raw_pin or "")
    if not pin then
        return false, _("Enter the 6-digit pairing PIN from Dango.")
    end
    local label = trim(device_name or "")
    if label == "" then
        label = "KOReader"
    end
    local claim_url = base_url .. "/api/v1/auth/pin/claim"
    local body_json = json.encode({ pin = pin, name = label })
    local ok, status_code, body = self:httpRequest("POST", claim_url, body_json, { skip_auth = true })
    local decoded, result = pcall(json.decode, body or "")
    if not ok then
        local detail = (decoded and type(result) == "table" and type(result.error) == "string" and result.error) or tostring(body or "")
        local err_msg = status_code and string.format("HTTP %d: %s", status_code, detail) or detail
        return false, err_msg
    end
    if not decoded or type(result) ~= "table" or type(result.token) ~= "string" or trim(result.token) == "" then
        return false, _("Dango did not return an API token.")
    end
    self:reloadSettings()
    self.server_url = cleaned_url
    self.api_token = trim(result.token)
    self.last_error = ""
    self.next_retry_at, self.retry_count = 0, 0
    self:saveSettings()
    if self.enabled and self.auto_sync and self:nextSendableEntry() and self:isNetworkConnected() then
        self:scheduleFlush(0.5)
    end
    return true, result
end

function Dango:showPinPairDialog(prefill_url)
    self:reloadSettings()
    local dialog
    dialog = MultiInputDialog:new{
        title = _("Pair with Dango via PIN"),
        fields = {
            {
                text = (prefill_url and prefill_url ~= "") and prefill_url or self.server_url,
                hint = _("Server URL (e.g. https://dango.example.com)"),
            },
            {
                text = "",
                hint = _("6-digit Pairing PIN (e.g. 123456)"),
            },
            {
                text = "KOReader",
                hint = _("Device name (optional, e.g. KOReader)"),
            },
        },
        buttons = {
            {
                {
                    text = _("Cancel"),
                    id = "close",
                    callback = function()
                        UIManager:close(dialog)
                    end,
                },
                {
                    text = _("Pair"),
                    is_default = true,
                    callback = function()
                        local fields = dialog:getFields()
                        local ok, res = self:pairWithPin(fields[1], fields[2], fields[3])
                        if ok then
                            UIManager:close(dialog)
                            local msg
                            if type(res.username) == "string" and res.username ~= "" then
                                msg = string.format(_("Paired with Dango (%s) as %s."), res.username, res.name or "KOReader")
                            else
                                msg = string.format(_("Paired with Dango as %s."), res.name or "KOReader")
                            end
                            UIManager:show(InfoMessage:new{
                                text = msg,
                                timeout = 4,
                            })
                        else
                            UIManager:show(InfoMessage:new{
                                text = string.format(_("Dango PIN pairing failed:\n%s"), tostring(res)),
                            })
                        end
                    end,
                },
            },
        },
    }
    UIManager:show(dialog)
    dialog:onShowKeyboard()
end

function Dango:showSettingsDialog()
    self:reloadSettings()
    local dialog
    dialog = MultiInputDialog:new{
        title = _("Dango Server Settings"),
        fields = {
            {
                text = self.server_url,
                hint = _("Server URL (e.g. https://dango.example.com)"),
            },
            {
                text = self.api_token,
                hint = _("Personal API Token (dango_tok_...)"),
                text_type = "password",
            },
        },
        buttons = {
            {
                {
                    text = _("Cancel"),
                    id = "close",
                    callback = function()
                        UIManager:close(dialog)
                    end,
                },
                {
                    text = _("Pair with PIN"),
                    callback = function()
                        local fields = dialog:getFields()
                        UIManager:close(dialog)
                        self:showPinPairDialog(normalize_server_url(fields[1] or ""))
                    end,
                },
                {
                    text = _("Save"),
                    is_default = true,
                    callback = function()
                        local fields = dialog:getFields()
                        self:reloadSettings()
                        self.server_url = normalize_server_url(fields[1] or "")
                        self.api_token = trim(fields[2] or "")
                        self:saveSettings()
                        UIManager:close(dialog)
                        UIManager:show(InfoMessage:new{
                            text = _("Dango settings saved."),
                            timeout = 2,
                        })
                    end,
                },
            },
        },
    }
    UIManager:show(dialog)
    dialog:onShowKeyboard()
end

function Dango:showCurrentBookStatus()
    self:reloadSettings()
    local ctx = self:ensureBookContext()
    if not ctx then
        UIManager:show(InfoMessage:new{
            text = _("Open a book to inspect detected Dango metadata."),
        })
        return
    end
    local page = self:currentPage() or 0
    local cur_ch = self:resolveChapterAtPage(ctx, page)
    local last_sync_str = self.last_sync_at and self.last_sync_at > 0 and os.date("%Y-%m-%d %H:%M:%S", self.last_sync_at) or "-"
    local text = table.concat({
        string.format(_("Title: %s"), ctx.title ~= "" and ctx.title or _("(missing)")),
        string.format(_("Excluded from sync: %s"), self:currentDocumentExcluded() and _("Yes") or _("No")),
        string.format(_("Type: %s"), ctx.media_type),
        string.format(_("Volume: %s"), ctx.volume and tostring(ctx.volume) or _("-")),
        string.format(_("AniList ID: %s"), ctx.identifiers.anilist_id and tostring(ctx.identifiers.anilist_id) or _("-")),
        string.format(_("MAL ID: %s"), ctx.identifiers.mal_id and tostring(ctx.identifiers.mal_id) or _("-")),
        string.format(_("Source: %s"), ctx.source),
        string.format(_("Indexed chapters: %d"), #ctx.chapters),
        string.format(_("Current page / chapter: %d / %s"), page, cur_ch and tostring(cur_ch) or _("-")),
        string.format(_("Last queued chapter: %s"), self:getLastScrobbledChapter() and tostring(self:getLastScrobbledChapter()) or _("-")),
        string.format(_("Queued offline items: %d"), #self.queue),
        string.format(_("Last sync: %s"), last_sync_str),
        string.format(_("Last error: %s"), (self.last_error and self.last_error ~= "") and self.last_error or _("-")),
    }, "\n")
    UIManager:show(InfoMessage:new{
        text = text,
    })
end

function Dango:addToMainMenu(menu_items)
    menu_items.dango = {
        text = _("Kodango"),
        sorting_hint = "tools",
        sub_item_table = {
            {
                text_func = function()
                    self:reloadSettings()
                    return string.format(_("Sync queue now (%d pending)"), #self.queue)
                end,
                callback = function()
                    self:flushQueue(false)
                end,
            },
            {
                text = _("Retry retained rejected chapters"),
                callback = function()
                    self:reloadSettings()
                    for _, entry in ipairs(self.queue) do entry.rejected, entry.last_error = nil, nil end
                    self.next_retry_at, self.retry_count = 0, 0
                    self:saveSettings()
                    self:flushQueue(false)
                end,
            },
            {
                text = _("Test Dango connection"),
                callback = function()
                    self:testConnection()
                end,
            },
            {
                text = _("Scrobble current chapter now"),
                enabled_func = function()
                    return self.ui and self.ui.document ~= nil
                end,
                callback = function()
                    self:reloadSettings()
                    if self:currentDocumentExcluded() then
                        UIManager:show(InfoMessage:new{ text = _("This document is excluded. Allow its work or folder before syncing.") })
                        return
                    end
                    local ctx = self:ensureBookContext()
                    local page = self:currentPage() or 0
                    local ch = ctx and self:resolveChapterAtPage(ctx, page)
                    if not ch then
                        UIManager:show(InfoMessage:new{
                            text = _("No chapter detected at current page."),
                            timeout = 3,
                        })
                        return
                    end
                    self:enqueueChapter(ch, true)
                    self:flushQueue(false)
                end,
            },
            {
                text = _("Pair with PIN"),
                keep_menu_open = true,
                callback = function()
                    self:showPinPairDialog()
                end,
            },
            {
                text = _("Server & API token"),
                keep_menu_open = true,
                callback = function()
                    self:showSettingsDialog()
                end,
            },
            {
                text = _("Current book status"),
                enabled_func = function()
                    return self.ui and self.ui.document ~= nil
                end,
                callback = function()
                    self:showCurrentBookStatus()
                end,
            },
            {
                text = _("Exclusions"),
                sub_item_table_func = function() return self:exclusionMenuItems() end,
            },
            {
                text = _("Enabled"),
                checked_func = function()
                    self:reloadSettings()
                    return self.enabled
                end,
                callback = function()
                    self:reloadSettings()
                    self.enabled = not self.enabled
                    self:saveSettings()
                end,
            },
            {
                text = _("Auto-sync when online"),
                checked_func = function()
                    self:reloadSettings()
                    return self.auto_sync
                end,
                callback = function()
                    self:reloadSettings()
                    self.auto_sync = not self.auto_sync
                    self:saveSettings()
                end,
            },
            {
                text = _("Scrobble final chapter on book end"),
                checked_func = function()
                    self:reloadSettings()
                    return self.scrobble_last_on_end
                end,
                callback = function()
                    self:reloadSettings()
                    self.scrobble_last_on_end = not self.scrobble_last_on_end
                    self:saveSettings()
                end,
            },
            {
                text = _("Clear pending queue"),
                enabled_func = function()
                    self:reloadSettings()
                    return #self.queue > 0
                end,
                callback = function()
                    self:reloadSettings()
                    self.queue = {}
                    self.last_error = ""
                    self.next_retry_at, self.retry_count = 0, 0
                    self:saveSettings()
                    UIManager:show(InfoMessage:new{
                        text = _("Dango queue cleared."),
                        timeout = 2,
                    })
                end,
            },
        },
    }
end

return Dango
