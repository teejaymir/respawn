//go:build e2e

package e2e

// Sperrfolgen der Rundmails (Issue #203) und die Services, die sie brauchen. Die Helfer (crossLocks, heldRole,
// deleteAccount …) stehen in lock_order_test.go.

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"respawn/internal/auth"
	"respawn/internal/circulars"
	"respawn/internal/events"
	"respawn/internal/media"
	"respawn/internal/news"
	"respawn/internal/notifications"
	"respawn/internal/payments"
	"respawn/internal/seats"
	"respawn/internal/support"
	"respawn/internal/tournaments"
)

// ---------- Services wie in internal/app ----------

// lockPublicURL ist die öffentliche Adresse der Dienste in den Sperrtests.
const lockPublicURL = "https://sperren.example.org"

// lockMailServer lässt Rundmails zu, ohne einen Mailserver zu haben: Die Tests reihen nur ein. Testmails
// verschickt hier niemand, dafür steht die eingebettete leere Schnittstelle.
type lockMailServer struct{ circulars.MailServer }

// IsEnabled sagt, dass eine Mail hinausgehen könnte.
func (lockMailServer) IsEnabled() bool { return true }

// PublicURL ist die Adresse der Links.
func (lockMailServer) PublicURL() string { return lockPublicURL }

// lockSupport baut den Service der Tickets, ohne dass jemand von seinen Änderungen erfährt.
func (s *suite) lockSupport() *support.Service {
	return support.NewService(s.db, auth.NewStore(s.db), s.appLogger)
}

// lockCirculars baut den Service der Rundmails mit seiner Warteschlange.
func (s *suite) lockCirculars() *circulars.Service {
	_, service := s.lockNotifications()
	return service
}

// lockNotifications baut den Kern der Benachrichtigungen und die Rundmails wie internal/app, aber ohne
// Kanal: Er reiht ein und versendet nichts.
func (s *suite) lockNotifications() (*notifications.Service, *circulars.Service) {
	accounts := auth.NewStore(s.db)
	circularService := circulars.NewService(s.db, accounts, lockMailServer{}, s.appLogger)
	core := notifications.NewService(notifications.Dependencies{DB: s.db, Tournaments: tournaments.NewService(s.db, s.appLogger),
		Support: s.lockSupport(), Events: events.NewService(events.Dependencies{DB: s.db, Log: s.appLogger}),
		Payments: payments.NewService(s.db, accounts, nil, nil, nil, s.appLogger), Seats: seats.NewService(s.db, s.appLogger),
		Circulars: circularService, News: news.NewService(s.db, nil, s.appLogger), Accounts: accounts,
		PublicURL: lockMailServer{}.PublicURL, TimeZone: s.appConfig.Location, Log: s.appLogger})
	circularService.UseQueue(core)
	return core, circularService
}

// lockCurrentUser ist das angemeldete Konto mit dieser ID, wie es die Services bekommen.
func lockCurrentUser(userID int64, nickname string) *auth.CurrentUser {
	return &auth.CurrentUser{User: auth.User{ID: userID, Profile: auth.Profile{Nickname: nickname}}}
}

// lockSender legt ein Konto an, das Rundmails senden darf, und liefert seine ID.
func (s *suite) lockSender(t *testing.T, nickname string) int64 {
	t.Helper()
	userID := s.lockUser(t, nickname)
	roleID := s.lockID(t, "INSERT INTO roles (name) VALUES ('Senderecht ' || $1) RETURNING id", nickname)
	s.exec(t, "INSERT INTO role_permissions (role_id, permission) SELECT $1, unnest(ARRAY['management.access', 'circulars.send'])", roleID)
	s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", userID, roleID)
	return userID
}

// ---------- Rundmails ----------

