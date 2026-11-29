-- FIXTURE ONLY. Made-up resource for fx-repro tests. Not a real FiveM script.
-- Deliberately malformed: the description string below never closes.
-- fx-repro must warn and keep scanning, keeping what it read before the error.
fx_version 'cerulean'
game 'gta5'

dependency 'fixture-base'
description 'this string never ends
dependency 'fixture-after-the-error'
