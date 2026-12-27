-- Indexes for the per-account rate limits (support tickets and replies per hour/day):
-- the limits count rows of one account inside a time window, which these indexes serve.
CREATE INDEX support_tickets_author_created_idx ON support_tickets (author_user_id, created_at);
CREATE INDEX support_ticket_posts_author_created_idx ON support_ticket_posts (author_user_id, created_at);