// testLocksCircularSource fügt einer Rundmail ein Event, eine Gruppe und eine Rolle als Empfänger hinzu, die gerade
// gelöscht werden, und einer Gruppe ein solches Konto: Das meldet die Seite wie eine Auswahl, die es nicht gibt, statt mit 500.
func (s *suite) testLocksCircularSource(t *testing.T) {
	circularID := s.lockID(t, "INSERT INTO circular_mails (subject, body, author_name) VALUES ('Sperre Quelle', 'Hallo', 'Sperrautor') RETURNING id")
	eventID := s.lockEvent(t, "Sperre Quelle", "registered")
	groupID := s.lockID(t, "INSERT INTO circular_groups (name) VALUES ('Sperre Quelle') RETURNING id")
	roleID := s.lockID(t, "INSERT INTO roles (name) VALUES ('Sperre Quelle') RETURNING id")
	for _, source := range []struct {
		name, deletion string
		id             int64
		input          circulars.SourceInput
	}{
		{"Event", "DELETE FROM events WHERE id = $1", eventID, circulars.SourceInput{Kind: circulars.SourceEvent, EventID: eventID, Statuses: []string{"registered"}}},
		{"Gruppe", "DELETE FROM circular_groups WHERE id = $1", groupID, circulars.SourceInput{Kind: circulars.SourceGroup, GroupID: groupID}},
		{"Rolle", "DELETE FROM roles WHERE id = $1", roleID, circulars.SourceInput{Kind: circulars.SourceRole, RoleID: roleID}},
	} {
		added := s.duringDeletion(t, source.deletion, source.id, lockSide{source.name + " als Empfänger", func(ctx context.Context) string {
			return outcomeOf(s.lockCirculars().AddSource(ctx, circularID, source.input))
		}})
		s.check(t, source.name+" als Empfänger, gerade gelöscht: gibt es nicht", circulars.ErrReferenceNotFound.Error(), added)
	}
	s.exec(t, "DELETE FROM circular_mails WHERE id = $1", circularID)

	memberID, joinedGroupID := s.lockUser(t, "SperrMitglied"), s.lockID(t, "INSERT INTO circular_groups (name) VALUES ('Sperre Mitglied') RETURNING id")
	joined := s.duringDeletion(t, "DELETE FROM users WHERE id = $1", memberID, lockSide{"Konto in Gruppe", func(ctx context.Context) string {
		return outcomeOf(s.lockCirculars().AddMember(ctx, joinedGroupID, memberID))
	}})
	s.check(t, "Konto in Gruppe, gerade gelöscht: gibt es nicht", circulars.ErrMemberNotFound.Error(), joined)
	s.exec(t, "DELETE FROM circular_groups WHERE id = $1", joinedGroupID)
}

