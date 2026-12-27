-- Internal note of the orga on a user account (issue #158): plain text such as an allergy or
-- "pays in cash". Only Admin -> Nutzer and the check-in desk read it; the user never sees it.
-- Read and written by package internal/auth (internal_note.go) and deliberately not part of
-- the general account columns.

-- Existing accounts get the empty note. The limit counts characters, like the check in Go.
ALTER TABLE users ADD COLUMN internal_note TEXT NOT NULL DEFAULT ''
    CONSTRAINT users_internal_note_length CHECK (char_length(internal_note) <= 2000);
