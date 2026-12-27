-- A new kind of security incident: somebody typed the current password of the logged-in account wrong
-- too often under "Mein Konto" (audit #221). Without the limit, whoever finds an open session could
-- guess the password there and then keep the account.
--
-- The list is the one of 0045 plus this kind, so every existing row stays valid.
ALTER TABLE security_incidents DROP CONSTRAINT security_incidents_kind_check;
ALTER TABLE security_incidents ADD CONSTRAINT security_incidents_kind_check CHECK (kind IN ('login_blocked',
    'registration_blocked', 'registration_bot_rejected', 'email_confirmation_blocked', 'password_reset_blocked',
    'payment_lookup_blocked', 'account_password_blocked', 'csp_violation', 'unblocked', 'suppressed'));
