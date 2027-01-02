-- Whether the admin and the management area ask for a second factor (#283), for every account that may enter them. One row, both
-- switches off: an update must not lock anybody out who has not set up a code yet.
CREATE TABLE second_factor_settings (
    id                         SMALLINT    PRIMARY KEY CHECK (id = 1),
    is_required_for_admin      BOOLEAN     NOT NULL DEFAULT false,
    is_required_for_management BOOLEAN     NOT NULL DEFAULT false,
    updated_at                 TIMESTAMPTZ NOT NULL DEFAULT now()
);
INSERT INTO second_factor_settings (id) VALUES (1);
