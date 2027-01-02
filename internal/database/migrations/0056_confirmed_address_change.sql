-- A changed e-mail address has to be confirmed before it replaces the old one (issue #291).
--
-- Until now the switch under Admin → E-Mail only covered the registration: whoever had confirmed an account could later
-- enter any free address and log in with it.

-- ---------- Switch ----------

-- The switch covers both now, so it gets a name that does not speak of the registration alone. Its value stays.
ALTER TABLE mail_settings RENAME COLUMN requires_registration_confirmation TO requires_confirmed_addresses;

-- ---------- Links ----------

-- A link with the purpose 'change' carries an address the account does not have yet. The address the account had when the link was
-- sent stands beside it: if it is another one by the time of the click, the link is worth nothing. The links of the
-- other purposes confirm the address the account has, so they name no old one.
ALTER TABLE email_confirmation_tokens DROP CONSTRAINT email_confirmation_tokens_purpose_check;
ALTER TABLE email_confirmation_tokens
    ADD CONSTRAINT email_confirmation_tokens_purpose_check CHECK (purpose IN ('registration', 'notifications', 'change')),
    ADD COLUMN old_email TEXT CHECK (char_length(old_email) <= 254),
    ADD CONSTRAINT email_confirmation_tokens_change_check CHECK ((purpose = 'change') = (old_email IS NOT NULL));
