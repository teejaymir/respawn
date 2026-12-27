-- Check-in desk (package internal/events, issue #149): the orga records at the entrance who has
-- arrived, under Verwaltung → Check-in.

-- ---------- Check-in of a registration ----------

-- checked_in_at NULL = not arrived (yet), so every existing registration stays as it was. The
-- check-in belongs to the registration: withdrawing deletes the row and with it the check-in, a
-- status change keeps it. checked_in_by_user_id is who sat at the desk; it becomes NULL when
-- that account is deleted, the check-in itself stays.
ALTER TABLE event_attendees
    ADD COLUMN checked_in_at         TIMESTAMPTZ,
    ADD COLUMN checked_in_by_user_id BIGINT REFERENCES users (id) ON DELETE SET NULL;

-- ---------- Permission ----------

-- Orga: operate the check-in desk (their management.access comes from 0022_management_area)
INSERT INTO role_permissions (role_id, permission)
SELECT id, 'events.check_in' FROM roles WHERE name = 'Orga';