// testLocksCirculars versendet Rundmails, während ein Konto daraus gelöscht wird: erst das der
// Autorin, die ihre Mail auch selbst bekommt, dann das eines Empfängers.
func (s *suite) testLocksCirculars(t *testing.T) {
	service := s.lockCirculars()
	// prepare legt eine Rundmail an die Rolle von leaving an, in der auch staying ist
	prepare := func(subject string, author, leaving, staying int64) (circularID int64, held heldRow) {
		held = s.heldRole(t, leaving)
		s.exec(t, "INSERT INTO user_roles (user_id, role_id) SELECT $2, role_id FROM user_roles WHERE user_id = $1", leaving, staying)
		circularID = s.lockID(t, `INSERT INTO circular_mails (subject, body, author_user_id, author_name) VALUES ($1, 'Hallo', $2, 'Sperrautor') RETURNING id`, subject, author)
		s.exec(t, `INSERT INTO circular_mail_sources (circular_mail_id, kind, role_id, role_name)
			SELECT $1, 'role', role_id, 'Sperrrolle' FROM user_roles WHERE user_id = $2`, circularID, leaving)
		return circularID, held
	}
	// frozen liefert Status und Empfänger der Rundmail, dazu die eingereihten Mails
	frozen := func(circularID int64) string {
		return s.queryText(t, `SELECT status || '|' || (SELECT string_agg(user_id::text, ',') FROM circular_mail_recipients WHERE circular_mail_id = $1)
			|| '|' || (SELECT string_agg(recipient_user_id::text, ',') FROM notification_messages WHERE circular_mail_id = $1)
			|| '|' || (SELECT matched_count || '/' || recipient_count FROM circular_mail_sources WHERE circular_mail_id = $1)
			FROM circular_mails WHERE id = $1`, circularID)
	}

	// Sofort senden: sperrt die Rundmail und dann die Konten der Empfänger
	author, recipient, sender := s.lockUser(t, "SperrAutorin"), s.lockUser(t, "SperrLeser"), s.lockSender(t, "SperrSender")
	circularID, held := prepare("Sperre Autorin", author, author, recipient)
	deleted, sent := s.crossLocks(t, held, s.deleteAccount(t, author),
		lockSide{"Rundmail senden", func(ctx context.Context) string {
			count, err := service.SendNow(ctx, lockCurrentUser(sender, "SperrSender"), circularID, 0)
			return strconv.Itoa(count) + ":" + outcomeOf(err)
		}})
	s.check(t, "Konto der Autorin löschen und Rundmail senden: gelöscht, an die übrigen gesendet", "/admin/users|1:ok", deleted+"|"+sent)
	reader := strconv.FormatInt(recipient, 10)
	s.check(t, "… nur der verbliebene Empfänger zählt", "sent|"+reader+"|"+reader+"|1/1", frozen(circularID))

	// Geplanter Versand: Ein Empfänger verschwindet, nachdem die Quellen gelesen sind
	leaving := s.lockUser(t, "SperrGeher")
	circularID, held = prepare("Sperre Empfänger", sender, leaving, recipient)
	s.exec(t, "UPDATE circular_mails SET status = 'scheduled', scheduled_at = now() - interval '1 minute', sender_user_id = $2, sender_name = 'SperrSender' WHERE id = $1",
		circularID, sender)
	deleted, sent = s.crossLocks(t, held, s.deleteAccount(t, leaving),
		lockSide{"Geplante Rundmail senden", func(ctx context.Context) string {
			count, err := service.SendDue(ctx, circularID)
			return strconv.Itoa(count) + ":" + outcomeOf(err)
		}})
	s.check(t, "Konto eines Empfängers löschen und geplant senden: gelöscht, an die übrigen gesendet", "/admin/users|1:ok", deleted+"|"+sent)
	s.check(t, "… nur der verbliebene Empfänger zählt", "sent|"+reader+"|"+reader+"|1/1", frozen(circularID))

	s.testLocksCircularAndNewsDeletion(t)
	s.testLocksCircularSender(t)
	s.testLocksCircularSaving(t)
	s.testLocksCircularImages(t)
	s.testLocksCircularFromDeletedNews(t)
}

// lockCircular legt einen Entwurf an die Rolle von recipient an (vorher s.heldRole) und liefert seine ID.
func (s *suite) lockCircular(t *testing.T, subject string, author, recipient int64) int64 {
	t.Helper()
	circularID := s.lockID(t, `INSERT INTO circular_mails (subject, body, author_user_id, author_name)
		VALUES ($1, 'Hallo', $2, 'Sperrautor') RETURNING id`, subject, author)
	s.exec(t, `INSERT INTO circular_mail_sources (circular_mail_id, kind, role_id, role_name)
		SELECT $1, 'role', role_id, 'Sperrrolle' FROM user_roles WHERE user_id = $2`, circularID, recipient)
	return circularID
}

