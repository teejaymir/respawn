-- The theme can only be changed through the theme folder (THEME_DIR) any more, and the card of
-- that folder moved to Admin → Darstellung. Remove what belonged to the former page Admin → Theme:
-- the published and the draft values of the colour, font and size form, and assignments of its
-- permission "site.theme" (the card is covered by "site.manage" now, so nobody gains a right).
-- The switch of the theme folder (theme.folder_enabled) stays.
DELETE FROM site_settings WHERE key IN ('theme.tokens', 'theme.tokens_draft');
DELETE FROM role_permissions WHERE permission = 'site.theme';
