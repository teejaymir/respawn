-- News in the management area (issue #102): the news editor moves from /admin/news to
-- /management/news, so it needs the access permission "management.access" instead of
-- "admin.access". The permissions news.create, news.edit and news.delete stay as they are.
--
-- The demo system keeps its data, so existing roles and stored links carry over here
-- (same rules as in 0022_management_area.sql).

-- ---------- Access to the management area ----------

-- Every role that could reach the news editor so far (admin.access plus a news permission)
-- keeps that access. Roles without admin.access never reached it, so they do not get
-- management.access either – nobody gains access through this migration. Superuser roles
-- have every permission anyway and need no row.
INSERT INTO role_permissions (role_id, permission)
SELECT DISTINCT admin_access.role_id, 'management.access'
FROM role_permissions admin_access
JOIN role_permissions news_permission ON news_permission.role_id = admin_access.role_id
WHERE admin_access.permission = 'admin.access'
  AND news_permission.permission IN ('news.create', 'news.edit', 'news.delete')
ON CONFLICT DO NOTHING;

-- ---------- Stored links ----------

-- The media library stores the edit page of every news post that uses an image
-- (media_usages.url). The old addresses would still redirect, but the stored links should
-- name the real page.
UPDATE media_usages
SET url = '/management/news/' || substring(url FROM char_length('/admin/news/') + 1)
WHERE source_type = 'news' AND url LIKE '/admin/news/%';
