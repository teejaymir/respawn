-- Share reasons for a payment that is not captured.
--
-- Migration 0040 required a reason on a share exactly when its status is not_captured. A payment
-- for several people that cannot be captured because of one person (who withdrew, say) marks
-- ALL its shares not_captured – nothing is charged for anybody – but only the people who
-- blocked the capture carry a reason; the other shares keep ''. So the rule becomes one-sided: a
-- reason is only allowed on a not_captured share, and a not_captured share may have none.

ALTER TABLE event_payment_shares DROP CONSTRAINT event_payment_shares_not_captured_check;
ALTER TABLE event_payment_shares ADD CONSTRAINT event_payment_shares_not_captured_check
    CHECK (not_captured_reason = '' OR status = 'not_captured');
