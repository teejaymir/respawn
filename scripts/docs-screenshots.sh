#!/usr/bin/env bash
# Creates the wiki screenshots (docs/bilder/*.png) from a fresh system
# with sample data – repeatable, a second run replaces the images.
#
# Steps:
#   1. Start a throwaway Postgres (container respawn-docs, port 25434)
#   2. Build the app and start it with sample data (127.0.0.1:18090) – the docs
#      server scripts/docs-screenshots/server: the app of cmd/server against a fake
#      Discord, so the Discord pages have content, a fake SMTP server that catches
#      every mail and a fake PayPal
#   3. Log in as admin, orga and participant with curl
#   4. Create content: start tournaments, enter and report results,
#      highscores, a gallery album with images, the Discord connection with
#      linked accounts and messages, a support ticket, the mail server with a test mail,
#      a real confirmation link and e-mail rows in the queue, PayPal against the fake
#      PayPal with entry fees paid through the real flow, a refund and payments of every status,
#      a draft of a circular mail with its recipient sources, blocked logins and
#      refused registrations for Admin → Sicherheit
#   5. Start one cookie proxy per user (scripts/docs-screenshots/proxy.py)
#      and photograph the pages with a headless browser (agent-browser)
#   6. Recompress the PNGs (scripts/docs-screenshots/compress) and copy them to
#      docs/bilder/
#   At the end (also on errors, trap EXIT): stop all started processes by PID,
#   close the browser session, stop the container, delete the work directory.
#
# Requirements: go, podman, curl, python3 and agent-browser with its browser:
#   npm install -g agent-browser && agent-browser install
# One headless browser stays open for all screenshots (its own session, so other
# agent-browser sessions are not touched) instead of starting a browser per image.
#
# Call (from the repository root or from anywhere):
#   scripts/docs-screenshots.sh
#
# The dev database and the containers respawn-dev_* are never touched: everything
# runs against its own container respawn-docs, which disappears afterwards.

set -euo pipefail

# ---------- Settings ----------

repository_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
helper_dir="$repository_dir/scripts/docs-screenshots"
output_dir="$repository_dir/docs/bilder"

database_container=respawn-docs
database_port=25434
app_address=127.0.0.1:18090
app_url="http://$app_address"
sample_password=respawn123

# Accounts from internal/sampledata and the port of their cookie proxy
declare -A account_emails=(
	[admin]=admin@respawn.test
	[orga]=orga01@respawn.test
	[teilnehmer]=teilnehmer01@respawn.test
	[teamsuche]=teilnehmer05@respawn.test # not in any CS2 team yet
	[bestaetigung]=teilnehmer02@respawn.test # requests a confirmation mail (section 4k)
	# Registered, not paid yet in the sample data: pay their entry fee in section 4l
	[zahlung09]=teilnehmer09@respawn.test
	[zahlung10]=teilnehmer10@respawn.test
	[zahlung11]=teilnehmer11@respawn.test # pays, gets a refund and starts again
	[zahlung]=teilnehmer12@respawn.test   # stays registered: the card shows "Mit PayPal bezahlen"
	[gruppe]=teilnehmer17@respawn.test    # pays for themselves and two others in one payment (section 4l)
)
# "anonym" has an empty cookie file: not logged in, but through the proxy
# (lazy loading off, sections possible)
declare -A proxy_ports=([admin]=18091 [orga]=18092 [teilnehmer]=18093 [teamsuche]=18094 [anonym]=18095 [zahlung]=18096)

# Upper limits for readiness checks (1 second each) and browser calls
readiness_attempts=60
browser_timeout_seconds=60

# agent-browser session of this run: unique per process, so a parallel session of
# the user (or of another run) is never reused or closed
browser_session="respawn-docs-$$"

work_dir=$(mktemp -d -t respawn-docs-screenshots.XXXXXX)
shots_dir="$work_dir/shots"
mail_dir="$work_dir/mails" # filled by the docs server: address of the fake SMTP, received mails
mkdir -p "$shots_dir" "$work_dir/media" "$mail_dir"

started_pids=()

# ---------- Cleanup (always runs, also after errors) ----------

# cleanup stops all started processes by PID, closes the own browser session,
# stops the container and deletes the work directory. Other agent-browser
# sessions and the user's normal browser stay untouched.
cleanup() {
	local exit_code=$?
	set +e
	for pid in "${started_pids[@]}"; do
		kill "$pid" 2>/dev/null
	done
	for pid in "${started_pids[@]}"; do
		wait "$pid" 2>/dev/null
	done
	close_browser
	podman stop --ignore "$database_container" >/dev/null 2>&1
	rm -rf "$work_dir"
	if [ "$exit_code" -ne 0 ]; then
		echo "Aborted with error $exit_code – images in docs/bilder/ unchanged." >&2
	fi
	exit "$exit_code"
}
trap cleanup EXIT

# close_browser closes the browser of the own session. Harmless if it was never
# opened; the time limit keeps cleanup from hanging on a stuck browser.
close_browser() {
	if command -v agent-browser >/dev/null; then
		timeout "$browser_timeout_seconds" agent-browser --session "$browser_session" close >/dev/null 2>&1
	fi
}

# fail aborts with a message (trap cleans up).
fail() {
	echo "Error: $*" >&2
	exit 1
}

# ---------- Helper functions: database and HTTP ----------

# sql runs a query in the throwaway database and prints the result
# without header lines (one line per record, columns separated by "|").
sql() {
	podman exec "$database_container" psql -U respawn -d respawn -tAq -c "$1"
}

# require_id aborts if a determined ID is empty or not a single number
# – otherwise the script would continue with broken addresses.
require_id() {
	local label=$1 value=$2
	[[ "$value" =~ ^[0-9]+$ ]] || fail "ID for $label not found (got: '$value')"
}

# cookie_file returns the curl cookie file of an account.
cookie_file() {
	echo "$work_dir/$1.cookies"
}

# login logs an account in via curl and saves the session cookies.
login() {
	local account=$1 status
	status=$(curl -s -o /dev/null -w '%{http_code}' -c "$(cookie_file "$account")" \
		--data-urlencode "email=${account_emails[$account]}" --data-urlencode "password=$sample_password" \
		"$app_url/login")
	[ "$status" = 303 ] || [ "$status" = 302 ] || fail "Login $account: HTTP $status"
	grep -q "$(printf '\t')" "$(cookie_file "$account")" || fail "Login $account: no cookie"
}

# post_as sends an HTMX POST request as an account (further curl arguments such as
# --data-urlencode or -F follow) and aborts on an error status. HTMX,
# because the app then answers with 200 or 204 plus HX-Redirect on success and
# with 200 plus an error message on form errors – hence the response is checked additionally.
post_as() {
	local account=$1 path=$2
	shift 2
	local response_file="$work_dir/response.html" status
	status=$(curl -s -o "$response_file" -w '%{http_code}' -b "$(cookie_file "$account")" \
		-X POST -H 'HX-Request: true' "$@" "$app_url$path")
	if [[ ! "$status" =~ ^[23] ]]; then
		fail "POST $path as $account: HTTP $status – $(head -c 300 "$response_file")"
	fi
	if grep -q 'class="field__error"\|class="alert alert--error"' "$response_file"; then
		fail "POST $path as $account: form error – $(grep -o 'error"[^>]*>[^<]*' "$response_file" | head -3)"
	fi
}

# wait_until_reachable waits, for a limited time, until an address responds.
wait_until_reachable() {
	local url=$1 label=$2
	for ((attempt = 1; attempt <= readiness_attempts; attempt++)); do
		if curl -s -o /dev/null "$url"; then
			return 0
		fi
		sleep 1
	done
	fail "$label not reachable after $readiness_attempts s"
}

# ---------- 1. Throwaway database ----------

# Check the browser first – otherwise the script would only fail after building and
# filling the system
command -v agent-browser >/dev/null ||
	fail "agent-browser not found – install it with: npm install -g agent-browser && agent-browser install"