// testLocksCircularSender löscht das Konto, das gerade eine Rundmail sendet oder plant: Es geht nichts raus,
// und die Antwort sagt, dass das Konto nicht mehr senden darf.
func (s *suite) testLocksCircularSender(t *testing.T) {
	author, reader := s.lockUser(t, "SperrAbsenderautor"), s.lockUser(t, "SperrAbsenderleser")
	s.heldRole(t, reader)
	// deleteDuring löscht das Konto leaving, während es die Rundmail sendet oder plant
	deleteDuring := func(action string, leaving int64, want string, run func(ctx context.Context, circularID int64) string) {
		circularID := s.lockCircular(t, "Sperre Konto "+action, author, reader)
		deleted, answered := s.crossLocks(t, s.heldRole(t, leaving), s.deleteAccount(t, leaving),
			lockSide{"Rundmail " + action, func(ctx context.Context) string { return run(ctx, circularID) }})
		s.check(t, "Konto löschen und damit Rundmail "+action+": gelöscht, abgelehnt", "/admin/users|"+want, deleted+"|"+answered)
		s.check(t, "… die Rundmail bleibt ein Entwurf ohne Empfänger", "draft||0", s.queryText(t, `SELECT status || '|' || sender_name || '|' ||
			(SELECT count(*) FROM circular_mail_recipients WHERE circular_mail_id = $1) FROM circular_mails WHERE id = $1`, circularID))
	}

	leaving := s.lockSender(t, "SperrSendet")
	deleteDuring("senden", leaving, circulars.ErrSenderNotPermitted.Error(), func(ctx context.Context, circularID int64) string {
		_, err := s.lockCirculars().SendNow(ctx, lockCurrentUser(leaving, "SperrSendet"), circularID, 0)
		return outcomeOf(err)
	})

	// Planen geht auch bei ausgeschaltetem Mailserver, deshalb hier über die Seite
	planner, plannerID := s.createAccountWithRole(t, "Sperre Planung", "SperrPlant", "sperrplant@sperren.example.org", "management.access", "circulars.send")
	form := formValues("edit_count", "0", "timing", "at", "scheduled_at", time.Now().Add(48*time.Hour).In(s.appConfig.Location).Format("2006-01-02T15:04"))
	leaving, err := strconv.ParseInt(plannerID, 10, 64)
	if err != nil {
		t.Fatalf("konto-ID: %v", err)
	}
	deleteDuring("planen", leaving, "403 Du darfst keine Rundmails (mehr) senden.", func(_ context.Context, circularID int64) string {
		answer := planner.postHTMX(t, "/management/circulars/"+strconv.FormatInt(circularID, 10)+"/send", form)
		return answer.code() + " " + strings.TrimSpace(answer.Body)
	})
}

// testLocksCircularAndNewsDeletion löscht eine News, während die Rundmail daraus gesendet wird. Das Senden
// hält die Rundmail, das Löschen die News und wartet auf die Rundmail: Schriebe das Senden die Zeile ein
// zweites Mal, prüfte PostgreSQL auch den Verweis auf die News neu und bräuchte sie dafür.
func (s *suite) testLocksCircularAndNewsDeletion(t *testing.T) {
	author, reader, sender := s.lockUser(t, "SperrNewsautor"), s.lockUser(t, "SperrNewsleser"), s.lockSender(t, "SperrNewsSender")
	s.heldRole(t, reader)
	newsID := s.lockNews(t, "Sperre gesendete News", author)
	circularID := s.lockCircular(t, "Sperre gesendete News", author, reader)
	s.exec(t, "UPDATE circular_mails SET source_news_id = $2 WHERE id = $1", circularID, newsID)
	service := s.lockCirculars()

	// Das Senden wartet zuerst auf das Konto des Empfängers und hält dabei die Rundmail
	sent, removed := s.crossLocks(t, heldRow{"SELECT 1 FROM users WHERE id = $1 FOR UPDATE", []any{reader}},
		lockSide{"Rundmail aus News senden", func(ctx context.Context) string {
			count, err := service.SendNow(ctx, lockCurrentUser(sender, "SperrNewsSender"), circularID, 0)
			return strconv.Itoa(count) + ":" + outcomeOf(err)
		}},
		lockSide{"News löschen", func(ctx context.Context) string {
			return outcomeOf(news.NewService(s.db, nil, s.appLogger).Delete(ctx, newsID))
		}})
	s.check(t, "Rundmail aus News senden und News löschen: gesendet und gelöscht", "1:ok|ok", sent+"|"+removed)
	s.check(t, "… mit Absender, ohne Verweis auf die News", "sent|SperrNewsSender|true|0", s.queryText(t, `
		SELECT status || '|' || sender_name || '|' || (source_news_id IS NULL)::text || '|' || (SELECT count(*) FROM news WHERE id = $2)
		FROM circular_mails WHERE id = $1`, circularID, newsID))
}

// loadedCircular liefert den Entwurf samt dem Stand, mit dem ein Formular ihn speichern würde.
func (s *suite) loadedCircular(t *testing.T, circularID int64) circulars.CircularMail {
	t.Helper()
	circular, err := circulars.NewStore(s.db).Get(context.Background(), circularID)
	if err != nil {
		t.Fatalf("rundmail laden: %v", err)
	}
	return circular
}

