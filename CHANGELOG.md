# Changelog

All changes to Respawn, by version. Versions follow [Semantic Versioning](https://semver.org/);
how releases are made is described in [Branching and Releases](docs/entwicklung/branching.md). New entries
are compiled at release time from the commit titles since the last tag.

## [0.8.0] – 2027-01-02

Two-factor login for the team, events without an entry fee, and several security gaps of 0.7.1 and older closed. The gaps
can be found in the published source code, so **everybody should update**, above all installations that can be reached
from the internet.

How to update: [Update to a new version](docs/betrieb/backup-und-updates.md#update-auf-eine-neue-version). Whoever has a
fixed version in `.env` changes it there first, otherwise nothing happens. Migrations 0056 to 0060 run at the start, and
the [backup](docs/betrieb/backup-und-updates.md#backup-anlegen) made before is the only way back. The direct step from
0.7.1 itself has not been tried.

### Breaking

What operators have to do:

- **Respawn no longer starts with the published key of the development system.** Whoever finds it in their `.env` sets
  their own `APP_SECRET_KEY` and enters the stored secrets again, so not during a LAN party
  ([Troubleshooting](docs/betrieb/fehlersuche.md#entwicklungsschlüssel)).
- **Check `APP_TRUSTED_PROXIES`.** If visitors arrive at Respawn or its proxy under an address that is entered
  there, everybody can pretend to have any address, and no limit per network works. Up to 0.7.1 the wiki led to that for
  BunkerWeb in a container under Podman without root. Once a few people have logged in, Admin → Sicherheit shows a red
  notice; the [check in the wiki](docs/betrieb/https.md#prüfen-ob-es-stimmt) works right away. If it fails, follow
  [these steps](docs/betrieb/https.md#unter-app_trusted_proxies-steht-schon-etwas).
- **nginx:** whoever used the example from the wiki replaces `$proxy_add_x_forwarded_for` with `$remote_addr`
  ([nginx](docs/betrieb/https.md#nginx)). With two proxies in a row another
  [setting](docs/betrieb/https.md#zwei-proxys-hintereinander) applies.
- **Fixed address for the container `app`:** add the line `ip_range` from the
  [example](docs/betrieb/https.md#was-die-app-vom-proxy-braucht), then run `podman compose down` and
  `podman compose up -d`, because the network has to be created again. Without the line `app` can fail to start after the
  containers were created again.
- **BunkerWeb:** install the template again ([BunkerWeb](docs/betrieb/bunkerweb.md#template-installieren)). Its rules now
  leave the new fields for codes alone.
- **The log can fill the disk** with Docker, and with Podman without a persistent systemd journal. For Docker add the two
  lines `logging:` and `driver: local` to `app` and `db` in `compose.yaml`; with Podman these lines would stop the start,
  it has a setting of its own ([Troubleshooting](docs/betrieb/fehlersuche.md#wie-groß-das-log-wird)).
- **Everybody stays logged in, but no device is known yet.** Orga and administrators log out and in again once before a
  LAN party, under the web address used there. The new cookie `respawn_known_devices` belongs in your privacy policy.
- **„E-Mail-Adressen müssen bestätigt werden“** (until now „Neue Konten müssen ihre E-Mail-Adresse bestätigen“) also
  covers a changed address. Where it is switched on, a new address only counts after the click on the link in the mail.
  Without a public address under Admin → Darstellung, changes are refused then.
- **Events with an entry fee of 0 € are free now, everywhere.** Everybody with the status „angemeldet“ may pick a seat
  and play in tournaments there, and takes one of the places: once these are taken, nobody can register themselves any
  more. Where picking seats is open already, nobody gets a message about it. Whoever collects the entry fee outside of
  Respawn, in cash or by bank transfer, and never entered it, does two things **before the update**: first set everybody
  who has paid to „bezahlt“, then enter the amount. If PayPal is set up, everybody else sees the button for paying online
  from then on. Entered after the update it counts as switching to an entry fee, and everybody with the status
  „angemeldet“ loses their seat and the tournaments that are still open for registration
  ([With or without an entry fee](docs/orga/events.md#mit-oder-ohne-eintritt)).
- **Your own theme** ([After an update](docs/betrieb/theme.md#nach-einem-update)):
  - A page „Mein Konto“ of its own calls the block `account_second_factor`, otherwise nobody finds the two-factor login.
  - An event page of its own calls the block `confirm_dialog`, otherwise the browser asks with its own window.
  - An event card or event page that shows `.PaidCount` takes `.TakenPlaces` instead, and `.IsFree` tells which wording
    fits.
  - A `theme.css` that styles `.check-in-confirm` uses `.confirm-dialog` now.

### Security

Closed gaps of 0.7.1 and older:

- **Initial setup:** as long as there was no account, whoever sent `/setup` first became administrator. It now asks for a
  one-time code from the log of the app
  ([Initial setup](docs/betrieb/installation.md#ersteinrichtung-der-erste-administrator)).
- **Registration and „E-Mail ändern“** told without a limit whether an address has an account. Now a network learns it
  about 40 times per hour at most, 10 of them by creating accounts.
- **Changing the own address:** even with the required confirmation, a confirmed account could enter a foreign address
  that had no account here and use it right away.
- **Blocks by others:** where all guests arrive under one address, a single one could lock everybody out of the login.
  Now the failed attempts of others no longer affect a device on which the account has logged in since the update. A new
  device can still be locked out for some minutes.
- **A few accounts could occupy the login** by keeping the server busy with password checks. These now take turns between
  connections, networks and accounts.
- **Huge log lines:** a single request could write a line of 1 MB. Long values are cut now.

Only with Keycloak:

- **The login told whether an address has an account** and whether it belongs to the team, by the time of the answer and
  after hanging up. In normal operation a wrong address or password looks the same for everybody now. While the server is
  slow or overloaded or Keycloak is down, an account can still be recognised.
- **Guessing without a limit:** while the server was busy, attempts for the accounts of the team did not count.
- **An outdated local password could still be accepted** where Respawn keeps a local copy: at the login with an overlong
  password. When somebody hung up under „Mein Konto“, and for accounts from LDAP with an older Keycloak (seen with
  26.0.0), it could even replace the new one in Keycloak.

What stays open is listed in the wiki ([Security](docs/entwicklung/sicherheit.md#bewusst-offen)). That includes themes:
up to 0.7.1 the wiki said that a theme cannot lead anybody to an action the page does not offer, and that was wrong.
**Only use themes you trust**
([What the rules do not prevent](docs/betrieb/theme.md#was-die-regeln-nicht-verhindern)). How to report a gap is described
in the new [security policy](SECURITY.md).

### Added

- **Two-factor login** with a code from an app, for everybody who may open Admin or Verwaltung: set up under „Mein Konto“
  with a QR code, ten recovery codes, and, if the mail server is set up, a mail whenever a code is set up or removed
  ([Your account](docs/teilnehmer/konto.md#zwei-faktor-anmeldung)). The login asks for the code on a second page, after
  the right password. Whoever has none sees no field for it. A password manager can fill it in (tried with Bitwarden in
  Firefox). It needs `APP_SECRET_KEY`.
- **Admin → Zwei-Faktor-Anmeldung:** administrators can require a code for Admin and for Verwaltung, each with its own
  switch. Both are off at first. The page says how many accounts have no code yet, without naming them. Read
  [how to switch it on](docs/orga/zwei-faktor-pflicht.md#einschalten) before: the check-in desk is part of Verwaltung.
- **Codes from Keycloak** work as well. Until now accounts with one could not log in to Respawn at all. Their field only
  shows after a refused login, so they [need two attempts](docs/teilnehmer/konto.md#anmelden) every time. For them to
  count towards the requirement, Keycloak needs
  [three steps](docs/betrieb/keycloak.md#respawn-sagen-dass-der-code-geprüft-wurde).
- **Events with or without an entry fee:** the form asks „Kostet Eintritt“ or „Eintritt frei“. Where the entry is free,
  being registered is enough for picking a seat and playing in tournaments; the status „bezahlt“ is not needed
  ([With or without an entry fee](docs/orga/events.md#mit-oder-ohne-eintritt)).
- **Admin → Sicherheit** warns when nearly all visitors arrive under one address, when visitors arrive under a trusted
  one, and when publicly known credentials are in use: sample accounts, the client secret of the sample realm or a
  published database password ([Security](docs/orga/sicherheit.md)).
- **`scripts/check-published.sh`** builds a release again and compares it with the image on Docker Hub
  ([Checking an image](docs/entwicklung/container-image.md#ein-veröffentlichtes-image-prüfen)).
- Screenshots in the README.

### Changed

- **`deploy/.env.example` names a fixed version** instead of `latest`. Whoever copied it before still has `latest` and
  gets every new version with the next `podman compose pull`; a fixed one is recommended. `POSTGRES_PASSWORD` is empty
  there now and has to be set for a new installation.
- **Picking a seat asks first,** and so does changing it. The orga still assigns seats with one click.
- **The mail „Zahlung erstattet“** says that the registration still counts if the event is free by now.
- **A refused login** is answered after at least one second. With Keycloak switched on, its message names the code from
  there as well, also for accounts without one.
- **With Keycloak switched on,** whoever tries to log in 15 times in ten minutes while the server is too busy to answer
  has to wait a few minutes. This applies to every address, whether it has an account or not.
- **The link to the source code** in the footer is called „GitHub“ as long as it leads to the published source code and
  has no name of its own.
- **Development system:** only reachable from the own computer, `make dev DEV_ADDRESS=0.0.0.0` opens it.

### Fixed

- **A stored secret for PayPal or the mail server that cannot be read any more** can be removed. The checkbox was hidden
  exactly then.
- **An address that somebody else got at the same moment** no longer stays in Keycloak after „E-Mail ändern“, and the old
  address gets no mail about a change that did not happen.

## [0.7.1] – 2026-12-27

### Fixed

- **A new installation did not start** with podman-compose 1.3 (Debian 13): the app stopped with
  `APP_TRUSTED_PROXIES "${APP_TRUSTED_PROXIES:-}"`, because the line was commented out in `deploy/.env.example`. Whoever
  sees this message adds the empty line `APP_TRUSTED_PROXIES=` to `.env` and runs `podman compose up -d --force-recreate`
  ([Troubleshooting](docs/betrieb/fehlersuche.md#platzhalter-statt-einstellung)). The program itself is the same as in 0.7.0, a
  running installation needs no change.

## [0.7.0] – 2026-12-27

Respawn is open source: licensed under the AGPL-3.0, with the source code on GitHub and the image on Docker Hub.
This is the first public version; the entries below describe versions that were never public.

### Added

- **License:** AGPL-3.0-or-later from this version on ([LICENSE](LICENSE)). Themes may use any license and do not
  have to be published ([exception](LICENSE-THEME-EXCEPTION.txt)).
- **Link to the source code** in the footer. Whoever runs a changed Respawn enters the address of their own source
  under Admin → AGPL ([AGPL](docs/orga/agpl.md)). Only administrators can save it, and it cannot be switched off
  there.
- **License texts of all built-in components** in `THIRD_PARTY_LICENSES.txt` and in the image under `/licenses/`.
- **Notice in the README** that the project was written with AI.

### Changed

- **The example files pull the image from Docker Hub** (`docker.io/teejaymir/respawn`). An existing installation
  takes over the line `image:` from `deploy/compose.example.yaml` and removes `RESPAWN_IMAGE` from `.env`, unless it
  runs an image of its own. `develop` is not on Docker Hub: whoever has `RESPAWN_VERSION=develop` enters `latest` or a
  fixed version.
- **Themes with their own footer** do not show the new link until they call `source_link`
  ([After an update](docs/betrieb/theme.md#nach-einem-update)).
- **Example theme Signal:** the footer links are readable on hover. Whoever uses a copy copies `theme.css` again or,
  with changes of their own in it, takes over the two rules for `.site-footer a:hover`.

## 0.6.0 – 2026-12-27

From the registration to the entrance: participants pick their seat, pay for their clan and follow their
evening on „Meine LAN“, the orga runs a check-in desk, writes circular mails and seeds tournaments. Respawn
has a new look with a light mode, can be installed as an app and sends push messages. Under the hood the
code was rebuilt in layers, after a security audit of every route.

### Breaking

- **Existing databases are kept.** Migrations 0020 to 0055 run at the start and carry the data over; unlike
  before, no empty database is needed. Make a backup first, it is the only way back. The step from 0.5.0
  itself has not been tried.
- **Only team members have a Keycloak account.** About a minute after the start Respawn disables and unlinks
  the Keycloak account of everybody without a „Team“ role, administrators other than the first one included.
  Without a local copy of the password they need „Passwort vergessen?“ or a new password from an
  administrator. What to do before the update:
  [Keycloak](docs/betrieb/keycloak.md#update-nur-noch-team-mitglieder).
- **Accounts that never confirm their address are deleted** seven days after the registration, if the
  confirmation was required then. Accounts registered for an event or holding a further role stay.
- **Only administrators change settings that affect everybody:** Keycloak, mail server, public address, PayPal,
  the Discord bot with its server, login and channels, the „Team“ property of a role and deleting a team role.
  The permissions `keycloak.manage`, `mail.manage`, `site.manage`, `paypal.manage`, `discord.manage` and
  `roles.manage` alone no longer allow it.
- **New look** in violet and green, light or dark. It follows the device, so many visitors now see a light page.
- **Themes are folders now:** each theme is a subfolder of `THEME_DIR` and is chosen under Admin → Darstellung.
  Whoever ran the image `:develop` with a theme directly in `THEME_DIR` moves it into a subfolder
  ([After an update](docs/betrieb/theme.md#nach-einem-update)).
- **The „Aufgabe“ of a team member is now a „Motto“** and starts empty.
- **An unknown value of `APP_ENV` stops the start;** only `production` and `development` are valid.

### Security

- **Security audit of the whole application:** a test calls every route without a login and without permissions,
  and the public and member pages with foreign objects too. The findings are fixed or documented as accepted
  ([Security](docs/entwicklung/sicherheit.md#bewusst-offen)).
- **`APP_TRUSTED_PROXIES` names the proxy only,** never a network visitors can come from. The old example
  `10.89.0.0/16` allowed them to pretend any address and to get around blocks.
- **Login:** 50 failures from one address within ten minutes block it, and passwords still being checked count
  too. Five wrong current passwords under Mein Konto block that check for ten minutes.
- **Registration against bots:** honeypot, signed form with a minimum time, at most 10 new accounts per network
  and hour.
- **Changing the own e-mail address** asks for the password, ends the other sessions and tells the old address.
  An address counts as confirmed only if exactly this one was proven, in Keycloak too.
- **Existing Keycloak accounts are linked only** if the address is confirmed on both sides. Stored secrets are
  dropped when the server they belong to changes.
- **Admin → Sicherheit** (new permission `security.manage`): active blocks with „Entsperren“ and the incidents of
  the last 90 days.
- **Limits per account or team** for tickets, sign-up mails, highscores, changed match reports and team changes, and for
  the complexity of Markdown texts.
- **Uploads:** metadata is now removed from GIF too, unknown blocks from PNG and WebP, and data appended to a JPEG;
  oversized and crafted images are refused.
- **Pages of signed-in users are not stored by the browser;** „back“ after signing out shows the login.
- **BunkerWeb template** tailored to Respawn, with narrow exclusions for ModSecurity (`deploy/bunkerweb`,
  [BunkerWeb](docs/betrieb/bunkerweb.md)).
- **go-jose 4.1.9** closes three vulnerabilities the Keycloak login reached (GO-2026-6810, GO-2026-6812,
  GO-2026-6813).

### Added

**Events**

- **Seat selection:** paid participants pick their seat on the seating plan from a time the orga sets. The orga
  assigns, moves and blocks seats by clicking the plan (permission `seats.manage` in addition to
  `events.manage`); the person gets a mail, optionally with the reason. Seats can also be blocked in the seating
  plan editor.
- **Check-in desk** (Verwaltung → Check-in, permission `events.check_in`): a full-screen page per event with search
  and LAN card scan to register, take money and check in, one step at a time, with a warning when all places are
  paid.
- **Clan-Anmeldung:** pay the entry fee for up to 10 people in one PayPal payment, with a refund per person.
- **Events for selected roles only:** besides these roles only the orga and people already registered see them; for
  everybody else they do not exist.
- **„Meine LAN“** (`/dashboard`): own events, seat, next match, tokens, shifts and tickets on one page.
- Locations can have a website; the attendance grid has a button for the whole day.

**Tournaments**

- **Seeding list** with a preview of the bracket or groups, and **drawing before the start,** visible to the orga
  only until then.
- **Schedule per tournament:** round time, changeover time and breaks, with a preview.
- **The orga enters participants and teams** itself, also without the team password.
- **Captains hand over their role** or dissolve the team; the people concerned get a message.

**Messages**

- **Circular mails** (Verwaltung → Rundmails, permissions `circulars.manage` and `circulars.send`): to the
  participants of an event, the team, own groups or roles, at once, scheduled or together with a news post, with a
  report. Everybody can unsubscribe.
- **Push messages** (Web Push) as a third channel next to Discord and e-mail (Admin → Web-Push, permission
  `push.manage`). Needs HTTPS and `APP_SECRET_KEY`; no new dependency.
- **News are announced** by push and in a Discord news channel, with a switch per post.

**Accounts and content**

- **„Passwort vergessen?“** on the login page, also for Keycloak accounts.
- **Internal note** per account, visible to the orga only.
- **Articles, support categories and the team** are put in order by drag & drop or arrow buttons.
- **Sponsors and a card of the Discord server** beside the public pages.

**Appearance and administration**

- **Light and dark mode,** per account: light, dark or like the device.
- **Theme folder** (`THEME_DIR`) with own templates, CSS, fonts and mail layout; example `deploy/themes/signal`.
- **Installable app** with an offline page.
- **Admin → Übersicht** shows the state of the instance: version, connections, blocks and active users.

### Changed

- **New area „Verwaltung“** (`/management`, permission `management.access`) for events, tournaments, locations,
  support, sponsors, news and circular mails; Admin keeps content, accounts and system settings. Roles that
  could reach one of these pages before get the permission automatically, old addresses redirect.
- **New permissions:** `seats.manage`, `events.check_in`, `circulars.manage` and `circulars.send` go to the role
  „Orga“ only, other roles need them by hand. `push.manage` and `security.manage` go to no role.
- **Outdated forms:** most forms, such as news, articles, events and circular mails, no longer overwrite newer data.
  They are refused with a message, and the typed text stays.
- **Tables:** the whole row is clickable, every second row is tinted.
- **Faster pages:** one stylesheet, and static files stay in the browser cache.
- **Architecture:** all areas follow handler → service → store, checked by `scripts/check-architecture`.
- **Dependencies:** go-jose 4.1.9; the font Archivo and the Discord logo are part of the binary, Space Grotesk and
  JetBrains Mono of the example theme. For development only: agent-browser instead of LibreWolf for the wiki
  screenshots, and BunkerWeb to test its template.
- **Dev stack:** `orga06` to `orga10` are linked to Keycloak instead of participants; only the app is reachable from
  other devices.

### Fixed

- **PayPal:** captures and refunds Respawn did not notice are found and marked for the orga, and an open payment is
  only given up after asking PayPal once more. One payment without an answer no longer holds up the others. Refunds
  made directly at PayPal can be recorded.
- **Keycloak and Discord:** one account that is refused no longer ends the synchronisation, and a lock arrives even
  if a name is refused. Weak passwords and invalid names are reported as such instead of as an outage.
- **People with a Keycloak account can change their e-mail address,** also with the default settings of a realm.
- **Deadlocks:** one lock order for the whole application; deleting an account or event starts again instead of making
  other work fail. A few rare cases remain and are documented.
- **Messages:** a hanging mail server no longer stops Discord, and nobody loses a message because somebody else was
  deleted.
- **Tournaments:** the last place is not given away twice, and confirming or correcting a result counts only for what
  the page shows.
- **Double clicks** no longer create a ticket answer, news post, album or circular mail twice.

## 0.5.0 – 2026-11-21

Respawn talks to its participants: a Discord bot, support tickets, notifications by Discord and e-mail
through one common core with confirmed addresses – and the entry fee of an event can be paid with PayPal.

### Breaking

- **New database required:** migrations 0001 (accounts), 0002 (site settings) and 0010 (events) were
  changed in place; 0015 (Discord), 0016 (support), 0017 (notifications), 0018 (mail) and 0019 (payments)
  are new. An installation of 0.4.0 starts but fails on the missing columns (e.g. `email_confirmed_at`,
  `entry_fee_cents`). Start with an empty database (dev system: `make dev-reset`); there is no data
  migration.
- **After the update** enter the public address under Admin → Darstellung: links in mails and Discord
  messages, the Discord OAuth2 redirect and the PayPal return are built from it, never from the Host header.

### Security

- **Secrets entered in the admin area** – Discord bot token and client secret, SMTP password, PayPal
  secret – are stored encrypted with `APP_SECRET_KEY` and never sent back to the browser.
- **Two documented exceptions to "GET changes nothing":** the Discord OAuth2 return
  (`/account/discord/callback`, protected by a single-use state cookie bound to the account) and the PayPal
  return (`/events/{id}/payment/return`, bound to the order, idempotent, no login because PayPal often
  returns in another browser on phones).
- **Content Security Policy:** `form-action` also allows PayPal's checkout hosts and `discord.com`.
  Chromium checks it on the redirect after a form POST, which blocked „Mit Discord verknüpfen“ there.
- **Confirmation links** in mails carry single-use tokens stored only as SHA-256 hashes, valid for 48 hours;
  resending is limited and answers the same for unknown addresses.
- **Messages to Discord** never mention anyone unless intended (`allowed_mentions`), escape Markdown and
  never carry internal ticket notes.

### Added

- **Discord bot** (Admin → Discord, permission `discord.manage`): setup in steps with a live checklist,
  account linking under Mein Konto via OAuth2 with automatic join to the server, Respawn roles mapped to
  Discord roles and nicknames kept in sync (at once, on gateway events and every 10 minutes), the bot online
  through its own gateway client, direct messages for tournament start and the next match, and a channel
  post when a tournament starts.
- **Support tickets:** members write tickets under `/support` (category, optional event) and answer them;
  the orga with the new permission `support.manage` (role Orga) works under Admin → Support with tabs,
  assignment, answers, internal notes, status, history and categories. New tickets and member answers are
  posted to a Discord ticket channel, optionally mentioning a role; assignees and authors get direct messages.
- **Notifications through one core** (`internal/notifications`): events are detected once and delivered per
  recipient and channel through one queue with retries and expiry. Members choose per topic and channel
  under Mein Konto → Benachrichtigungen: Turniere, Support, Neue Tickets ans Support-Team and Events
  (Anmeldung, Zahlung), on Discord and by e-mail. The queues are shown under Admin → Discord → Nachrichten
  and Admin → E-Mail → Nachrichten.
- **Mail server** (Admin → E-Mail, permission `mail.manage`): SMTP without encryption, with STARTTLS or TLS,
  test mail and last error; mails in text and plain HTML. Mails for tournaments, tickets, new tickets to the
  support team, event registrations and payments.
- **Confirmed e-mail addresses:** double opt-in before notification mails, optionally required at
  registration (login and the Keycloak account stay disabled until confirmed), reset on an address change,
  „Als bestätigt markieren“ under Admin → Nutzer.
- **Public address** of the site under Admin → Darstellung.
- **Entry fee per event and paying with PayPal:** the event has an entry fee in euros; registered members pay
  it with PayPal and are set to „bezahlt“ automatically. Admin → PayPal (permission `paypal.manage`,
  sandbox or live, connection test). Money is only captured while a seat is free, never twice for one
  registration; a ticker every minute completes payments whose payer never came back, without webhooks.
  The orga refunds from the participant list (new permission `payments.refund`, status back to
  „angemeldet“), sees every attempt under `/admin/events/{id}/payments`, and cannot delete an event that
  still holds money. Mails „Zahlung eingegangen“ and „Zahlung erstattet“.
- **Dev stack:** Mailpit on http://localhost:8025 catches all mails; sample data set up the mail server, the
  public address and entry fees.

### Changed

- **Dependencies:** new `github.com/coder/websocket` v1.8.15 (Discord gateway); dev stack only:
  `docker.io/axllent/mailpit:v1.33.0`.
- **Permissions:** `discord.manage`, `mail.manage`, `paypal.manage` and `payments.refund` are assigned to
  no role (administrators only); `support.manage` goes to the role Orga.
- **Development:** fake Discord, SMTP and PayPal servers for tests and the docs screenshots
  (`internal/discord/discordtest`, `internal/mail/mailtest`, `internal/paypal/paypaltest`); notifications
  are an area of their own with their own migration.

## 0.4.0 – 2026-11-15

Security review before going online, and an optional Keycloak connection that users never notice –
including Respawn's roles as Keycloak groups for Nextcloud and other apps.

### Breaking

- **New database required:** migration 0001 (accounts) was changed in place and 0014 (Keycloak) is new.
  An installation of 0.3.0 starts but fails on the missing columns (e.g. `is_first_admin`). Start with an
  empty database (dev system: `make dev-reset`); there is no data migration.
- **Building from source needs Go 1.26** (`go.mod`). The container image is not affected.

### Security

- **Vulnerable dependencies updated** after `govulncheck` found reachable vulnerabilities: pgx (SQL
  injection, GO-2026-5004), goldmark (XSS, GO-2026-5320), x/image (GO-2026-6222, GO-2026-5061,
  GO-2026-4961) and x/text (GO-2026-6629, GO-2026-5970). `make vulncheck` is now part of the checks.
- **Security headers and Content Security Policy** on every response: scripts only from the own origin
  (the one inline bootstrap script by hash), no framing by other sites, `nosniff`, referrer and permissions
  policy. Browsers report violations to `POST /csp-report`, the app logs them as `csp violation`.
- **Request limits:** request bodies up to 2 MiB except uploads, read/write/idle timeouts of the server,
  no directory listings under `/static/`, page numbers capped, flash cookie `Secure` with
  `APP_COOKIE_SECURE`.
- **Login lockout per e-mail and client address:** an attacker can no longer lock the owner out of an
  account. Behind a reverse proxy, `APP_TRUSTED_PROXIES` names the proxies whose `X-Forwarded-For` counts;
  the request log shows `client=…`.
- **First administrator protected:** the account from the initial setup can never be deleted, locked or
  demoted and carries the badge „Erster Admin“.
- **Regression and fuzz tests:** the e2e section „Sicherheit“ checks escaping, CSRF, the access matrix,
  drafts, redirects, tournament ownership and uploads; fuzz tests cover the image metadata parsers and the
  seating plan input. New wiki page „Sicherheit“.

### Added

- **Keycloak connection** (optional, Admin → Keycloak, permission `keycloak.manage`): users keep logging
  in with the normal form, Respawn checks the password in the background (direct access grant) and keeps
  e-mail and password in sync. Local accounts move to Keycloak on their first login, unknown Keycloak users
  get an account and complete their profile on the new page `/account/complete`, the first administrator
  always stays local. A local password copy can be kept for leaving Keycloak later. Connection test with
  three steps.
- **Encrypted secrets:** the Keycloak client secret is stored with AES-256-GCM; the key comes from the
  new optional variable `APP_SECRET_KEY` (`openssl rand -hex 32`).
- **User management with Keycloak:** column „Zugang“ (Lokal, Keycloak, Keycloak + Kopie, Kein Passwort,
  Profil unvollständig) with a filter; creating users, setting passwords and changing e-mail addresses
  reach Keycloak too.
- **Transfer users** under Admin → Keycloak: all local accounts into Keycloak, all Keycloak users into
  Respawn, and deleting local password copies – the way in and out of Keycloak.
- **Roles as Keycloak groups:** with „Respawn steuert Gruppen und Konten in Keycloak“ every role becomes a
  group below a parent group (default „Respawn“), linked accounts are members of their roles' groups,
  locking disables the account in Keycloak, names and e-mail follow Respawn. Changes are pushed at once,
  a full run every 10 minutes reverts manual changes in Keycloak; button „Jetzt abgleichen“. The wiki has
  a Nextcloud example, tested with Nextcloud 35.0.2.
- **Dev stack with Keycloak:** `make dev` starts Keycloak 26.8.1 on port 8180 (admin/admin) with the realm
  `respawn`, linked test accounts (`teilnehmer16`–`20`), Keycloak-only accounts (`keycloak01`–`05`) and the
  roles as groups; `make keycloak` starts it next to `make db`.

### Changed

- **Dependencies:** pgx 5.13.0, goldmark 1.8.7, x/crypto 0.59.0, x/image 0.48.0, x/text 0.44.0,
  htmx 2.0.11; new go-oidc 3.21.0 and x/oauth2 0.38.0 (indirect go-jose 4.1.4).
- **Accounts:** password and birth date may be empty (accounts that live in Keycloak or come from a
  Keycloak login); events treat a missing birth date as not old enough.
- **Development:** one merge to `develop` per feature, larger features in parts
  (`docs/entwicklung/branching.md`); `make e2e` accepts `E2E_CONTAINER` and `E2E_PORT`.

## 0.3.0 – 2026-11-12

Third-place matches, a code base in English with all German UI texts in the templates, and configurable
date and number formats.

### Breaking

- **New database required:** existing migrations were changed in place (allowed until the first
  production system). An installation of 0.2.0 refuses to start with "database is from another migration
  state (0014_rebranding unknown)". Start with an empty database (dev system: `make dev-reset`); there is
  no data migration. Changed: 0003 (media usages store the source title instead of a label), 0004
  (welcome news, former 0014 merged in), 0007 (version settings are language-neutral), 0012 (third-place
  match, tournament log stores action and details instead of a finished sentence).
- **Third-place match always:** every knockout bracket from four teams on (Single Elimination, knockout
  stage after groups or after the Swiss system) gets a third-place match, and a tournament only ends after
  it. Double Elimination is unchanged.
- **Log messages are English** (e.g. `server started`, `migration applied`); monitoring or scripts that
  look for the German messages must be adapted.

### Added

- **Third-place match** with a template setting: at the same time as the final or in its own time slot
  before it (e.g. for a live stream). The tournament page shows the placement 1–3 in all modes (#2).
- **Date and number formats** under Admin → Darstellung: date `13.11.2026` or `2026-11-13`, time
  `18:00 Uhr` or `6:00 PM`, decimal comma or point. The whole site follows the setting immediately;
  forms accept comma and point.
- **`make lint` checks the language:** `scripts/check-language` reports German comments and German
  strings outside `web/templates/`; the unit test `TestMessageKeys` checks that every message key exists
  and every message is used.

### Changed

- **Code language English:** comments (Go, SQL, templates, CSS, JavaScript, scripts), log messages,
  internal errors, commits, pull requests and this changelog are English. The user interface stays German.
- **UI texts only in `web/templates/`:** the Go code takes form errors, toasts, page titles, labels and
  permission names from message templates (`web/templates/messages/*.tmpl`, package `internal/messages`);
  JavaScript reads its texts from JSON blocks in the templates.
- **Wiki:** log examples show the English messages; the developer pages describe the message building
  block and the language rules. The wiki itself stays German.

### Fixed

- **Container image:** `:latest` is now built from the version tag and carries its version label, instead
  of following `main`.

## 0.2.0 – 2026-11-10

The project is now called **Respawn** (previously Maxlan-Manager) and is shipped as a ready-made container
image.

### Breaking

- **New name in the technical setup:** image `respawn`, variables `RESPAWN_IMAGE` and
  `RESPAWN_VERSION`, Compose project, database user, database and volumes are now named `respawn`.
  An installation of 0.1.0 can no longer find its data under the new name.
- **Sessions:** The cookies are now named `respawn_session` and `respawn_flash`, so everyone has to log in
  again once.
- **Operation via the image:** `compose.yaml` and `.env.example` in the main folder are removed. Instead,
  there are the examples `deploy/compose.example.yaml` and `deploy/.env.example`, which pull the image from the
  registry. `make up`, `make down` and `make logs` are removed; `make image` now builds the production image
  locally.

### Added

- **Container image** via Gitea Actions: `develop` → `:develop`, `main` → `:latest`, tag `vX.Y.Z` →
  `:X.Y.Z`, with version and commit as OCI labels; nothing is built on the server anymore
- **Autostart:** `restart: always` in the Compose examples, under Podman via `podman-restart.service`
- **Wiki:** new page "Container-Image"; installation, updates, LAN operation and troubleshooting describe
  operation with the image, including logging in to the private registry

### Changed

- **Appearance:** Default page title "Respawn" and new default favicon (red circular arrow); the banner
  placeholder no longer has a special rule for "Maxlan". The colors stay the same.
- The **Maxlan card** is now called the **LAN card**.
- **Sample data:** Test accounts `…@respawn.test` with password `respawn123`, sample events, team and
  album under the new name; migration `0014` renames the welcome news post
- **Wiki:** all screenshots redone, startup sequence in the architecture section, and a complete checklist
  in the tests section

## 0.1.0 – 2026-11-09

First version under the branching concept. It covers everything that had been built up to that point.

### Added

- **User accounts** with personal details (nickname, name, address, date of birth, clan), roles &
  permissions, Maxlan card (RFID for check-in) and "Nutzer übernehmen" (impersonate user)
- **Events** with a period, participant limit, minimum age and registration start; signing up and
  withdrawing, status registered/paid/Orga, participant list and registration by the Orga
- **Locations** with an address and any number of seating plans, seating plan editor with seat groups and numbers
- **Team planning** per event: attendance grid and shift plan with shift types
- **Tournaments** with versioned templates, tokens, teams with a captain, and the modes Single Elimination,
  Double Elimination with bracket reset, groups with a knockout round, Swiss system and Highscore;
  result reporting by the teams, confirmation, corrections, walkover, disqualification,
  schedule and log for the Orga
- **Content:** News with Markdown editor, articles in the footer or the "Infos" menu, versions with comparison
  and restore, media library (images without EXIF), photo gallery, team page
- **Sponsors** in the admin area with sponsorship levels
- **Appearance:** Page title, banner and favicon in the admin area, color scheme based on maxlan.de,
  responsive from smartphone to Full HD
- **Wiki** under `docs/` for participants, Orga, operators and developers, with installation guide and
  screenshots

[0.8.0]: https://github.com/teejaymir/respawn/tree/v0.8.0
[0.7.1]: https://github.com/teejaymir/respawn/tree/v0.7.1
[0.7.0]: https://github.com/teejaymir/respawn/tree/v0.7.0
