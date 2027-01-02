// Package sampledata creates sample data on the first start of the dev system,
// so that one can try out different roles right away:
//
//   - test accounts: 1 administrator, 10 orga, 20 participants – all with the
//     password SamplePassword
//   - two sample events (sampleevent.go): the test party in about three
//     weeks with registrations in all statuses and the winter LAN, whose
//     registration only opens in two weeks
//   - a sample location (samplelocation.go) with a designed
//     seating plan "Halle" (80 seats) and an empty "Halle klein"; both
//     events take place there, the test party with the seating plan "Halle"
//   - two tournament templates and two tournaments of the test party with first
//     registrations and teams (sampletournament.go)
//   - three sponsor levels and four sponsors, one without a level, one
//     inactive (samplesponsors.go)
//   - five support tickets of teilnehmer01 … teilnehmer05, mostly assigned to orga01,
//     with an internal note and one closed ticket (samplesupport.go)
//   - the recipient group "Aufbau-Team", a sent circular mail with its report and one
//     planned for the winter LAN (samplecirculars.go)
//   - two underage participant accounts to try out the minimum age
//   - LAN cards for some accounts and a few check-ins at the test party (samplecheckin.go)
//   - the mail server Mailpit (samplemail.go) and the public address
//     http://localhost:8080 (Admin → Darstellung)
//   - the welcome news (from migration 0004_news) becomes the guide: it
//     explains all accounts, the events and the access to the database (Adminer)
//
// Safeguards: the package is only called with APP_SAMPLE_DATA=true and
// APP_ENV=development (cmd/server) and only creates something as long as
// there are no users yet. A real initial setup via /setup is thus never
// overwritten, and production systems never get accounts with a known password.
package sampledata

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/auth"
	"respawn/internal/media"
	"respawn/internal/site"
)

// samplePublicURL is the public address of the dev stack (compose.dev.yaml publishes the
// app on port 8080), so links in mails and Discord messages work locally.
const samplePublicURL = "http://localhost:8080"

// SamplePassword is the password of all test accounts.
const SamplePassword = "respawn123"

// PublishedDatabasePasswords returns the database passwords everybody can read: the one deploy/.env.example contained up to version
// 0.7.1 and the one of the development system (compose.dev.yaml, Makefile).
func PublishedDatabasePasswords() []string {
	return []string{"bitte-aendern", "respawn"}
}

// EmailDomain is the domain of the addresses of all test accounts; .test is reserved for tests – mails there go nowhere.
const EmailDomain = "respawn.test"

// Roles from migration 0001_accounts to which the test accounts are assigned.
const (
	roleAdministrator = "Administrator"
	roleOrga          = "Orga"
	roleParticipant   = "Teilnehmer"
)

// samplePerson is the person behind a test account: name and nickname.
type samplePerson struct {
	FirstName string
	LastName  string
	Nickname  string
}

// orgaPeople and participantPeople are the test accounts of the orga (orga01 …
// orga10) and the participants (teilnehmer01 … teilnehmer20), in this order.
var (
	orgaPeople = []samplePerson{
		{"Lena", "Hoffmann", "Lenox"}, {"Jonas", "Becker", "J0nny"}, {"Mia", "Schulz", "MiaMaus"},
		{"Felix", "Wagner", "Felixx"}, {"Hannah", "Richter", "Hannibal"}, {"Lukas", "Klein", "Kleini"},
		{"Sophie", "Wolf", "Wölfin"}, {"Paul", "Neumann", "Paulchen"}, {"Emma", "Schwarz", "Black Emma"},
		{"Tim", "Zimmermann", "Timbo"},
	}
	participantPeople = []samplePerson{
		{"Noah", "Krüger", "Noahtron"}, {"Lea", "Hartmann", "Leaf"}, {"Ben", "Lange", "Longben"},
		{"Marie", "Werner", "Mariechen"}, {"Elias", "Krause", "Krausi"}, {"Clara", "Meier", "ClaraFall"},
		{"Finn", "Lehmann", "Finnisher"}, {"Laura", "Schmitt", "Lauri"}, {"Leon", "Schmid", "Leonidas"},
		{"Anna", "Fischer", "Fischi"}, {"Max", "Braun", "Mad Max"}, {"Julia", "Hofmann", "Jules"},
		{"Luca", "Koch", "Chefkoch"}, {"Sarah", "Weber", "Sarahnade"}, {"David", "Schäfer", "Schäfchen"},
		{"Lisa", "Bauer", "Bauerntrick"}, {"Niklas", "Vogel", "Vogelwild"}, {"Emily", "Keller", "Kellerkind"},
		{"Moritz", "Frank", "Mo"}, {"Nele", "Berger", "Bergziege"},
	}
	adminPerson = samplePerson{"Erika", "Mustermann", "Admin"}
)

