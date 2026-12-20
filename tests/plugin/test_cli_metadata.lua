local metadata = dofile(assert(arg[1], "metadata module path required"))
local source = assert(io.open(assert(arg[2], "metadata fixture path required"), "rb"))
local xml = source:read("*a")
source:close()
local parser = assert(metadata[arg[3]], "metadata parser required")
local result = assert(parser(xml), "metadata was not recognized")
assert(result.title == "Complete title 日本語", "series title was not preserved")
assert(result.media_type == "novel", "reading media type was not recognized")
assert(result.volume == 6, "volume was not preserved")
assert(result.identifiers.mal_id == 129988, "MAL reading ID was not preserved")
assert(result.identifiers.anilist_id == 133484, "AniList reading ID was not preserved")
if arg[3] == "parse_comicinfo_xml" then
    assert(#result.chapters == 3, "CBZ chapters were not recognized")
    local expected_pages = arg[4] == "fractional" and { 3, 4, 5 } or { 1, 2, 3 }
    if arg[4] == "fractional" then
        assert(xml:find('Bookmark="Chapter 1.5"', 1, true), "fractional navigation bookmark was omitted")
        assert(xml:find('Bookmark="Chapter 1.6"', 1, true), "second fractional navigation bookmark was omitted")
    end
    for index, chapter in ipairs({ 1, 2, 10 }) do
        assert(result.chapters[index].chapter == chapter, "CBZ chapter order changed")
        assert(result.chapters[index].page == expected_pages[index], "CBZ page indices were not converted")
    end
end
print("PASS native CLI metadata matches the plugin parser")
