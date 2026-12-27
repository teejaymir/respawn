-- Tournament templates now report the images in their rules to the media library, so that an image cannot
-- be deleted while a version shows it. Existing templates would only do so with the next save; this
-- migration enters what is there today, like media.SyncUsagesInTx.
--
-- The pattern is the one of mediaPathPattern (internal/media). It also finds an address that the rules show
-- as plain text: such an image is only protected in addition, and the next save corrects it.

-- ---------- Usages ----------

-- The images of all versions, one row per template and image; images that are already deleted drop out.
-- The title is the name of the latest version.
INSERT INTO media_usages (media_id, source_type, source_id, title, url)
SELECT DISTINCT media.id, 'tournaments', used.template_id, latest.name,
    '/management/tournament-templates/' || used.template_id
FROM tournament_template_versions used
CROSS JOIN LATERAL regexp_matches(used.rules,
    '/media/([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})', 'g') AS found (groups)
JOIN media ON media.id = found.groups[1]::uuid
JOIN tournament_template_versions latest ON latest.template_id = used.template_id
    AND latest.version = (SELECT max(version) FROM tournament_template_versions WHERE template_id = used.template_id)
ON CONFLICT (media_id, source_type, source_id) DO NOTHING;

-- ---------- Tags ----------

-- The automatic tag; a tag of the same name that somebody assigned by hand stays theirs.
INSERT INTO media_tags (media_id, tag, is_auto)
SELECT DISTINCT media_id, source_type, true FROM media_usages WHERE source_type = 'tournaments'
ON CONFLICT (media_id, tag) DO NOTHING;
