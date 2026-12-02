local root = assert(arg[1], "plugin directory argument required")
package.path = root .. "/?.lua;" .. package.path
local Exclusions = require("dango_exclusions")
local function check(condition, message) assert(condition, message or "assertion failed") end
local count = 0
local function test(name, fn)
    local ok, err = pcall(fn)
    if not ok then error("FAIL " .. name .. ": " .. tostring(err), 0) end
    count = count + 1; print("PASS " .. name)
end
local function clone(value)
    if type(value) ~= "table" then return value end
    local result = {}; for key, entry in pairs(value) do result[key] = clone(entry) end; return result
end
local disk, messages, tasks, context, metadata_reads, fail_save
package.preload["datastorage"] = function() return { getSettingsDir = function() return "/settings" end } end
package.preload["luasettings"] = function() return { open = function()
    local settings = { data = clone(disk) }
    function settings:readSetting(key, default)
        local value = self.data[key]; if value == nil then return default end; return value
    end
    function settings:saveSetting(key, value) self.data[key] = value end
    function settings:flush() if fail_save then error("disk unavailable") end; disk = clone(self.data) end
    return settings
end } end
package.preload["ui/widget/container/widgetcontainer"] = function() return { extend = function(_, obj) return obj end } end
for _, name in ipairs({ "ui/widget/infomessage", "ui/widget/multiinputdialog" }) do
    package.preload[name] = function() return { new = function(_, obj)
        function obj:onShowKeyboard() end
        function obj:getFields() return { self.fields[1].text } end
        return obj
    end } end