# Detect occupied ports (connecting via /dev/tcp only succeeds if someone
# is listening there) – otherwise the script would talk to a foreign service
for port in "${app_address##*:}" "${proxy_ports[@]}" "$database_port"; do
	if (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null; then
		fail "Port $port is already in use"
	fi
done

echo "1. Starting database $database_container"
# Remove leftovers of an aborted run – only the own container
podman rm -f --ignore "$database_container" >/dev/null
podman run -d --rm --name "$database_container" -e POSTGRES_USER=respawn -e POSTGRES_PASSWORD=respawn \
	-e POSTGRES_DB=respawn -p "127.0.0.1:$database_port:5432" docker.io/library/postgres:18-alpine >/dev/null
# Query over TCP: during the first initialization Postgres only listens on the
# Unix socket, a pg_isready without -h would report "ready" too early.
for ((attempt = 1; attempt <= readiness_attempts; attempt++)); do
	if podman exec "$database_container" pg_isready -q -h 127.0.0.1 -U respawn; then
		break
	fi
	[ "$attempt" -lt "$readiness_attempts" ] || fail "database not ready"
	sleep 1
done

# ---------- 2. Build and start the app ----------

echo "2. Building the app and starting it with sample data"
# The docs server is cmd/server plus a fake Discord (see its package comment); a throwaway
# APP_SECRET_KEY, because bot token and client secret are only stored encrypted.
# APP_TRUSTED_PROXIES lets section 4 send requests from made-up client addresses.
(cd "$repository_dir" && go build -o "$work_dir/app" ./scripts/docs-screenshots/server)
secret_key=$(od -An -tx1 -N32 /dev/urandom | tr -d ' \n')
DATABASE_URL="postgres://respawn:respawn@127.0.0.1:$database_port/respawn?sslmode=disable" \
	APP_ADDR="$app_address" APP_ENV=development APP_SAMPLE_DATA=true APP_SECRET_KEY="$secret_key" \
	APP_TRUSTED_PROXIES=127.0.0.1 MEDIA_DIR="$work_dir/media" DOCS_MAIL_DIR="$mail_dir" "$work_dir/app" >"$work_dir/app.log" 2>&1 &
started_pids+=($!)
wait_until_reachable "$app_url/healthz" "App"

# ---------- 3. Log in ----------

echo "3. Logging in as admin, orga and participant"
for account in "${!account_emails[@]}"; do
	login "$account"
done

# ---------- 4. Create content ----------

echo "4. Starting tournaments and entering results"

# IDs of the sample data
event_id=$(sql "SELECT id FROM events WHERE name = 'Respawn Testparty'")
require_id "Event" "$event_id"
event_admin_path="/management/events/$event_id"

# tournament_id returns the ID of a sample tournament of the test party.
tournament_id() {
	local id
	id=$(sql "SELECT id FROM tournaments WHERE event_id = $event_id AND name = '$1'")
	require_id "Turnier $1" "$id"
	echo "$id"
}
rocket_league_id=$(tournament_id "Rocket League Cup")
counter_strike_id=$(tournament_id "CS2 Clanwar")
double_elimination_id=$(tournament_id "Trackmania Cup")
groups_id=$(tournament_id "FIFA Turnier")
swiss_id=$(tournament_id "Schach Open")
highscore_id=$(tournament_id "Trackmania Zeitjagd")

# team_of returns the team of an account (email) in a tournament.
team_of() {
	local tournament=$1 email=$2 id
	id=$(sql "SELECT e.team_id FROM tournament_entries e JOIN users u ON u.id = e.user_id
		WHERE e.tournament_id = $tournament AND u.email = '$email'")
	require_id "Team von $email" "$id"
	echo "$id"
}

# post_match_as sends a form of a match (post_as with the match ID before the fields). The app wants to
# know which teams the page showed (team1_id, team2_id) and answers 409 without them.
post_match_as() {
	local account=$1 path=$2 match_id=$3 team_ids
	shift 3
	team_ids=$(sql "SELECT team1_id || ' ' || team2_id FROM tournament_matches WHERE id = $match_id")
	post_as "$account" "$path" "$@" \
		--data-urlencode "team1_id=${team_ids% *}" --data-urlencode "team2_id=${team_ids#* }"
}

# enter_score, as orga, enters a result such as 3:1 for a match.
enter_score() {
	local tournament=$1 match_id=$2 result=$3
	post_match_as orga "$event_admin_path/tournaments/$tournament/matches/$match_id/score" "$match_id" \
		--data-urlencode "score1=${result%:*}" --data-urlencode "score2=${result#*:}"
}

# enter_scores, as orga, enters up to limit open matches (both teams are fixed)
# with alternating results; matches of the team skipped_team (empty =
# none) stay open. Results from the list, in turn; a draw only
# if the tournament allows it.
enter_scores() {
	local tournament=$1 limit=$2 skipped_team=${3:-0}
	shift 3
	local results=("$@") match_id entered=0
	while [ "$entered" -lt "$limit" ]; do
		match_id=$(sql "SELECT id FROM tournament_matches WHERE tournament_id = $tournament
			AND status = 'pending' AND team1_id IS NOT NULL AND team2_id IS NOT NULL
			AND $skipped_team NOT IN (team1_id, team2_id) ORDER BY time_slot, id LIMIT 1")
		[ -n "$match_id" ] || break
		enter_score "$tournament" "$match_id" "${results[$((entered % ${#results[@]}))]}"
		entered=$((entered + 1))
	done
}

# 4a. teilnehmer01 still registers for the time trial before the start, so that its
# tournament page shows the submission form
post_as teilnehmer "/events/$event_id/tournaments/$highscore_id/registration"

# 4b. Start all tournaments except the CS2 clan war (it stays in registration
# for "Team gründen/beitreten")
for tournament in "$rocket_league_id" "$double_elimination_id" "$groups_id" "$swiss_id" "$highscore_id"; do
	post_as orga "$event_admin_path/tournaments/$tournament/start"
done

# 4c. Rocket League Cup: enter everything possible – the match of
# teilnehmer01 stays open for "Ergebnis melden"
participant_rocket_league_team=$(team_of "$rocket_league_id" teilnehmer01@respawn.test)
enter_scores "$rocket_league_id" 10 "$participant_rocket_league_team" 3:1 2:3 3:0

# 4d. Trackmania Cup (double elimination): all matches until the end, so that the
# screenshot shows the finished bracket with the placement (8 teams: at most
# 15 matches; the limit is only an upper bound, enter_scores stops when
# no open match with two teams is left)
enter_scores "$double_elimination_id" 30 0 2:1 0:2 2:0 1:2

# 4e. FIFA tournament (groups): enter the group matches without teilnehmer01
# (with draws); teilnehmer01 reports one of them itself – the orga still has
# to confirm it (match page)
participant_groups_team=$(team_of "$groups_id" teilnehmer01@respawn.test)
enter_scores "$groups_id" 20 "$participant_groups_team" 2:1 1:1 0:3 2:2 3:1
reported_match_id=$(sql "SELECT id FROM tournament_matches WHERE tournament_id = $groups_id AND status = 'pending'
	AND $participant_groups_team IN (team1_id, team2_id) ORDER BY time_slot, id LIMIT 1")
require_id "FIFA-Spiel von teilnehmer01" "$reported_match_id"
post_match_as teilnehmer "/events/$event_id/tournaments/$groups_id/matches/$reported_match_id/report" "$reported_match_id" \
	--data-urlencode own_score=2 --data-urlencode opponent_score=1
other_group_match_id=$(sql "SELECT id FROM tournament_matches WHERE tournament_id = $groups_id AND status = 'pending'
	AND $participant_groups_team IN (team1_id, team2_id) ORDER BY time_slot, id LIMIT 1")
if [ -n "$other_group_match_id" ]; then
	enter_score "$groups_id" "$other_group_match_id" 1:1
fi

# 4f. Chess Open (Swiss system): round 1 completely (with draws), draw
# round 2 and play part of it
enter_scores "$swiss_id" 3 0 1:0 1:1 0:1
post_as orga "$event_admin_path/tournaments/$swiss_id/swiss-rounds"
enter_scores "$swiss_id" 2 0 0:1 1:0

# 4g. Trackmania time trial: the orga enters times (confirmed right away),
# teilnehmer01 submits one time (confirmed) and a better one (still open)
highscore_path="$event_admin_path/tournaments/$highscore_id/highscores"
for entry in "teilnehmer07@respawn.test 1:24,512" "teilnehmer08@respawn.test 1:22,907" \
	"orga03@respawn.test 1:26,031" "orga06@respawn.test 1:23,778"; do
	post_as orga "$highscore_path" --data-urlencode "team_id=$(team_of "$highscore_id" "${entry% *}")" \
		--data-urlencode "score=${entry#* }" --data-urlencode "note=Vor Ort gesehen"
done
post_as teilnehmer "/events/$event_id/tournaments/$highscore_id/highscores" --data-urlencode "score=1:25,340"
submitted_entry_id=$(sql "SELECT id FROM tournament_highscore_entries WHERE tournament_id = $highscore_id
	AND status = 'submitted' ORDER BY id LIMIT 1")
require_id "eingereichte Zeit" "$submitted_entry_id"
post_as orga "$highscore_path/$submitted_entry_id/confirmation"
post_as teilnehmer "/events/$event_id/tournaments/$highscore_id/highscores" --data-urlencode "score=1:23,105" \
	--data-urlencode "note=Screenshot liegt beim Turnierleiter"

# 4h. Gallery: a published album with the test images from test/e2e
echo "   Creating gallery album"
post_as admin /admin/gallery --data-urlencode "title=Respawn Sommer-LAN" \
	--data-urlencode "description=Eindrücke vom letzten Sommer." --data-urlencode "event_date=2026-07-18" \
	--data-urlencode status=published
album_id=$(sql "SELECT id FROM gallery_albums WHERE title = 'Respawn Sommer-LAN'")
require_id "Album" "$album_id"
testdata_dir="$repository_dir/test/e2e/testdata"
post_as admin "/admin/gallery/$album_id/upload" -F "file=@$testdata_dir/landschaft.jpg" \
	-F "file=@$testdata_dir/portrait.jpg" -F "file=@$testdata_dir/foto-exif.jpg" -F "file=@$testdata_dir/grafik.png"

# 4i. Discord: set up the connection step by step against the fake Discord of the docs
# server (IDs as in scripts/docs-screenshots/server/main.go), link two accounts by SQL (the
# OAuth round trip needs a browser), synchronise and fill the message queue
echo "   Setting up Discord"
discord_guild_id=900000000000000001
discord_channel_id=900000000000000020
post_as admin /admin/settings/discord/bot --data-urlencode "bot_token=test-bot-token"
post_as admin /admin/settings/discord/server --data-urlencode "guild_id=$discord_guild_id"
post_as admin /admin/settings/appearance/public-url --data-urlencode "public_url=$app_url"
post_as admin /admin/settings/discord/login --data-urlencode "client_secret=test-client-secret"
# Ticket posts go to #general and mention "LAN Orga"; new news posts go to #general too and
# mention "Player"
post_as admin /admin/settings/discord/options --data-urlencode "announcement_channel_id=$discord_channel_id" \
	--data-urlencode is_nickname_sync_enabled=on --data-urlencode notifies_tournament_start=on \
	--data-urlencode notifies_next_match=on --data-urlencode "ticket_channel_id=900000000000000021" \
	--data-urlencode "ticket_mention_role_id=900000000000000012" --data-urlencode notifies_ticket_created=on \
	--data-urlencode notifies_ticket_user_reply=on --data-urlencode notifies_ticket_direct_messages=on \
	--data-urlencode "news_channel_id=900000000000000021" \
	--data-urlencode "news_mention_role_id=900000000000000013" --data-urlencode notifies_news_published=on
# Administrator → "Moderator" (above the bot, with Administrator: both warnings),
# Orga → "LAN Orga", Teilnehmer → "Player"
role_mapping=()
for pair in "Administrator:900000000000000011" "Orga:900000000000000012" "Teilnehmer:900000000000000013"; do
	respawn_role_id=$(sql "SELECT id FROM roles WHERE name = '${pair%%:*}'")
	require_id "Rolle ${pair%%:*}" "$respawn_role_id"
	role_mapping+=(--data-urlencode "discord_role_id_$respawn_role_id=${pair#*:}")
done
post_as admin /admin/settings/discord/roles "${role_mapping[@]}"
post_as admin /admin/settings/discord/activation --data-urlencode is_enabled=on
for pair in "teilnehmer01@respawn.test:900000000000000031:pixelpete:Pixel Pete" \
	"orga01@respawn.test:900000000000000032:nightowl:Night Owl"; do
	IFS=: read -r link_email link_discord_id link_username link_display_name <<<"$pair"
	sql "INSERT INTO discord_links (user_id, discord_user_id, username, display_name, is_guild_member)
		SELECT id, '$link_discord_id', '$link_username', '$link_display_name', true FROM users WHERE email = '$link_email'"
done
post_as admin /admin/settings/discord/sync
# The Discord server card in the sidebar of the public pages: switched on with the white logo at the top
# (the form always sends one of the three choices) and an invite channel; saving refreshes the card, so
# the pages below already show the fake server's name, icon and counts
post_as admin /admin/settings/discord/server-card --data-urlencode is_server_card_enabled=on \
	--data-urlencode server_card_header=logo_white --data-urlencode "invite_channel_id=$discord_channel_id"
# Message queue of the Rocket League Cup: sent, waiting and dropped rows
participant_id=$(sql "SELECT id FROM users WHERE email = 'teilnehmer01@respawn.test'")
orga_id=$(sql "SELECT id FROM users WHERE email = 'orga01@respawn.test'")
other_participant_id=$(sql "SELECT id FROM users WHERE email = 'teilnehmer02@respawn.test'")
for pair in "Teilnehmer:$participant_id" "Orga:$orga_id" "Teilnehmer 02:$other_participant_id"; do
	require_id "${pair%%:*}" "${pair#*:}"
done
sql "INSERT INTO notification_messages (channel, kind, recipient_user_id, tournament_id, team_id, created_at, expires_at,
		next_attempt_at, attempt_count, sent_at, dropped_reason) VALUES
	('discord', 'channel_tournament_started', NULL, $rocket_league_id, NULL, now() - interval '50 minutes',
		now() + interval '70 minutes', now(), 1, now() - interval '50 minutes', ''),
	('discord', 'tournament_started', $participant_id, $rocket_league_id, $participant_rocket_league_team,
		now() - interval '50 minutes', now() + interval '70 minutes', now(), 1, now() - interval '50 minutes', ''),
	('discord', 'tournament_started', $orga_id, $rocket_league_id, NULL, now() - interval '50 minutes',
		now() + interval '70 minutes', now(), 1, NULL, 'direct_messages_blocked'),
	('discord', 'tournament_started', $other_participant_id, $rocket_league_id, NULL, now() - interval '50 minutes',
		now() + interval '70 minutes', now(), 0, NULL, 'not_in_guild'),
	('discord', 'next_match', $other_participant_id, $rocket_league_id, NULL, now() - interval '30 minutes',
		now() + interval '90 minutes', now(), 0, NULL, 'outdated'),
	('discord', 'next_match', $participant_id, $rocket_league_id, $participant_rocket_league_team, now() - interval '3 minutes',
		now() + interval '117 minutes', now() + interval '2 minutes', 1, NULL, '')"

# 4j. Support: teilnehmer01 writes a second ticket (the sample data already has one with an
# answer and an internal note of orga01), so the member list shows two rows; Discord is on,
# so the ticket also queues a channel post
echo "   Writing a support ticket"
support_category_id=$(sql "SELECT id FROM support_categories WHERE name = 'Turniere'")
require_id "Support-Kategorie" "$support_category_id"
post_as teilnehmer /support/new --data-urlencode "subject=Rocket League: Gegner nicht erschienen" \
	--data-urlencode "category_id=$support_category_id" --data-urlencode "event_id=$event_id" \
	--data-urlencode "body=Unser Gegner im Rocket League Cup ist nicht da. Was sollen wir tun?"

# 4k. E-mail: point Admin → E-Mail at the fake SMTP of the docs server and send a test mail
# (the status then shows "Kein Fehler …"); teilnehmer02 loses its confirmed address and
# requests a confirmation mail – the real app flow creates the token, the script reads it
# from the received mail and only passes it to the browser (never printed). Afterwards the
# settings get presentable example values; the docs server runs no tickers, so nothing is
# sent from there on and the e-mail rows of the queue stay as inserted.
echo "   Setting up e-mail"
fake_smtp_address=$(cat "$mail_dir/address")
post_as admin /admin/settings/mail --data-urlencode is_enabled=on --data-urlencode "host=${fake_smtp_address%:*}" \
	--data-urlencode "port=${fake_smtp_address##*:}" --data-urlencode encryption=none \
	--data-urlencode "from_address=respawn@respawn.test" --data-urlencode "from_name=Respawn"
post_as admin /admin/settings/mail/test
sql "UPDATE users SET email_confirmed_at = NULL WHERE email = '${account_emails[bestaetigung]}'" >/dev/null
post_as bestaetigung /account/confirm-email/resend
confirmation_token=""
for ((attempt = 1; attempt <= readiness_attempts; attempt++)); do
	confirmation_token=$(python3 -I - "$mail_dir" "${account_emails[bestaetigung]}" <<'PYTHON'
import email, email.policy, pathlib, re, sys
mail_dir, recipient = pathlib.Path(sys.argv[1]), sys.argv[2]
for mail_file in sorted(mail_dir.glob("*.eml")):
    message = email.message_from_bytes(mail_file.read_bytes(), policy=email.policy.default)
    if recipient not in str(message["To"]):
        continue
    text = message.get_body(preferencelist=("plain",)).get_content()
    found = re.search(r"/account/confirm-email\?token=([A-Za-z0-9_-]+)", text)
    if found:
        print(found.group(1))
PYTHON
	)
	[ -z "$confirmation_token" ] || break
	sleep 1
done
[ -n "$confirmation_token" ] || fail "no confirmation mail for ${account_emails[bestaetigung]}"
post_as admin /admin/settings/mail --data-urlencode is_enabled=on --data-urlencode "host=smtp.example.org" \
	--data-urlencode port=587 --data-urlencode encryption=starttls --data-urlencode "username=respawn@example.org" --data-urlencode "password=example-password" \
	--data-urlencode "from_address=respawn@example.org" --data-urlencode "from_name=Respawn LAN" \
	--data-urlencode "reply_to_address=orga@example.org" --data-urlencode requires_confirmed_addresses=on
# E-mail rows of the queue: sent, waiting and dropped
mail_ticket_id=$(sql "SELECT id FROM support_tickets WHERE subject = 'Kein Netzwerk an Platz A-12'")
require_id "Ticket" "$mail_ticket_id"
sql "INSERT INTO notification_messages (channel, kind, recipient_user_id, tournament_id, team_id, ticket_id, event_id,
		created_at, expires_at, next_attempt_at, attempt_count, sent_at, dropped_reason) VALUES
	('email', 'event_registered', $participant_id, NULL, NULL, NULL, $event_id, now() - interval '3 hours',
		now() + interval '21 hours', now(), 1, now() - interval '3 hours', ''),
	('email', 'tournament_started', $participant_id, $rocket_league_id, $participant_rocket_league_team, NULL, NULL,
		now() - interval '50 minutes', now() + interval '70 minutes', now(), 1, now() - interval '50 minutes', ''),
	('email', 'support_team_ticket_created', $orga_id, NULL, NULL, $mail_ticket_id, NULL, now() - interval '40 minutes',
		now() + interval '23 hours', now(), 1, now() - interval '40 minutes', ''),
	('email', 'ticket_staff_reply', $participant_id, NULL, NULL, $mail_ticket_id, NULL, now() - interval '20 minutes',
		now() + interval '23 hours', now(), 1, now() - interval '20 minutes', ''),
	('email', 'tournament_started', $other_participant_id, $rocket_league_id, NULL, NULL, NULL,
		now() - interval '50 minutes', now() + interval '70 minutes', now(), 0, NULL, 'email_unconfirmed'),
	('email', 'next_match', $participant_id, $rocket_league_id, $participant_rocket_league_team, NULL, NULL,
		now() - interval '3 minutes', now() + interval '117 minutes', now() + interval '2 minutes', 1, NULL, '')" >/dev/null

# 4l. PayPal: Admin → PayPal against the fake PayPal of the docs server (its fixed credentials,
# sandbox), then entry fees through the real flow – "Mit PayPal bezahlen" (plain form, no
# HTMX), the fake checkout page approves and sends back to the return route, which captures.
# teilnehmer11 gets a refund and starts a new payment without approving it; the other
# statuses of the payment list come by SQL (they need a PayPal outcome the script cannot
# steer). The queued payment mails count as sent, like the other rows of the queue.
echo "   Setting up PayPal and paying entry fees"
post_as admin /admin/settings/paypal --data-urlencode is_enabled=on --data-urlencode mode=sandbox \
	--data-urlencode client_id=respawn-test-client --data-urlencode client_secret=respawn-test-secret
post_as admin /admin/settings/paypal/test

# pay_entry_fee pays the entry fee of the test party as an account. -d '' instead of -X POST,
# so curl follows the 303 answers with GET (to the checkout page, back to the return route and
# on to the event page); without -c the flash of the return stays in curl and is used up by
# the last request, so no later screenshot shows it.
pay_entry_fee() {
	local account=$1 final_url
	final_url=$(curl -s -o /dev/null -w '%{url_effective}' -L --max-redirs 5 -b "$(cookie_file "$account")" \
		-d '' "$app_url/events/$event_id/payment")
	[ "$final_url" = "$app_url/events/$event_id" ] || fail "payment of $account ended at $final_url"
}
for account in zahlung09 zahlung10 zahlung11; do
	pay_entry_fee "$account"
	paid_status=$(sql "SELECT a.status FROM event_attendees a JOIN users u ON u.id = a.user_id
		WHERE a.event_id = $event_id AND u.email = '${account_emails[$account]}'")
	[ "$paid_status" = paid ] || fail "$account not paid after the payment (status '$paid_status')"
done
refunded_user_id=$(sql "SELECT id FROM users WHERE email = '${account_emails[zahlung11]}'")
require_id "teilnehmer11" "$refunded_user_id"
post_as admin "$event_admin_path/attendees/$refunded_user_id/refund"
# A new payment that waits for the approval (only the start, the redirect is not followed)
started_status=$(curl -s -o /dev/null -w '%{http_code}' -b "$(cookie_file zahlung11)" -d '' "$app_url/events/$event_id/payment")
[ "$started_status" = 303 ] || fail "starting a payment of zahlung11: HTTP $started_status"

# One payment for three people: teilnehmer17 pays for themselves, teilnehmer18 and teilnehmer16.
# The three are registered by the orga first (the payment only takes registered people who have not
# paid); teilnehmer14 and 15 are registered too, they are the people added in the screenshot of
# "Clan-Anmeldung". teilnehmer18 then gets a refund of their share only, so the payment
# is "partially refunded" in the payment list.
for number in 14 15 16 17 18; do
	registered_user_id=$(sql "SELECT id FROM users WHERE email = 'teilnehmer$number@respawn.test'")
	require_id "teilnehmer$number" "$registered_user_id"
	post_as orga "$event_admin_path/attendees" --data-urlencode "user_id=$registered_user_id" --data-urlencode status=registered
done
group_nickname_18=$(sql "SELECT nickname FROM users WHERE email = 'teilnehmer18@respawn.test'")
group_nickname_16=$(sql "SELECT nickname FROM users WHERE email = 'teilnehmer16@respawn.test'")
group_final_url=$(curl -s -o /dev/null -w '%{url_effective}' -L --max-redirs 5 -b "$(cookie_file gruppe)" \
	--data-urlencode "nickname=$group_nickname_18" --data-urlencode "nickname=$group_nickname_16" \
	-d is_self_included=true "$app_url/events/$event_id/payment")
[ "$group_final_url" = "$app_url/events/$event_id" ] || fail "group payment ended at $group_final_url"
refunded_share_user_id=$(sql "SELECT id FROM users WHERE email = 'teilnehmer18@respawn.test'")
post_as admin "$event_admin_path/attendees/$refunded_share_user_id/refund"

# The orga gives teilnehmer16 back 20 of the 25 euros directly at PayPal: a request to the fake that Respawn does not
# see. The page "In PayPal erstattet" then shows it, and section 5 records it before the payment list is photographed.
fake_paypal_url=$(sed -n 's/.*msg="docs server started".* paypal=\([^ ]*\).*/\1/p' "$work_dir/app.log")
[ -n "$fake_paypal_url" ] || fail "address of the fake PayPal not found in the log"
partly_refunded_share=$(sql "SELECT s.payment_id || ' ' || s.id || ' ' || p.paypal_capture_id FROM event_payment_shares s
	JOIN event_payments p ON p.id = s.payment_id JOIN users u ON u.id = s.user_id
	WHERE s.event_id = $event_id AND s.status = 'completed' AND u.email = 'teilnehmer16@respawn.test'")
read -r paypal_refund_payment_id paypal_refund_share_id paypal_refund_capture_id <<<"$partly_refunded_share"
require_id "payment of teilnehmer16" "$paypal_refund_payment_id"
fake_paypal_token=$(curl -s -u respawn-test-client:respawn-test-secret -d grant_type=client_credentials "$fake_paypal_url/v1/oauth2/token" \
	| python3 -I -c 'import json, sys; print(json.load(sys.stdin)["access_token"])')
curl -s -f -o /dev/null -H "Authorization: Bearer $fake_paypal_token" -H 'Content-Type: application/json' -H 'PayPal-Request-Id: docs-refund-by-hand' \
	-d '{"amount": {"value": "20.00", "currency_code": "EUR"}}' "$fake_paypal_url/v2/payments/captures/$paypal_refund_capture_id/refund" \
	|| fail "refund at the fake PayPal"

# teilnehmer13 is registered by the orga; its payment is still checked by PayPal (pending).
# teilnehmer14 to 16: declined, not captured because the event was full, expired.
pending_user_id=$(sql "SELECT id FROM users WHERE email = 'teilnehmer13@respawn.test'")
require_id "teilnehmer13" "$pending_user_id"
post_as orga "$event_admin_path/attendees" --data-urlencode "user_id=$pending_user_id" --data-urlencode status=registered
# A payment and its one share (the payer pays for themselves) are inserted together
sql "WITH new_payments AS (
		INSERT INTO event_payments (event_id, payer_user_id, amount_cents, is_sandbox, paypal_order_id, paypal_capture_id,
			status, not_captured_reason, created_at, updated_at)
		SELECT $event_id, u.id, 2500, true, payment.order_id, payment.capture_id, payment.status, payment.reason,
			now() - payment.age, now() - payment.age
		FROM (VALUES
			('teilnehmer13@respawn.test', '5DOCS13ORDER0001', '7DOCS13CAPTURE01', 'pending', '', interval '25 minutes'),
			('teilnehmer14@respawn.test', '5DOCS14ORDER0001', '7DOCS14CAPTURE01', 'declined', '', interval '2 days'),
			('teilnehmer15@respawn.test', '5DOCS15ORDER0001', NULL, 'not_captured', 'event_full', interval '1 day'),
			('teilnehmer16@respawn.test', '5DOCS16ORDER0001', NULL, 'expired', '', interval '4 days')
		) AS payment (email, order_id, capture_id, status, reason, age)
		JOIN users u ON u.email = payment.email
		RETURNING id, payer_user_id, amount_cents, status, not_captured_reason, created_at)
	INSERT INTO event_payment_shares (payment_id, event_id, user_id, amount_cents, status, not_captured_reason,
		created_at, updated_at)
	SELECT id, $event_id, payer_user_id, amount_cents, status, not_captured_reason, created_at, created_at
	FROM new_payments" >/dev/null
sql "UPDATE notification_messages SET sent_at = now(), attempt_count = 1
	WHERE kind IN ('event_payment_completed', 'event_payment_refunded') AND sent_at IS NULL" >/dev/null

# Web-Push: switched on (the keys are generated) and one device for the participant of the screenshots.
# The address is on the one host the docs server allows (127.0.0.1, see server/main.go); the keys are
# the example of RFC 8291, appendix A. Nothing is ever sent from here.
echo "   Setting up push"
post_as admin /admin/settings/push --data-urlencode is_enabled=on --data-urlencode "contact=mailto:orga@example.org"
post_as teilnehmer /account/push/subscriptions -A "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Mobile Safari/537.36" \
	--data-urlencode "endpoint=http://127.0.0.1:9/push/docs-handy" \
	--data-urlencode "p256dh=BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4" \
	--data-urlencode "auth=BTBZMqHH6r4Tts7J_aSIgg"

# Circular mails: besides the sent and the planned one of the sample data, a draft with two
# recipient sources for the editor and the confirmation page
echo "   Writing a circular mail"
circular_group_id=$(sql "SELECT id FROM circular_groups WHERE name = 'Aufbau-Team'")
require_id "Empfängergruppe" "$circular_group_id"
sent_circular_id=$(sql "SELECT id FROM circular_mails WHERE status = 'sent'")
require_id "Gesendete Rundmail" "$sent_circular_id"
post_as orga /management/circulars --data-urlencode "subject=Pizzabestellung am Samstag" --data-urlencode "body=Hallo zusammen,

am Samstag bestellen wir **um 18 Uhr** gemeinsam Pizza. Wer mitessen will:

- bis 16 Uhr am Einlass in die Liste eintragen
- Geld passend mitbringen

Alle Zeiten stehen auf der [Eventseite](/events/$event_id).

Eure Orga"
draft_circular_id=$(sql "SELECT id FROM circular_mails WHERE subject = 'Pizzabestellung am Samstag'")
require_id "Rundmail-Entwurf" "$draft_circular_id"
post_as orga "/management/circulars/$draft_circular_id/sources" --data-urlencode kind=event \
	--data-urlencode "event_id=$event_id" --data-urlencode statuses=paid --data-urlencode statuses=orga
post_as orga "/management/circulars/$draft_circular_id/sources" --data-urlencode kind=group \
	--data-urlencode "group_id=$circular_group_id"

# A short scheduled news post for the news editor: with it the card "Rundmail" below the editor
# fits into the picture, and a scheduled post shows on no public page
post_as orga /management/news --data-urlencode "title=Die Anmeldung zur Winter-LAN öffnet bald" \
	--data-urlencode "body=In zwei Wochen öffnet die Anmeldung zur **Winter-LAN**. Merkt euch den Termin!" \
	--data-urlencode status=scheduled --data-urlencode "publish_at=$(date -d '+12 days' +%Y-%m-%dT18:00)"
scheduled_news_id=$(sql "SELECT id FROM news WHERE title = 'Die Anmeldung zur Winter-LAN öffnet bald'")
require_id "Geplante News" "$scheduled_news_id"

# A published news post that was already announced (push and Discord), for the news editor card
# "Veröffentlichung" with the line "Bereits angekündigt am …". It is created with the switch off
# and the announcement is recorded before the switch goes on, so the ticker never sends it and
# no message appears in any queue list.
post_as orga /management/news --data-urlencode "title=Die Anmeldung zur Winter-LAN ist geöffnet" \
	--data-urlencode "body=Ab sofort könnt ihr euch zur **Winter-LAN** anmelden. Wir freuen uns auf euch!" \
	--data-urlencode status=published
announced_news_id=$(sql "SELECT id FROM news WHERE title = 'Die Anmeldung zur Winter-LAN ist geöffnet'")
require_id "Angekündigte News" "$announced_news_id"
sql "INSERT INTO notification_news_announcements (news_id, announced_at) VALUES ($announced_news_id, now() - interval '5 minutes')"
sql "UPDATE news SET notifies_on_publish = true WHERE id = $announced_news_id"

# Blocks and incidents for Admin → Sicherheit, from the address ranges reserved for documentation.
# post_from sends an anonymous form from a made-up client address; a refusal is what is wanted
# here, so the status is not checked.
post_from() {
	local client_address=$1 path=$2
	shift 2
	curl -s -o /dev/null -X POST -H "X-Forwarded-For: $client_address" "$@" "$app_url$path"
}

# A registration with the filled honeypot field, then violations of the content security policy:
# one twice, so that the list shows it once
post_from 198.51.100.23 /register --data-urlencode "email=angebote@example.com" --data-urlencode "website=https://example.com"
for _ in 1 2; do
	post_from 203.0.113.45 /csp-report -H 'Content-Type: application/csp-report' --data \
		'{"csp-report":{"document-uri":"https://lan.example.org/news","violated-directive":"script-src-elem","blocked-uri":"https://example.net/addon.js"}}'
done
# fail_logins types a wrong password: fail_logins <client address> <e-mail> <count>
fail_logins() {
	local client_address=$1 email=$2 count=$3 attempt
	for ((attempt = 1; attempt <= count; attempt++)); do
		post_from "$client_address" /login --data-urlencode "email=$email" --data-urlencode "password=falsch"
	done
}
# A participant who was blocked and let in again, then one who is still blocked and an unknown address
fail_logins 192.0.2.14 teilnehmer07@respawn.test 5
unblock_path=$(curl -s -b "$(cookie_file admin)" "$app_url/admin/security" |
	grep -o '/admin/security/blocks/[0-9a-f]*/unblock' | head -1)
[ -n "$unblock_path" ] || fail "no active block on /admin/security"
post_as admin "$unblock_path"
fail_logins 2001:db8:4a::17 unbekannt@example.org 5
fail_logins 192.0.2.31 teilnehmer04@respawn.test 5

# ---------- 5. Start proxies ----------

echo "5. Starting cookie proxies"
: >"$(cookie_file anonym)"
for account in "${!proxy_ports[@]}"; do
	python3 "$helper_dir/proxy.py" "${proxy_ports[$account]}" "$app_url" "$(cookie_file "$account")" \
		>>"$work_dir/proxy.log" 2>&1 &
	started_pids+=($!)
done
for account in "${!proxy_ports[@]}"; do
	wait_until_reachable "http://127.0.0.1:${proxy_ports[$account]}/healthz" "Proxy $account"
done

# ---------- 6. Screenshots ----------

# run_browser sends one command to the browser of the own session (the first call
# starts the headless browser). Output goes to the browser log in the work directory –
# it can contain the address with the confirmation token and is deleted at the end.
# Each call is limited to browser_timeout_seconds, so an unreachable page cannot
# hang the script.
run_browser() {
	timeout "$browser_timeout_seconds" agent-browser --session "$browser_session" "$@" >>"$work_dir/browser.log" 2>&1
}

# shoot photographs a page: shoot <file> <account> <width> <height> <path>
# The browser fetches the page via the account's proxy; the viewport has the given
# size and the screenshot shows exactly that, from the start of the page (sections
# further down with ?docs_section=<id>, see proxy.py). The browser's own cookies
# play no part: the proxy forwards only the cookies of its account, so one browser
# can visit the proxies of all accounts.
shoot() {
	local file_name=$1 account=$2 width=$3 height=$4 path=$5
	local base_url="http://127.0.0.1:${proxy_ports[$account]}"
	# A confirmation token in the address stays out of the output
	local shown_path=$path
	[[ "$shown_path" != *token=* ]] || shown_path="${shown_path%%token=*}token=…"
	echo "   $file_name ($account, ${width}×$height) $shown_path"

	# Viewport before loading, so the page lays out at its final width right away
	run_browser set viewport "$width" "$height" || fail "viewport for $file_name (see browser log)"
	run_browser open "$base_url$path" || fail "page of $file_name not loaded (see browser log)"
	run_browser screenshot "$shots_dir/$file_name" || fail "no screenshot $file_name (see browser log)"
	[ -s "$shots_dir/$file_name" ] || fail "no screenshot $file_name (see browser log)"
}

echo "6. Screenshots"
# IDs for the addresses
location_id=$(sql "SELECT location_id FROM seating_plans WHERE name = 'Halle'")
seating_plan_id=$(sql "SELECT id FROM seating_plans WHERE name = 'Halle'")
orga_role_id=$(sql "SELECT id FROM roles WHERE name = 'Orga'")
news_id=$(sql "SELECT id FROM news ORDER BY id LIMIT 1")
sponsor_id=$(sql "SELECT id FROM sponsors WHERE is_active ORDER BY id LIMIT 1")
template_id=$(sql "SELECT template_id FROM tournament_template_versions WHERE name = 'FIFA Gruppen' LIMIT 1")
team_id=$(sql "SELECT id FROM tournament_teams WHERE tournament_id = $counter_strike_id AND name = 'Pixelpiraten'")
support_ticket_id=$(sql "SELECT id FROM support_tickets WHERE subject = 'Kein Netzwerk an Platz A-12'")
for pair in "Location:$location_id" "Sitzplan:$seating_plan_id" "Rolle:$orga_role_id" "News:$news_id" \
	"Sponsor:$sponsor_id" "Vorlage:$template_id" "Team:$team_id" "Ticket:$support_ticket_id"; do
	require_id "${pair%%:*}" "${pair#*:}"
done
public_tournament_path="/events/$event_id/tournaments"
admin_tournament_path="$event_admin_path/tournaments"

# The built-in look follows the colour scheme of the browser: the screenshots are taken dark, a
# few of them again by day further down (a headless browser would otherwise ask for light)
run_browser set media dark || fail "dark colour scheme (see browser log)"

# Participants
shoot startseite.png teilnehmer 1100 1000 /
# 1400 px high: card and seat map (teilnehmer01 sits on A-12), then the start of the tournaments
shoot event-seite.png teilnehmer 1100 1400 "/events/$event_id"
shoot event-platzwahl.png teilnehmer 1100 1000 "/events/$event_id?docs_section=event-seats"
# The question before somebody changes their seat: a click on a free seat opens the dialog of the page
echo "   event-platzwahl-rueckfrage.png (teamsuche, 1100×640) /events/$event_id (a free seat clicked)"
run_browser set viewport 1100 640 || fail "viewport for event-platzwahl-rueckfrage.png (see browser log)"
run_browser open "http://127.0.0.1:${proxy_ports[teamsuche]}/events/$event_id?docs_section=event-seats" \
	|| fail "page of event-platzwahl-rueckfrage.png not loaded (see browser log)"
run_browser click 'button[name=seat][value=A-05]' || fail "clicking a free seat (see browser log)"
run_browser screenshot "$shots_dir/event-platzwahl-rueckfrage.png" || fail "no screenshot event-platzwahl-rueckfrage.png (see browser log)"
[ -s "$shots_dir/event-platzwahl-rueckfrage.png" ] || fail "no screenshot event-platzwahl-rueckfrage.png (see browser log)"
# Team planning on the event page: only team members see the attendance grid
shoot teamplanung-anwesenheit.png orga 1100 700 "/events/$event_id?docs_section=event-team-presence"
shoot smartphone-teamplanung-anwesenheit.png orga 390 844 "/events/$event_id?docs_section=event-team-presence"
shoot meine-lan.png teilnehmer 480 1800 /dashboard
shoot registrierung.png anonym 1100 1000 /register
# The whole page, so both columns are in the picture
shoot mein-konto.png teilnehmer 1100 2066 /account
shoot mein-konto-discord.png teilnehmer 1100 240 "/account?docs_section=discord-section"
shoot turnier-single-elimination.png teilnehmer 1100 1100 "$public_tournament_path/$rocket_league_id"
shoot turnier-ergebnis-melden.png teilnehmer 1100 620 "$public_tournament_path/$rocket_league_id?docs_section=tournament-bracket"
shoot turnier-double-elimination.png teilnehmer 1100 1300 "$public_tournament_path/$double_elimination_id?docs_section=tournament-bracket"
shoot turnier-gruppen.png teilnehmer 1100 1100 "$public_tournament_path/$groups_id"
shoot turnier-schweizer-system.png teilnehmer 1100 1100 "$public_tournament_path/$swiss_id"
shoot turnier-highscore.png teilnehmer 1100 1100 "$public_tournament_path/$highscore_id"
shoot turnier-team-gruenden.png teamsuche 1100 900 "$public_tournament_path/$counter_strike_id"
shoot turnier-team-kapitaen.png teilnehmer 1100 600 "$public_tournament_path/$counter_strike_id?docs_section=tournament-participation"
shoot event-bezahlen.png zahlung 1100 700 "/events/$event_id"
# "Clan-Anmeldung": the list only exists after the form was posted, so the page is opened,
# two nicknames are typed and added with Enter (the first submit button of the form is "Hinzufügen";
# HTMX swaps the list), then the screenshot follows. The browser posts through the proxy of the account.
echo "   event-bezahlen-andere.png (zahlung, 1100×1100) /events/$event_id/payment/others (two people added)"
for number in 14 15; do
	nickname_to_add=$(sql "SELECT nickname FROM users WHERE email = 'teilnehmer$number@respawn.test'")
	[ -n "$nickname_to_add" ] || fail "nickname of teilnehmer$number missing"
	if [ "$number" = 14 ]; then
		run_browser set viewport 1100 1100 || fail "viewport for event-bezahlen-andere.png (see browser log)"
		run_browser open "http://127.0.0.1:${proxy_ports[zahlung]}/events/$event_id/payment/others" \
			|| fail "page of event-bezahlen-andere.png not loaded (see browser log)"
	fi
	run_browser fill "#new-nickname" "$nickname_to_add" || fail "typing nickname $number (see browser log)"
	run_browser press Enter || fail "adding nickname $number (see browser log)"
	run_browser wait 1000 || fail "waiting after adding nickname $number (see browser log)"
done
run_browser screenshot "$shots_dir/event-bezahlen-andere.png" || fail "no screenshot event-bezahlen-andere.png (see browser log)"
[ -s "$shots_dir/event-bezahlen-andere.png" ] || fail "no screenshot event-bezahlen-andere.png (see browser log)"
shoot mein-konto-benachrichtigungen.png teilnehmer 1100 700 "/account?docs_section=notifications-form"
shoot mein-konto-push.png teilnehmer 1100 290 "/account?docs_section=push-devices"
shoot e-mail-bestaetigen.png anonym 1100 700 "/account/confirm-email?token=$confirmation_token"
shoot support-tickets.png teilnehmer 1100 700 /support
shoot support-ticket.png teilnehmer 1100 1100 "/support/$support_ticket_id"
shoot support-neues-ticket.png teilnehmer 1100 1000 /support/new
shoot galerie.png anonym 1100 800 /gallery
shoot galerie-album.png anonym 1100 900 "/gallery/$album_id"

# Orga & admin
shoot admin-uebersicht.png admin 1100 950 /admin
shoot admin-nutzer.png admin 1100 1250 /admin/users
# The card "Interne Notiz" of an account: internal/sampledata wrote a note for teilnehmer03
noted_user_id=$(sql "SELECT id FROM users WHERE email = 'teilnehmer03@respawn.test'")
require_id "teilnehmer03" "$noted_user_id"
shoot admin-nutzer-notiz.png admin 1100 760 "/admin/users/$noted_user_id"
shoot admin-rollen-und-rechte.png admin 1100 1100 "/admin/roles/$orga_role_id"
# High enough that the card "Rundmail" below the versions is in the picture
shoot admin-news-editor.png admin 1100 1860 "/management/news/$scheduled_news_id"
shoot admin-news-benachrichtigung.png admin 1100 1440 "/management/news/$announced_news_id"
shoot admin-rundmails.png orga 1100 660 /management/circulars
shoot admin-rundmail-editor.png orga 1100 1500 "/management/circulars/$draft_circular_id"
shoot admin-rundmail-senden.png orga 1100 1400 "/management/circulars/$draft_circular_id/send"
shoot admin-rundmail-bericht.png orga 1100 1000 "/management/circulars/$sent_circular_id"
shoot admin-rundmail-gruppe.png orga 1100 920 "/management/circular-groups/$circular_group_id"
shoot admin-mediathek.png admin 1100 800 /admin/media
shoot admin-darstellung.png admin 1100 1000 /admin/settings/appearance
# 1560 px high, so the card "PayPal-Zahlungen" below the seat assignment and the tournaments is in the picture
shoot admin-event.png orga 1100 1560 "$event_admin_path"
# The choice "Kostet Eintritt" / "Eintritt frei" of the event form, with the amount
shoot admin-event-eintritt.png orga 1100 400 "$event_admin_path/edit?docs_section=event-entry-fee-choice"
# The card "Sichtbarkeit" of the event form, on the sample event that only the role Orga sees
restricted_event_id=$(sql "SELECT id FROM events WHERE name = 'Orgalan'")
require_id "Orgalan" "$restricted_event_id"
shoot admin-event-sichtbarkeit.png orga 1100 620 "/management/events/$restricted_event_id/edit?docs_section=event-visibility"
# Check-in desk (orga01 has events.check_in): the list on a laptop and on a wide screen, the
# panel that a scan of the LAN card of teilnehmer03 opens (card from internal/sampledata), and a
# search for somebody who is not registered: the hit and their panel with "Anmelden"
# (teilnehmer19 is underage, so nothing above registers that account)
shoot check-in-kasse.png orga 1100 900 "/management/check-in/$event_id"
shoot check-in-kasse-breit.png orga 1920 900 "/management/check-in/$event_id"
shoot check-in-person.png orga 1100 1280 "/management/check-in/$event_id?q=0004100005"
walk_in_id=$(sql "SELECT id FROM users WHERE email = 'teilnehmer19@respawn.test'")
require_id "teilnehmer19" "$walk_in_id"
walk_in_query=$(python3 -I -c 'import sys, urllib.parse; print(urllib.parse.quote(sys.argv[1]))' \
	"$(sql "SELECT nickname FROM users WHERE id = $walk_in_id")")
shoot check-in-vor-ort.png orga 1100 700 "/management/check-in/$event_id/attendees/$walk_in_id?q=$walk_in_query"
shoot admin-event-platzvergabe.png orga 1100 1300 "$event_admin_path/seats"
# The list of people with "Zuweisen"/"Umsetzen" and "Freigeben", and the two pages on which a seat is
# picked: for teilnehmer07 (paid, no seat yet) and to block a seat
shoot admin-event-platzvergabe-liste.png orga 1100 760 "$event_admin_path/seats?docs_section=seat-holders"
# The card of the blocked seats with its button "Platz sperren" (the sample plan blocks A-01 and D-20)
shoot admin-event-platzvergabe-gesperrt.png orga 1100 300 "$event_admin_path/seats?docs_section=seat-blocks"
assign_id=$(sql "SELECT id FROM users WHERE email = 'teilnehmer07@respawn.test'")
require_id "teilnehmer07" "$assign_id"
shoot admin-event-platzvergabe-zuweisen.png orga 1100 1000 "$event_admin_path/seats/assign?user_id=$assign_id"
shoot admin-event-platzvergabe-sperren.png orga 1100 1000 "$event_admin_path/seats/blocks/new"
# What the orga refunded directly at PayPal (section 4l): first the page that asks PayPal, then the list with the entry
paypal_refund_path="$event_admin_path/payments/$paypal_refund_payment_id/paypal-refund"
shoot admin-event-in-paypal-erstattet.png admin 1100 760 "$paypal_refund_path?share_id=$paypal_refund_share_id"
post_as admin "$paypal_refund_path" --data-urlencode "share_id=$paypal_refund_share_id" --data-urlencode amount=20
curl -s -o /dev/null -b "$(cookie_file admin)" "$app_url$event_admin_path/payments" # uses up the flash
shoot admin-event-zahlungen.png admin 1100 1900 "$event_admin_path/payments"
# Admin (has payments.refund, so "Erstatten" shows); the search for "teilnehmer1" finds
# teilnehmer10 (paid with PayPal), 11 and 12 (registered) and 13 (PayPal still checks)
shoot admin-event-teilnehmer.png admin 1100 900 "$event_admin_path?q=teilnehmer1&docs_section=event-attendees"
shoot admin-location.png orga 1100 1000 "/management/locations/$location_id"
shoot admin-sitzplan-editor.png orga 1100 1000 "/management/locations/$location_id/seating-plans/$seating_plan_id"
shoot admin-teamplanung-anwesenheit.png orga 1100 1000 "$event_admin_path/team"
shoot admin-teamplanung-schichten.png orga 1100 1000 "$event_admin_path/team?docs_section=teamplan-shifts"
shoot admin-turniervorlage.png orga 1100 1200 "/management/tournament-templates/$template_id/edit"
shoot admin-turnier.png orga 1100 1100 "$admin_tournament_path/$rocket_league_id"
shoot admin-turnier-spiel.png orga 1100 1100 "$admin_tournament_path/$groups_id/matches/$reported_match_id"
shoot admin-turnier-team.png orga 1100 1000 "$admin_tournament_path/$counter_strike_id/teams/$team_id"
# The tournament flow only exists for running tournaments (the Trackmania Cup is
# finished); the Rocket League Cup plays the third-place match before the final, so the
# schedule selection shows "Spiel um Platz 3" and "Finale" as separate time slots
shoot admin-turnierablauf.png orga 1100 620 "$admin_tournament_path/$rocket_league_id?docs_section=tournament-control"
shoot admin-turnier-protokoll.png orga 1100 700 "$admin_tournament_path/$swiss_id?docs_section=tournament-log"
shoot admin-highscore.png orga 1100 1000 "$admin_tournament_path/$highscore_id?docs_section=tournament-bracket"
shoot admin-support.png orga 1100 800 /management/support
shoot admin-support-ticket.png orga 1100 1300 "/management/support/$support_ticket_id"
shoot admin-support-kategorien.png orga 1100 900 /management/support-categories
shoot admin-sponsoren.png orga 1100 800 /management/sponsors
shoot admin-sponsor.png orga 1100 900 "/management/sponsors/$sponsor_id"
shoot sponsoren-seitenleiste.png anonym 1100 900 /news
shoot discord-banner.png teilnehmer 1100 900 /news
# Discord: the whole setup page with the checklist filled in (the non-HTMX address of the
# checklist renders the full page), the roles step, the message queue
shoot admin-discord.png admin 1100 1400 /admin/settings/discord/checks
shoot admin-discord-rollen.png admin 1100 700 "/admin/settings/discord/checks?docs_section=discord-step-roles"
shoot admin-discord-tickets.png admin 1100 1500 "/admin/settings/discord/checks?docs_section=discord-step-options"
shoot admin-discord-nachrichten.png admin 1100 1000 /admin/settings/discord/messages
shoot admin-discord-banner.png admin 1100 900 "/admin/settings/discord/checks?docs_section=discord-step-server-card"
shoot admin-discord-schritt-4.png admin 1100 650 "/admin/settings/discord/checks?docs_section=discord-step-login"
shoot admin-e-mail.png admin 1100 1790 /admin/settings/mail
shoot admin-e-mail-nachrichten.png admin 1100 900 /admin/settings/mail/messages
# Presentable values on Admin → PayPal (the secret stays); nothing calls PayPal from here on
post_as admin /admin/settings/paypal --data-urlencode is_enabled=on --data-urlencode mode=sandbox \
	--data-urlencode client_id=AbC1dEf2GhI3jKl4MnO5pQr6StU7vWx8YzA9bCd0EfG1hIj2KlM3nOp4QrS5tUv6WxY7z
shoot admin-paypal.png admin 1100 1180 /admin/settings/paypal
shoot admin-push.png admin 1100 1000 /admin/settings/push
shoot admin-sicherheit.png admin 1100 1000 /admin/security
shoot admin-agpl.png admin 1100 1050 /admin/settings/agpl # with the footer, the link is the point
# The second factor: some accounts have a code, and the session of the admin counts as proven, so that the switches can be used. The secret is only a
# filler, nobody logs in with it. The address of the numbers shows the whole page with them in it.
sql "INSERT INTO user_second_factors (user_id, secret_ciphertext, last_used_step)
	SELECT id, 'docs', 0 FROM users WHERE email = '${account_emails[admin]}' OR email ~ '^orga0[1-68]@'" >/dev/null
sql "UPDATE sessions SET second_factor = 'app_code' WHERE user_id = (SELECT id FROM users WHERE email = '${account_emails[admin]}')" >/dev/null
shoot admin-zwei-faktor.png admin 1100 1000 /admin/settings/second-factor/accounts

# Smartphone
shoot smartphone-startseite.png teilnehmer 390 844 /
shoot smartphone-turnierbaum.png teilnehmer 390 844 "$public_tournament_path/$rocket_league_id?docs_section=tournament-bracket"
shoot smartphone-mein-konto.png teilnehmer 390 844 /account

# Seeding list with the preview of the start: only exists in the registration phase. All
# shots of the running Rocket League Cup are taken by now, so it is reset (the bracket goes,
# teams stay) and two participants are seeded – teilnehmer01 first, then the team with
# the lowest ID among the others.
post_as orga "$admin_tournament_path/$rocket_league_id/reset" --data-urlencode "reason=Doku"
second_seeded_team=$(sql "SELECT id FROM tournament_teams WHERE tournament_id = $rocket_league_id
	AND id <> $participant_rocket_league_team ORDER BY id LIMIT 1")
require_id "Zweites gesetztes Team" "$second_seeded_team"
post_as orga "$admin_tournament_path/$rocket_league_id/seeding" --data-urlencode "team_id=$participant_rocket_league_team"
post_as orga "$admin_tournament_path/$rocket_league_id/seeding" --data-urlencode "team_id=$second_seeded_team"
shoot admin-turnier-setzliste.png orga 1100 1250 "$admin_tournament_path/$rocket_league_id?docs_section=tournament-seeding"

# Schedule card in the registration phase: the sample data give the Rocket League Cup a changeover
# time of 10 minutes and the break "Abendessen" (Saturday 18:00-19:00), so the card shows both
# and the preview of the rounds with the break between them.
shoot admin-turnier-zeitplan.png orga 1100 790 "$admin_tournament_path/$rocket_league_id?docs_section=tournament-schedule"

# Drawn state: the seeded teams are drawn (the seeding list stays), the tournament is not
# started yet. The picture starts at the bracket card and runs down through the Teams card with
# the start button; the schedule card shows the table of the round times, one start field per round.
post_as orga "$admin_tournament_path/$rocket_league_id/draw"
shoot admin-turnier-ausgelost.png orga 1100 1330 "$admin_tournament_path/$rocket_league_id?docs_section=tournament-bracket"
shoot admin-turnier-rundenzeiten.png orga 1100 910 "$admin_tournament_path/$rocket_league_id?docs_section=tournament-schedule"

# The built-in look by day
run_browser set media light || fail "light colour scheme (see browser log)"
shoot startseite-hell.png teilnehmer 1100 1000 /
shoot event-platzwahl-hell.png teilnehmer 1100 1000 "/events/$event_id?docs_section=event-seats"
shoot mein-konto-farbschema.png teilnehmer 1100 266 "/account?docs_section=color-mode-form"

# ---------- 7. Compress and copy ----------

echo "7. Compressing and copying to docs/bilder/"
(cd "$repository_dir" && go run ./scripts/docs-screenshots/compress "$shots_dir"/*.png)
mkdir -p "$output_dir"
cp "$shots_dir"/*.png "$output_dir"/
echo "Done: $(find "$shots_dir" -name '*.png' | wc -l) images in docs/bilder/ ($(du -sh "$output_dir" | cut -f1))"