// Building blocks for the addresses and clans of the test accounts; each account takes
// one entry in turn (fictitious house numbers).
var (
	sampleStreets = []string{"Hauptstraße", "Bahnhofstraße", "Schulstraße", "Gartenweg", "Lindenallee",
		"Bergstraße", "Kirchplatz", "Am Markt", "Mühlenweg"}
	sampleCities = []struct{ PostalCode, City string }{
		{"49074", "Osnabrück"}, {"48143", "Münster"}, {"33602", "Bielefeld"},
		{"49477", "Ibbenbüren"}, {"26122", "Oldenburg"}, {"28195", "Bremen"}, {"32052", "Herford"},
	}
	// sampleClans: empty entries = no clan (the clan is optional)
	sampleClans = []string{"Pixelpiraten", "", "LAN Lords", "", "Kaffeekommando"}
)

// orgaClan is the clan of all orga test accounts.
const orgaClan = "Respawn Crew"

// sampleAccount is a test account with the role it gets.
type sampleAccount struct {
	RoleName     string
	auth.Profile // including the email address used to log in
}

// sampleAccounts returns all test accounts: first the administrator, then the
// orga, then the participants. Address, birth date and clan result in turn
// from the running number – so they are the same at every start.
func sampleAccounts() []sampleAccount {
	accounts := []sampleAccount{newSampleAccount(0, "admin", adminPerson, roleAdministrator, orgaClan)}
	for i, person := range orgaPeople {
		accounts = append(accounts, newSampleAccount(len(accounts), fmt.Sprintf("orga%02d", i+1), person, roleOrga, orgaClan))
	}
	for i, person := range participantPeople {
		clan := sampleClans[i%len(sampleClans)]
		accounts = append(accounts, newSampleAccount(len(accounts), fmt.Sprintf("teilnehmer%02d", i+1), person, roleParticipant, clan))
	}
	// The last participant accounts are underage (try out the minimum age)
	for i, birthDate := range minorBirthDates {
		accounts[len(accounts)-len(minorBirthDates)+i].BirthDate = birthDate
	}
	return accounts
}

// minorBirthDates are the birth dates of the underage test accounts
// teilnehmer19 and teilnehmer20 (in this order). They cannot register
// for the test party (18+) themselves.
var minorBirthDates = []time.Time{
	time.Date(2010, 6, 15, 0, 0, 0, 0, time.UTC),
	time.Date(2011, 9, 1, 0, 0, 0, 0, time.UTC),
}

// sampleEmail returns the email address of a test account, e.g. "orga01" →
// "orga01@respawn.test".
func sampleEmail(mailbox string) string {
	return mailbox + "@" + EmailDomain
}

// newSampleAccount builds the test account with the running number accountNumber
// (0 = administrator); mailbox is the part of the email address before the @. The
// birth years lie between 1980 and 2004 (exception: minorBirthDates).
func newSampleAccount(accountNumber int, mailbox string, person samplePerson, roleName, clan string) sampleAccount {
	city := sampleCities[accountNumber%len(sampleCities)]
	return sampleAccount{
		RoleName: roleName,
		Profile: auth.Profile{
			Nickname:   person.Nickname,
			Email:      sampleEmail(mailbox),
			FirstName:  person.FirstName,
			LastName:   person.LastName,
			Street:     fmt.Sprintf("%s %d", sampleStreets[accountNumber%len(sampleStreets)], accountNumber*3+1),
			PostalCode: city.PostalCode,
			City:       city.City,
			BirthDate: time.Date(1980+accountNumber*7%25, time.Month(accountNumber*5%12+1), accountNumber*11%28+1,
				0, 0, 0, 0, time.UTC),
			Clan: clan,
		},
	}
}

