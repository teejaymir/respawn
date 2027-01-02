-- How the second factor of a session was proven at its login (#283): with a code of an app or a recovery code that Respawn
-- has checked itself, or by Keycloak. NULL = not at all; that is what every session has from before.
ALTER TABLE sessions ADD COLUMN second_factor TEXT NULL
    CONSTRAINT sessions_second_factor_check CHECK (second_factor IN ('app_code', 'recovery_code', 'keycloak'));
