-- A new kind of security incident: an account changed tournament teams too often within an hour (audit
-- #222). Dissolving, removing members and handing over the captaincy tell others about it; founding and
-- joining count because they make that possible again. Without a limit two accounts could keep the messages
-- of everybody else waiting.
--
-- The list is the one of 0050 plus this kind, so every existing row stays valid.
ALTER TABLE security_incidents DROP CONSTRAINT security_incidents_kind_check;
ALTER TABLE security_incidents ADD CONSTRAINT security_incidents_kind_check CHECK (kind IN ('login_blocked',
    'registration_blocked', 'registration_bot_rejected', 'email_confirmation_blocked', 'password_reset_blocked',
    'payment_lookup_blocked', 'account_password_blocked', 'team_changes_blocked', 'csp_violation', 'unblocked',
    'suppressed'));
