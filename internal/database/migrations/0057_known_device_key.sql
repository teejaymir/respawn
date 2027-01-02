-- Known devices (#285): a browser that has logged in to an account keeps a signed mark in a cookie. With it,
-- failed logins of others behind the same address do not lock that account out there.
--
-- The key that signs the marks. It is stored here and not derived from APP_SECRET_KEY, because that one is
-- optional: with a random key per process every restart would forget all devices, and a restart is what
-- people try first when nobody can log in.
--
-- It opens nothing: a mark alone logs nobody in, it only allows a few more guesses for one account. That is
-- why it is not encrypted. The app creates it at its first start (random bytes do not belong in a migration,
-- the pgcrypto extension is not installed). Deleting the row and restarting the app forgets all devices.
CREATE TABLE known_device_key (
    -- One row only
    id  SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    key BYTEA NOT NULL CHECK (octet_length(key) = 32)
);
