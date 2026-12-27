-- New look in violet and green (Admin -> Theme, package internal/theme): the two brand colours are
-- no longer "red" and "blue" but the main and the secondary colour, so the theme values brand_red and
-- brand_blue are called brand_primary and brand_secondary now (CSS properties --brand-primary and
-- --brand-secondary). The theme is stored as JSON text in two site settings (0002_site_settings.sql):
-- the published values and the draft, each holding only the values that differ from the default.
--
-- Colours an administrator chose are kept under the new names. Without this the package would
-- throw them away as unknown values (Values.withoutInvalid), and a customised theme would silently
-- fall back to the new defaults. Values that were equal to the old default were never stored, so
-- they follow the new defaults on their own.
UPDATE site_settings
SET value = (
        (value::jsonb - 'brand_red' - 'brand_blue')
        || CASE WHEN (value::jsonb -> 'brand_red') IS NOT NULL
                THEN jsonb_build_object('brand_primary', value::jsonb -> 'brand_red')
                ELSE '{}'::jsonb END
        || CASE WHEN (value::jsonb -> 'brand_blue') IS NOT NULL
                THEN jsonb_build_object('brand_secondary', value::jsonb -> 'brand_blue')
                ELSE '{}'::jsonb END
    )::text,
    updated_at = now()
WHERE key IN ('theme.tokens', 'theme.tokens_draft')
  AND ((value::jsonb -> 'brand_red') IS NOT NULL OR (value::jsonb -> 'brand_blue') IS NOT NULL);
