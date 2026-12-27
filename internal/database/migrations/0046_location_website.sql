-- Optional website of a location (issue #175): directions, parking, house rules. Where the location
-- shows with an event (card, event page, "Meine LAN"), its name links to it. Only an http(s)
-- address is accepted by package locations (web.IsValidWebsiteURL), because the address becomes a link.

-- Existing locations get no website. The limit counts characters, like the check in Go
-- (web.MaxWebsiteURLLength) and the column of the sponsors.
ALTER TABLE locations ADD COLUMN website_url TEXT NOT NULL DEFAULT ''
    CONSTRAINT locations_website_url_length CHECK (char_length(website_url) <= 500);