end
package.preload["ui/uimanager"] = function() return {
    show = function(_, obj) messages[#messages + 1] = obj end,
    close = function() end,
    scheduleIn = function(_, delay, fn) tasks[#tasks + 1] = { delay = delay, run = fn } end,
} end
package.preload["gettext"] = function() return function(value) return value end end
package.preload["ui/network/manager"] = function() return { isConnected = function() return true end } end
package.preload["logger"] = function() return { info = function() end, warn = function() end } end
for _, name in ipairs({ "socket.http", "ssl.https", "json", "ltn12", "socket", "socketutil", "socket.url" }) do
    package.preload[name] = function() return {} end
end
package.preload["dango_metadata"] = function() return { resolve_document_context = function()
    metadata_reads = metadata_reads + 1; return clone(context)
end } end
local Dango = dofile(root .. "/main.lua")
local function world()
    disk = { server_url = "https://fixture.test", api_token = "fixture", auto_sync = false, queue = {} }
    messages, tasks, metadata_reads, fail_save = {}, {}, 0, false
    context = { title = "Fixture", media_type = "manga", identifiers = { anilist_id = 123 }, chapters = {} }
    local function instance()
        local obj = setmetatable({ ui = {
            document = { file = "/books/Private/ch1.cbz", getPageCount = function() return 4 end },
            doc_settings = { readSetting = function() end, saveSetting = function() end, flush = function() end },
        } }, { __index = Dango })
        obj:init(); return obj
    end
    return instance(), instance
end
local function exclude_work(d)
    d:exclusionMenuItems()[1].callback()
end
local function queued(path, title, id)
    return { document_path = path, payload = { title = title or "Fixture", media_type = "manga",
        identifiers = { anilist_id = id or 123 }, chapter = 1 } }
end

test("folder rules normalize paths and require component boundaries", function()
    check(Exclusions.folder_match("/books/Private/a/../b.cbz", "/books//Private/./"))
    check(not Exclusions.folder_match("/books/Private-copy/b.cbz", "/books/Private"))
    check(not Exclusions.folder_match("/books/Private/../public.cbz", "/books/Private"))
    check(Exclusions.folder_match("/books/a.cbz", "/"))
    check(not Exclusions.normalize_path("relative/Private"))
    check(not Exclusions.normalize_path("/../../Private"))
    check(Exclusions.parent("/a.cbz") == "/")
end)
test("work IDs cross filenames, languages and volumes without crossing media types", function()
    local rule = Exclusions.work_rule({ title = "Obra", media_type = "manga", identifiers = { mal_id = 12 } }, "/a.cbz")
    check(Exclusions.work_match(rule, { title = "Work volume 2", media_type = "manga", identifiers = { mal_id = "12.0" } }, "/b.cbz"))
    check(not Exclusions.work_match(rule, { title = "Obra", media_type = "novel", identifiers = { mal_id = 12 } }, "/b.cbz"))
    check(not Exclusions.work_match(rule, { title = "Obra", media_type = "manga", identifiers = { mal_id = 99 } }, "/b.cbz"))
end)
test("conflicting IDs cannot be overridden by another matching ID or title", function()
    local rule = Exclusions.work_rule({ title = "Work", identifiers = { mal_id = 1, anilist_id = 2 } })
    check(not Exclusions.work_match(rule, { title = "Work", identifiers = { mal_id = 99, anilist_id = 2 } }))
    check(not Exclusions.work_match(rule, { title = "Work", identifiers = {} }))
    check(not Exclusions.work_match(rule, { title = "Work", identifiers = { anilist_id = 3 } }))
end)
test("works without IDs use exact normalized titles and retain original file identity", function()
    local rule = Exclusions.work_rule({ title = "  A  work  " }, "/original.cbz")
    check(Exclusions.work_match(rule, { title = "A work" }, "/next.cbz"))
    check(not Exclusions.work_match(rule, { title = "A work sequel" }, "/next.cbz"))
    check(Exclusions.work_match(rule, nil, "/original.cbz"))
end)
test("folder exclusions persist across restart and reject duplicates or relative paths", function()
    local d, instance = world()
    check(d:addExcludedFolder("/books/Private/")); check(d:addExcludedFolder("/books//Private"))
    check(not d:addExcludedFolder("books/Private")); check(#disk.exclusions.folders == 1)
    check(instance():currentDocumentExcluded() == "folder")
end)
test("excluded folder blocks automatic, manual and final chapter before metadata or watermark", function()
    local d = world(); d:addExcludedFolder("/books/Private")
    check(not d:enqueueChapter(1, true)); d:onReaderReady(); d:onPageUpdate(4); d:onEndOfBook()
    check(#disk.queue == 0 and metadata_reads == 0)
end)
test("work exclusion survives restart and excludes later volumes by ID", function()
    local d, instance = world(); exclude_work(d); check(#disk.exclusions.works == 1)
    local restarted = instance(); restarted.ui.document.file = "/elsewhere/volume2.epub"
    context.title = "Translated title"
    check(restarted:currentDocumentExcluded() == "work"); check(not restarted:enqueueChapter(2, true))
    check(#disk.queue == 0)
end)
test("pending excluded work is held while unrelated chapters still dispatch", function()
    local d = world(); exclude_work(d)
    disk.queue = { queued("/books/Private/ch1.cbz"), queued("/public/unrelated.cbz", "Other", 456) }
    local writes = 0
    d.postScrobble = function(_, payload) writes = writes + 1; check(payload.identifiers.anilist_id == 456); return true end
    local sent, pending = d:flushQueue(false)
    check(sent == 1 and pending == 1 and writes == 1 and #disk.queue == 1 and #tasks == 0)
    check(messages[#messages].text:find("paused by exclusions", 1, true))
end)
test("all-excluded queue does not send, consume retries, delete items or reschedule", function()
    local d = world(); d:addExcludedFolder("/books/Private")
    disk.queue = { queued("/books/Private/ch1.cbz") }; disk.auto_sync = true
    d.postScrobble = function() error("excluded request reached transport") end
    local sent, pending = d:flushQueue(false)
    check(sent == 0 and pending == 1 and #disk.queue == 1 and #tasks == 0 and d.retry_count == 0)
    check(messages[#messages].text:find("All queued chapters are excluded", 1, true))
end)
test("legacy queued work without document path can still be excluded by ID", function()
    local d = world(); exclude_work(d); disk.queue = { queued(nil, "Translated fixture") }
    check(d:flushQueue(true) == 0 and #disk.queue == 1)
end)
test("removing a work exclusion resumes its original durable queue after restart", function()
    local d, instance = world(); exclude_work(d); disk.queue = { queued("/books/Private/ch1.cbz") }
    local restarted = instance(); restarted:exclusionMenuItems()[4].callback()
    check(#disk.exclusions.works == 0)
    restarted.postScrobble = function() return true end
    check(restarted:flushQueue(false) == 1 and #disk.queue == 0)
end)
test("folder removal leaves nested exclusions active and keeps unrelated rules", function()
    local d = world(); d:addExcludedFolder("/books"); d:addExcludedFolder("/books/Private")
    local items = d:exclusionMenuItems(); items[4].callback()
    check(#disk.exclusions.folders == 1 and disk.exclusions.folders[1] == "/books/Private")
    check(d:currentDocumentExcluded() == "folder")
    d.ui.document.file = "/books/Public/ch1.cbz"; check(not d:currentDocumentExcluded())
end)
test("main menu exposes dynamic exclusions and manual action explains blocked document", function()
    local d = world(); d:addExcludedFolder("/books/Private")
    local menus = {}; d:addToMainMenu(menus)
    local found = false
    for _, item in ipairs(menus.dango.sub_item_table) do
        if item.text == "Exclusions" then found = type(item.sub_item_table_func()) == "table" end
        if item.text == "Scrobble current chapter now" then item.callback() end
    end
    check(found and #disk.queue == 0 and messages[#messages].text:find("excluded", 1, true))
end)
test("folder dialog saves user path without changing connection settings", function()
    local d = world(); d:showExcludedFolderDialog()
    local dialog = messages[#messages]; dialog.fields[1].text = "/books/Private"
    dialog.buttons[1][2].callback()
    check(d:currentDocumentExcluded() == "folder" and disk.api_token == "fixture")
end)
test("exclusion persistence failure never reports a successful durable rule", function()
    local d, instance = world(); fail_save = true
    check(not pcall(d.addExcludedFolder, d, "/books/Private"))
    fail_save = false; check(not instance():currentDocumentExcluded())
end)

test("current folder action uses the reader's document and toggles without a path dialog", function()
    local d = world(); d.ui.file_chooser = { path = "/old-browser-folder" }
    local action = d:exclusionMenuItems()[2]
    check(action.enabled_func() and action.text_func():find("/books/Private", 1, true))
    action.callback()
    check(disk.exclusions.folders[1] == "/books/Private" and #disk.exclusions.folders == 1)
    check(not messages[#messages].fields, "quick action opened the path editor")
    check(action.text_func():find("Allow current folder", 1, true))
    action.callback()
    check(#disk.exclusions.folders == 0 and not d:currentDocumentExcluded())
end)

test("file browser excludes the visible folder and keeps it after restart", function()
    local d, instance = world(); d.ui.document = nil
    d.ui.file_chooser = { path = "/books/Private/Subfolder" }
    local action = d:exclusionMenuItems()[2]
    check(action.enabled_func()); action.callback()
    check(disk.exclusions.folders[1] == "/books/Private/Subfolder")
    local reopened = instance(); reopened.ui.document.file = "/books/Private/Subfolder/next.cbz"
    check(reopened:currentDocumentExcluded() == "folder")
    reopened.ui.document.file = "/books/Private/other.cbz"
    check(not reopened:currentDocumentExcluded() and metadata_reads == 0)
end)

test("folder action follows navigation instead of capturing a stale directory", function()
    local d = world(); d.ui.document = nil; d.ui.file_chooser = { path = "/books/A" }
    local action = d:exclusionMenuItems()[2]
    d.ui.file_chooser.path = "/books/B"
    check(action.text_func():find("/books/B", 1, true)); action.callback()
    check(#disk.exclusions.folders == 1 and disk.exclusions.folders[1] == "/books/B")
end)

test("context actions are disabled when no document or browser folder is available", function()
    local d = world(); d.ui = {}
    local items = d:exclusionMenuItems()
    check(not items[1].enabled_func() and not items[2].enabled_func())
    check(not d:toggleCurrentFolderExclusion() and not d:toggleCurrentWorkExclusion())
    check(not disk.exclusions and metadata_reads == 0)
end)

test("work action displays the open work and can resume its queued chapters", function()
    local d = world(); local action = d:exclusionMenuItems()[1]
    check(action.text_func() == "Exclude current work: Fixture")
    action.callback(); disk.queue = { queued("/books/Private/ch1.cbz") }
    check(action.text_func() == "Allow current work: Fixture")
    check(d:flushQueue(true) == 0 and #disk.queue == 1)
    action.callback()
    d.postScrobble = function() return true end
    check(d:flushQueue(false) == 1 and #disk.queue == 0)
end)

test("allow current work recognizes another volume through its catalog ID", function()
    local d = world(); exclude_work(d)
    d.ui.document.file = "/other/volume-two.epub"; d.doc_context = nil; context.title = "Translated second volume"
    local action = d:exclusionMenuItems()[1]
    check(action.text_func() == "Allow current work: Translated second volume")
    action.callback()
    check(#disk.exclusions.works == 0 and not d:currentDocumentExcluded())
end)

test("removing current folder's own rule explains a remaining ancestor rule", function()
    local d = world(); d:addExcludedFolder("/books")
    d:toggleCurrentFolderExclusion(); check(#disk.exclusions.folders == 2)
    d:toggleCurrentFolderExclusion()
    check(#disk.exclusions.folders == 1 and d:currentDocumentExcluded() == "folder")
    check(messages[#messages].text:find("Still excluded by parent folder: /books", 1, true))
end)

test("allowing current work does not silently remove a folder exclusion", function()
    local d = world(); exclude_work(d); d:addExcludedFolder("/books/Private")
    d:toggleCurrentWorkExclusion()
    check(#disk.exclusions.works == 0 and #disk.exclusions.folders == 1)
    check(messages[#messages].text:find("Still excluded by folder: /books/Private", 1, true))
end)

test("manual path editor remains optional and proposes the browser's visible folder", function()
    local d = world(); d.ui.document = nil; d.ui.file_chooser = { path = "/books/Browser" }
    local action = d:exclusionMenuItems()[3]
    check(action.text == "Exclude another folder..."); action.callback()
    check(messages[#messages].fields[1].text == "/books/Browser")
    check(not disk.exclusions, "opening the editor changed exclusions")
end)
print(string.format("%d/%d exclusion regressions passed (%s)", count, count, _VERSION))
