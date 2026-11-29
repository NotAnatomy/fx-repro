-- FIXTURE ONLY. Made-up resource for fx-repro tests. Not a real FiveM script.
-- Every manifest syntax fx-repro must read without running Lua.
fx_version "cerulean"
games { 'gta5' }

description 'Mentions dependency "fixture-in-a-string" -- not a call, not a comment'

-- dependency 'fixture-line-commented'
--[[
dependency 'fixture-block-commented'
]]
--[==[
  dependencies { 'fixture-level-commented' } ]] still inside the comment
]==]

dependency("fixture-base")              -- parentheses, double quotes
dependency [[fixture-legacy]]           -- long-bracket string
dependencies({
    'fixture-needs-base';               -- semicolon separator
    "fixture-virtual-db",               -- satisfied by fixture-provider (provide)
    note = 'keyed fields are not dependencies',
})
dependency 'yarn' dependency 'chat'     -- two statements on one line; both ship with FXServer

dependencies {
    '/server:5848',                     -- server constraints, not resources
    '/onesync',
}

-- The second argument is stored as "dependency_extra", not as a dependency.
dependency 'fixture-nested-top' { 'fixture-chained-extra' }

-- FXServer stores this under "dependencies" and never reads it.
dependencies 'fixture-ignored-single-string'
