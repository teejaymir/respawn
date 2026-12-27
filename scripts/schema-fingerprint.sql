-- Schema fingerprint: outputs the structure and seed data of the database in a fixed,
-- name-sorted form so that two databases can be compared with diff
-- – e.g. before and after reworking the migrations.
--
-- Call (throwaway DB, never the dev database):
--   podman exec -i respawn-e2e psql -U respawn -d respawn -tA -f - < scripts/schema-fingerprint.sql > fingerprint.txt
--
-- Deliberately not included: the order of the columns (the code never reads with
-- SELECT *, so the order is meaningless), timestamps of the seed data
-- (different on every setup) and the contents of schema_migrations (it holds
-- the file names of the migrations, which are meant to change during a rework).

-- ---------- Columns ----------

SELECT 'column', table_name, column_name, data_type, udt_name,
       coalesce(character_maximum_length::text, ''), is_nullable,
       coalesce(column_default, ''), is_identity, coalesce(identity_generation, '')
FROM information_schema.columns
WHERE table_schema = 'public'
ORDER BY table_name, column_name;

-- ---------- Constraints (primary and foreign keys, UNIQUE, CHECK) ----------

SELECT 'constraint', conrelid::regclass::text, conname, contype, pg_get_constraintdef(oid)
FROM pg_constraint
WHERE connamespace = 'public'::regnamespace
ORDER BY conrelid::regclass::text, conname;

-- ---------- Indexes ----------

SELECT 'index', tablename, indexname, indexdef
FROM pg_indexes
WHERE schemaname = 'public'
ORDER BY tablename, indexname;

-- ---------- Seed data ----------

SELECT 'role', name, description, color, is_superuser, is_default, is_system
FROM roles
ORDER BY name;

SELECT 'role_permission', roles.name, role_permissions.permission
FROM role_permissions JOIN roles ON roles.id = role_permissions.role_id
ORDER BY roles.name, role_permissions.permission;

SELECT 'news', title, md5(body), author_name, is_pinned
FROM news
ORDER BY title;

SELECT 'article', slug, title, md5(body), is_published, placement
FROM articles
ORDER BY slug;

-- The settings of a version contain the publication time for news
-- ("ab 08.11.2026, 15:23 Uhr") – so the current time at setup. Date
-- and time are replaced by a placeholder before the checksum.
SELECT 'revision', kind, version, title, md5(body),
       md5(regexp_replace(settings::text, '[0-9]{2}\.[0-9]{2}\.[0-9]{4}, [0-9]{2}:[0-9]{2}', 'DATUM', 'g'))
FROM revisions
ORDER BY kind, title, version;

SELECT 'schema_migrations_columns', column_name, data_type
FROM information_schema.columns
WHERE table_name = 'schema_migrations'
ORDER BY column_name;