// Create creates the sample data if there are no users yet; otherwise
// nothing happens – unless an earlier creation aborted halfway, then it returns
// ErrIncomplete. databaseURL is only for the guide in the news (access data
// for Adminer), location for the time of the sample events, mediaFiles is where the
// generated sponsor logos are stored. Hashing the 31 passwords takes a few seconds (bcrypt).
func Create(ctx context.Context, db *pgxpool.Pool, databaseURL string, location *time.Location, keycloakSample KeycloakSample, mediaFiles *media.Files, log *slog.Logger) error {
	// 1. Only on an empty system – otherwise there are already real or earlier accounts. A
	//    creation that aborted halfway is an error instead (see progress.go): otherwise the
	//    system would count as "not empty" and the missing rest would never be created.
	if isIncomplete, err := isCreationIncomplete(ctx, db); err != nil {
		return err
	} else if isIncomplete {
		return ErrIncomplete
	}
	authStore := auth.NewStore(db)
	userCount, err := authStore.CountUsers(ctx)
	if err != nil {
		return err
	}
	if userCount > 0 {
		return nil
	}
	started := time.Now()
	if err := markCreationStarted(ctx, db); err != nil {
		return err
	}

	// 2. Connections: Keycloak, mail server, public address
	hasKeycloak, err := saveSampleConnections(ctx, db, keycloakSample, log)
	if err != nil {
		return err
	}

	// 3. Accounts with their roles
	accountIDs, err := createSampleAccounts(ctx, authStore, hasKeycloak)
	if err != nil {
		return err
	}

	// 4. Contents: location, events, sponsors, tickets, circular mails, security incidents
	if err := createSampleContents(ctx, db, location, accountIDs, mediaFiles, log); err != nil {
		return err
	}

	// 5. Turn the welcome news into the guide
	if err := rewriteWelcomeNews(ctx, db, accountIDs.AdminID, describeDatabaseAccess(databaseURL), hasKeycloak); err != nil {
		return err
	}

	// 6. All steps done: remove the marker of the unfinished creation
	if err := markCreationFinished(ctx, db); err != nil {
		return err
	}
	// No password in the log, not even the well-known sample one (passwords are never logged);
	// it is documented in docs/entwicklung/einstieg.md
	log.Info("sample data created", "accounts", len(sampleAccounts()), "keycloak", hasKeycloak,
		"duration", time.Since(started).Round(time.Millisecond))
	return nil
}

// saveSampleConnections saves the settings of the connections to the other containers of the dev stack and
// the public address of the app, and reports whether Keycloak is one of them.
func saveSampleConnections(ctx context.Context, db *pgxpool.Pool, keycloakSample KeycloakSample, log *slog.Logger) (hasKeycloak bool, err error) {
	// 1. Keycloak (only with issuer URL and secret box); orga06-10 are then created linked and
	//    without local password
	hasKeycloak, err = saveKeycloakSettings(ctx, db, keycloakSample, log)
	if err != nil {
		return false, err
	}

	// 2. Mail server: Mailpit from compose.dev.yaml
	if err := saveMailSettings(ctx, db); err != nil {
		return false, err
	}

	// 3. Public address of the dev stack (links in mails and Discord messages)
	if err := site.StorePublicURL(ctx, db, samplePublicURL); err != nil {
		return false, err
	}
	return hasKeycloak, nil
}

// sampleAccountIDs are the IDs of the created accounts and of the roles, as the sample contents need them.
type sampleAccountIDs struct {
	AdminID        int64
	UserIDsByEmail map[string]int64 // all accounts, also the administrator
	RoleIDsByName  map[string]int64
}

