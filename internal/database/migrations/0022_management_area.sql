-- Management area (issue #67): the pages for running events (events, tournament templates,
-- locations, support, sponsors) move from /admin/… to /management/… and get their own access
-- permission "management.access" instead of "admin.access". The system settings (appearance,
-- mail, PayPal, Discord, Keycloak) move from /admin/<area> to /admin/settings/<area>.
--
-- The demo system keeps its data, so existing roles and stored links carry over here.

-- ---------- Access to the management area ----------

-- Every role that could reach a management page so far (admin.access plus a permission of the
-- area) keeps that access. Roles without admin.access never reached these pages, so they do not
-- get management.access either – nobody gains access through this migration. Superuser roles
-- have every permission anyway and need no row.
INSERT INTO role_permissions (role_id, permission)
SELECT DISTINCT admin_access.role_id, 'management.access'
FROM role_permissions admin_access
JOIN role_permissions area_permission ON area_permission.role_id = admin_access.role_id
WHERE admin_access.permission = 'admin.access'
  AND area_permission.permission IN ('events.manage', 'tournaments.manage', 'locations.manage',
                                     'support.manage', 'sponsors.manage', 'payments.refund')
ON CONFLICT DO NOTHING;

-- ---------- Stored links ----------

-- The media library stores the edit page of every place that uses an image (media_usages.url).
-- Sponsor logos and info texts point to the sponsor page, the banner and favicon to the
-- appearance page; both moved. The old addresses would still redirect, but the stored links
-- should name the real page.
UPDATE media_usages
SET url = '/management/sponsors/' || substring(url FROM char_length('/admin/sponsors/') + 1)
WHERE url LIKE '/admin/sponsors/%';

UPDATE media_usages
SET url = '/admin/settings/appearance' || substring(url FROM char_length('/admin/appearance') + 1)
WHERE url = '/admin/appearance' OR url LIKE '/admin/appearance/%';
