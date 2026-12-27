-- Colour mode of an account (Mein Konto -> Farbschema): light, dark or whatever the operating system
-- or browser asks for. It only has an effect while the active theme folder supports both modes
-- (package internal/theme, folder.go); the stored choice stays when the theme changes.

ALTER TABLE users
    -- The values are the constants auth.ColorMode... in internal/auth/color_mode.go. Existing accounts
    -- start with 'system', which is what every page did before this column.
    ADD COLUMN color_mode TEXT NOT NULL DEFAULT 'system'
        CONSTRAINT users_color_mode_check CHECK (color_mode IN ('system', 'light', 'dark'));