// createSampleAccounts creates the test accounts: the administrator via CreateFirstAdmin (gets all
// superuser roles, as with /setup), all others with their role; at the end the orga's internal notes on
// two of them. With hasKeycloak the accounts that exist there are linked and get no local password.
func createSampleAccounts(ctx context.Context, authStore *auth.Store, hasKeycloak bool) (sampleAccountIDs, error) {
	// 1. Roles from the migration
	roleIDsByName, err := loadRoleIDs(ctx, authStore)
	if err != nil {
		return sampleAccountIDs{}, err
	}
	accountIDs := sampleAccountIDs{UserIDsByEmail: map[string]int64{}, RoleIDsByName: roleIDsByName}

	// 2. Accounts
	lanCards := sampleLANCards()
	for _, account := range sampleAccounts() {
		// Test accounts count as confirmed, so the dev stack can send notification mails
		input := auth.UserInput{
			Profile: account.Profile, IsActive: true, IsEmailConfirmed: true, LANCardID: lanCards[account.Email],
		}
		passwordHash, err := auth.HashPassword(ctx, SamplePassword)
		if err != nil {
			return sampleAccountIDs{}, fmt.Errorf("sample account %s: %w", account.Email, err)
		}
		if account.RoleName == roleAdministrator {
			if accountIDs.AdminID, err = authStore.CreateFirstAdmin(ctx, input, passwordHash); err != nil {
				return sampleAccountIDs{}, fmt.Errorf("sample account %s: %w", account.Email, err)
			}
			accountIDs.UserIDsByEmail[account.Email] = accountIDs.AdminID
			continue
		}
		roleID, exists := roleIDsByName[account.RoleName]
		if !exists {
			return sampleAccountIDs{}, fmt.Errorf("role %q missing", account.RoleName)
		}
		input.RoleIDs = []int64{roleID}
		if subject := subjectFor(account.Email); hasKeycloak && subject != "" {
			input.KeycloakSubject = subject
			passwordHash = auth.PasswordHash{}
		}
		userID, err := authStore.CreateUser(ctx, input, passwordHash)
		if err != nil {
			return sampleAccountIDs{}, fmt.Errorf("sample account %s: %w", account.Email, err)
		}
		accountIDs.UserIDsByEmail[account.Email] = userID
	}

	// 3. The orga's internal notes on two of the accounts
	if err := createSampleInternalNotes(ctx, authStore, accountIDs.UserIDsByEmail); err != nil {
		return sampleAccountIDs{}, err
	}
	return accountIDs, nil
}

// createSampleContents creates what the accounts work with, in this order: the events need the location,
// the tickets and the circular mails need the events.
func createSampleContents(ctx context.Context, db *pgxpool.Pool, location *time.Location, accountIDs sampleAccountIDs, mediaFiles *media.Files, log *slog.Logger) error {
	// 1. Sample location with seating plans, then the sample events with registrations
	sampleLocation, err := createSampleLocation(ctx, db)
	if err != nil {
		return err
	}
	if err := createSampleEvents(ctx, db, location, accountIDs.UserIDsByEmail, accountIDs.RoleIDsByName, sampleLocation, log); err != nil {
		return err
	}

	// 2. Sponsors with levels
	if err := createSampleSponsors(ctx, db, mediaFiles, accountIDs.AdminID, log); err != nil {
		return err
	}

	// 3. Support tickets of some participants
	if err := createSampleTickets(ctx, db, accountIDs.UserIDsByEmail, log); err != nil {
		return err
	}

	// 4. Circular mails: a recipient group, a sent and a planned one
	if err := createSampleCirculars(ctx, db, location, accountIDs.UserIDsByEmail, log); err != nil {
		return err
	}

	// 5. Two security incidents for the overview and the page Admin → Sicherheit
	return createSampleSecurityIncidents(ctx, db)
}

// loadRoleIDs returns the IDs of the roles, by name.
func loadRoleIDs(ctx context.Context, authStore *auth.Store) (map[string]int64, error) {
	roles, err := authStore.ListRoles(ctx)
	if err != nil {
		return nil, err
	}
	roleIDsByName := make(map[string]int64, len(roles))
	for _, role := range roles {
		roleIDsByName[role.Name] = role.ID
	}
	return roleIDsByName, nil
}