// saveCircular speichert den Entwurf mit dem Betreff und Verweisen auf die Bilder.
func (s *suite) saveCircular(circular circulars.CircularMail, subject string, mediaIDs ...string) lockSide {
	body := "Hallo"
	for _, mediaID := range mediaIDs {
		body += "\n\n![Bild](/media/" + mediaID + ")"
	}
	return lockSide{"Rundmail speichern (" + subject + ")", func(ctx context.Context) string {
		_, err := s.lockCirculars().Update(ctx, circular.ID, circular.UpdatedAt, circulars.Input{Subject: subject, Body: body})
		return outcomeOf(err)
	}}
}

// testLocksCircularSaving speichert einen Entwurf, während das Konto der Autorin gelöscht wird, zweimal
// gleichzeitig und während er gesendet wird.
func (s *suite) testLocksCircularSaving(t *testing.T) {
	author, reader, sender := s.lockUser(t, "SperrEntwurf"), s.lockUser(t, "SperrEntwurfleser"), s.lockSender(t, "SperrEntwurfsender")
	s.heldRole(t, reader)
	circularID := s.lockCircular(t, "Sperre Entwurf", author, reader)
	describe := func() string {
		return s.queryText(t, "SELECT subject || '|' || status || '|' || (author_user_id IS NULL)::text FROM circular_mails WHERE id = $1", circularID)
	}
	heldCircular := heldRow{"SELECT 1 FROM circular_mails WHERE id = $1 FOR UPDATE", []any{circularID}}

	deleted, saved := s.crossLocks(t, s.heldRole(t, author), s.deleteAccount(t, author), s.saveCircular(s.loadedCircular(t, circularID), "Ohne Autorin"))
	s.check(t, "Konto der Autorin löschen und Entwurf speichern: gelöscht und gespeichert", "/admin/users|ok", deleted+"|"+saved)
	s.check(t, "… der Entwurf bleibt ohne Konto", "Ohne Autorin|draft|true", describe())

	loaded := s.loadedCircular(t, circularID)
	first, second := s.crossLocks(t, heldCircular, s.saveCircular(loaded, "Erste"), s.saveCircular(loaded, "Zweite"))
	s.check(t, "Zwei speichern denselben Stand: Es gilt der erste", "ok|"+circulars.ErrOutdated.Error()+"|Erste|draft|true", first+"|"+second+"|"+describe())

	loaded = s.loadedCircular(t, circularID)
	sent, saved := s.crossLocks(t, heldCircular, lockSide{"Rundmail senden", func(ctx context.Context) string {
		count, err := s.lockCirculars().SendNow(ctx, lockCurrentUser(sender, "SperrEntwurfsender"), circularID, loaded.EditCount)
		return strconv.Itoa(count) + ":" + outcomeOf(err)
	}}, s.saveCircular(loaded, "Zu spät"))
	s.check(t, "Senden und speichern: gesendet, der Text bleibt", "1:ok|"+circulars.ErrNotEditable.Error()+"|Erste|sent|true", sent+"|"+saved+"|"+describe())
}

