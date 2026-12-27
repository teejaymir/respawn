-- The theme folder (THEME_DIR) holds several themes now, one per subfolder, and Admin → Darstellung
-- chooses the active one (site_settings key theme.active, value = folder name; no row = built-in
-- look). The former on/off switch is replaced by that choice and removed. A theme that lay directly
-- in THEME_DIR is not used any more, so every system starts with the built-in look until its files
-- are moved into a subfolder and chosen.
DELETE FROM site_settings WHERE key = 'theme.folder_enabled';