// testLocksCircularImages speichert und löscht einen Entwurf, während jemand seine Bilder löscht oder ihre
// Tags ändert.
func (s *suite) testLocksCircularImages(t *testing.T) {
	author := s.lockUser(t, "SperrBebildert")
	s.heldRole(t, author)
	circularID := s.lockCircular(t, "Sperre Bilder", author, author)
	mediaIDs := s.lockImages(t, 6, 7)
	library := media.NewStore(s.db)
	deletion := lockSide{"Bild löschen", func(ctx context.Context) string { return outcomeOf(library.Delete(ctx, mediaIDs[0])) }}
	heldImage := heldRow{"SELECT 1 FROM media WHERE id = $1 FOR UPDATE", []any{mediaIDs[0]}}
	usedImages := func() string {
		return s.queryText(t, `SELECT COALESCE(string_agg(media_id::text, ',' ORDER BY media_id), '') FROM media_usages
			WHERE source_type = 'circulars' AND source_id = $1`, circularID)
	}

	// Zuerst da ist das Speichern: Das Bild ist verwendet und bleibt
	saved, deleted := s.crossLocks(t, heldImage, s.saveCircular(s.loadedCircular(t, circularID), "Mit Bild", mediaIDs[0]), deletion)
	s.check(t, "Entwurf speichern und Bild löschen: gespeichert, Bild verwendet", "ok|"+media.ErrInUse.Error()+"|"+mediaIDs[0], saved+"|"+deleted+"|"+usedImages())

	// … oder das Löschen: Der Entwurf wird trotzdem gespeichert, nur ohne Verwendung dieses Bildes
	_ = s.saveCircular(s.loadedCircular(t, circularID), "Ohne Bild").run(context.Background())
	deleted, saved = s.crossLocks(t, heldImage, deletion, s.saveCircular(s.loadedCircular(t, circularID), "Bilder", mediaIDs...))
	s.check(t, "Bild löschen und Entwurf speichern: gelöscht, das andere Bild verwendet", "ok|ok|"+mediaIDs[1], deleted+"|"+saved+"|"+usedImages())

	// Beide ersetzen Tags desselben Bildes
	removed, tagged := s.crossLocks(t, heldRow{"SELECT 1 FROM media_tags WHERE media_id = $1 AND tag = 'circulars' FOR UPDATE", []any{mediaIDs[1]}},
		lockSide{"Entwurf löschen", func(ctx context.Context) string { return outcomeOf(s.lockCirculars().Delete(ctx, circularID)) }},
		lockSide{"Tags ändern", func(ctx context.Context) string {
			return outcomeOf(library.SetManualTags(ctx, mediaIDs[1], []string{"finale"}))
		}})
	s.check(t, "Entwurf löschen und Tags seines Bildes ändern: beides geht, nur der eigene Tag bleibt", "ok|ok||finale:false", removed+"|"+tagged+"|"+usedImages()+"|"+
		s.queryText(t, "SELECT string_agg(tag || ':' || is_auto::text, ',' ORDER BY tag) FROM media_tags WHERE media_id = $1", mediaIDs[1]))
	s.exec(t, "DELETE FROM media WHERE id::text = ANY($1)", mediaIDs)
}

// testLocksCircularFromDeletedNews macht aus einer News eine Rundmail, während die News gelöscht wird.
func (s *suite) testLocksCircularFromDeletedNews(t *testing.T) {
	author, editor := s.lockUser(t, "SperrNewsweg"), s.lockUser(t, "SperrRundmailaus")
	creation := func(newsID int64) lockSide {
		return lockSide{"Rundmail aus News", func(ctx context.Context) string {
			_, err := s.lockCirculars().CreateFromNews(ctx, lockCurrentUser(editor, "SperrRundmailaus"), newsID)
			return outcomeOf(err)
		}}
	}
	deletion := func(newsID int64) lockSide {
		return lockSide{"News löschen", func(ctx context.Context) string {
			return outcomeOf(news.NewService(s.db, nil, s.appLogger).Delete(ctx, newsID))
		}}
	}
	countCirculars := func(subject string) string { // Rundmails und die davon ohne News
		return s.queryText(t, "SELECT count(*) || '|' || count(*) FILTER (WHERE source_news_id IS NULL) FROM circular_mails WHERE subject = $1", subject)
	}

	// Das Anlegen hält die News und wartet auf das Konto, das die Rundmail schreibt
	newsID := s.lockNews(t, "Sperre News wird Rundmail", author)
	created, removed := s.crossLocks(t, heldRow{"SELECT 1 FROM users WHERE id = $1 FOR UPDATE", []any{editor}}, creation(newsID), deletion(newsID))
	s.check(t, "Rundmail aus News und News löschen: beides geht, die Rundmail bleibt ohne News", "ok|ok|1|1", created+"|"+removed+"|"+countCirculars("Sperre News wird Rundmail"))

	// Zuerst da ist das Löschen: Es hält die News und wartet auf eine Version
	newsID = s.lockNews(t, "Sperre News weg", author)
	s.exec(t, "INSERT INTO revisions (kind, entity_id, version, title, body) VALUES ('news', $1, 1, 'Alt', 'Alt')", newsID)
	removed, created = s.crossLocks(t, heldRow{"SELECT 1 FROM revisions WHERE kind = 'news' AND entity_id = $1 FOR UPDATE", []any{newsID}},
		deletion(newsID), creation(newsID))
	s.check(t, "News löschen und Rundmail daraus: gelöscht, keine Rundmail", "ok|"+circulars.ErrNewsNotFound.Error()+"|0|0", removed+"|"+created+"|"+countCirculars("Sperre News weg"))
}
