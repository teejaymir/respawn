//go:build e2e

package e2e

// Sperrfolgen rund um News, Versionen und die Mediathek (Issue #201). Die Helfer (crossLocks, heldRole,
// deleteAccount …) stehen in lock_order_test.go.

import (
	"context"
	"strconv"
	"testing"

	"github.com/jackc/pgx/v5"

	"respawn/internal/auth"
	"respawn/internal/circulars"
	"respawn/internal/media"
	"respawn/internal/news"
	"respawn/web"
)

// testLocksNews prüft die Vorgänge, die News sperren und auf ein Konto warten.
func (s *suite) testLocksNews(t *testing.T) {
	s.testLocksCircularFromNews(t)
	s.testLocksNewsAndAccount(t)
	s.testLocksNewsSaving(t)
	s.testLocksNewsCirculars(t)
	s.testLocksNewsCircularSender(t)
}

// lockNews legt eine öffentliche News des Kontos an und liefert ihre ID.
func (s *suite) lockNews(t *testing.T, title string, authorID int64) int64 {
	t.Helper()
	return s.lockID(t, `INSERT INTO news (title, body, author_name, author_id, notifies_on_publish, published_at)
		VALUES ($1, 'Sperrtext', 'Sperrautor', $2, false, now()) RETURNING id`, title, authorID)
}

// testLocksCircularFromNews macht aus einer News eine Rundmail, während das Konto gelöscht wird, das die
// News geschrieben hat und jetzt die Rundmail anlegt. Das Löschen leert den Autor der News.
func (s *suite) testLocksCircularFromNews(t *testing.T) {
	author := s.lockUser(t, "SperrRedakteur")
	newsID := s.lockNews(t, "Sperre Rundmail aus News", author)
	deleted, created := s.crossLocks(t, s.heldRole(t, author), s.deleteAccount(t, author),
		lockSide{"Rundmail aus News", func(ctx context.Context) string {
			_, err := s.lockCirculars().CreateFromNews(ctx, lockCurrentUser(author, "SperrRedakteur"), newsID)
			return outcomeOf(err)
		}})
	s.check(t, "Konto löschen und Rundmail aus eigener News: beides geht", "/admin/users|ok", deleted+"|"+created)
	s.check(t, "… News und Rundmail bleiben ohne Konto, die Rundmail mit dem Namen", "true|true:SperrRedakteur", s.queryText(t, `SELECT (author_id IS NULL)::text || '|' ||
		(SELECT string_agg((author_user_id IS NULL)::text || ':' || author_name, ',') FROM circular_mails WHERE source_news_id = news.id) FROM news WHERE id = $1`, newsID))
	s.exec(t, "DELETE FROM circular_mails WHERE source_news_id = $1", newsID)
	s.exec(t, "DELETE FROM news WHERE id = $1", newsID)

	// Ohne News ebenso: Beim Anlegen zählt das Konto, wie es nach dem Warten ist
	writer := s.lockUser(t, "SperrSchreiberin")
	written := s.duringDeletion(t, "DELETE FROM users WHERE id = $1", writer, lockSide{"Rundmail anlegen", func(ctx context.Context) string {
		circular, err := s.lockCirculars().Create(ctx, lockCurrentUser(writer, "SperrSchreiberin"), circulars.Input{Subject: "Sperre Schreiberin", Body: "Hallo"})
		return circular.AuthorName + "|" + outcomeOf(err)
	}})
	s.check(t, "Rundmail anlegen, eigenes Konto gerade gelöscht: gespeichert mit dem Namen", "SperrSchreiberin|ok", written)
	s.exec(t, "DELETE FROM circular_mails WHERE subject = 'Sperre Schreiberin'")
}

// lockEditor ist das angemeldete Konto mit dieser ID, wie es der Service der News bekommt.
func lockEditor(userID int64) *auth.CurrentUser { return lockCurrentUser(userID, "SperrRedaktion") }

// loadedNews liefert die News samt dem Stand, mit dem ein Formular sie speichern würde.
func (s *suite) loadedNews(t *testing.T, newsID int64) news.Post {
	t.Helper()
	post, err := news.NewStore(s.db).Get(context.Background(), newsID, true)
	if err != nil {
		t.Fatalf("news laden: %v", err)
	}
	return post
}

// testLocksNewsAndAccount löscht ein Konto, während es selbst eine News anlegt oder ändert und während
// jemand eine News löscht, die es bearbeitet hat.
func (s *suite) testLocksNewsAndAccount(t *testing.T) {
	service := news.NewService(s.db, nil, s.appLogger)
	author, editor := s.lockUser(t, "SperrAutor"), s.lockUser(t, "SperrEditorin")
	newsIDs := []int64{}
	describe := func(newsID int64) string { // Titel, Autor da?, je Version: „Von“ da?
		return s.queryText(t, `SELECT title || '|' || (author_id IS NOT NULL)::text || '|' || (SELECT string_agg((created_by IS NOT NULL)::text, ',' ORDER BY version)
			FROM revisions WHERE kind = 'news' AND entity_id = news.id) FROM news WHERE id = $1`, newsID)
	}
	addVersion := func(newsID, userID int64) {
		s.exec(t, "INSERT INTO revisions (kind, entity_id, version, title, body, created_by) VALUES ('news', $1, 1, 'Alt', 'Alt', $2)", newsID, userID)
	}
	save := func(post news.Post, userID int64) lockSide {
		return lockSide{"News speichern", func(ctx context.Context) string {
			_, _, err := service.Update(ctx, lockEditor(userID), post.ID, post.UpdatedAt, news.Input{Title: "Gespeichert", Body: "Neu", Status: news.StatusPublished})
			return outcomeOf(err)
		}}
	}

	// Löschen der News: hält sie und wartet auf die Version, deren Konto gerade gelöscht wird. Das Löschen
	// des Kontos braucht danach die Nachricht über die News
	newsID := s.lockNews(t, "Sperre News löschen", author)
	addVersion(newsID, editor)
	s.exec(t, `INSERT INTO notification_messages (channel, kind, recipient_user_id, news_id, expires_at)
		VALUES ('push', 'news_published', $1, $2, now() + interval '1 day')`, editor, newsID)
	deleted, removed := s.crossLocks(t, s.heldRole(t, editor), s.deleteAccount(t, editor),
		lockSide{"News löschen", func(ctx context.Context) string { return outcomeOf(service.Delete(ctx, newsID)) }})
	s.check(t, "Konto einer Bearbeiterin und News löschen: beides gelöscht", "/admin/users|ok", deleted+"|"+removed)
	s.check(t, "… Konto, News, Versionen und Nachricht sind weg", "0|0|0|0", s.countUser(t, editor)+"|"+s.queryText(t, `
		SELECT (SELECT count(*) FROM news WHERE id = $1) || '|' || (SELECT count(*) FROM revisions WHERE kind = 'news' AND entity_id = $1)
		|| '|' || (SELECT count(*) FROM notification_messages WHERE news_id = $1)`, newsID))

	// Speichern einer fremden News: hält sie und wartet für die Version auf das Konto
	editor = s.lockUser(t, "SperrEditorin2")
	newsID = s.lockNews(t, "Sperre fremde News", author)
	newsIDs = append(newsIDs, newsID)
	addVersion(newsID, editor)
	deleted, saved := s.crossLocks(t, s.heldRole(t, editor), s.deleteAccount(t, editor), save(s.loadedNews(t, newsID), editor))
	s.check(t, "Konto löschen und fremde News speichern: gelöscht und gespeichert", "/admin/users|ok", deleted+"|"+saved)
	s.check(t, "… beide Versionen ohne „Von“", "Gespeichert|true|false,false", describe(newsID))

	// Speichern der eigenen News: Das Löschen leert zusätzlich den Autor
	newsID = s.lockNews(t, "Sperre eigene News", author)
	newsIDs = append(newsIDs, newsID)
	deleted, saved = s.crossLocks(t, s.heldRole(t, author), s.deleteAccount(t, author), save(s.loadedNews(t, newsID), author))
	s.check(t, "Konto löschen und eigene News speichern: gelöscht und gespeichert", "/admin/users|ok", deleted+"|"+saved)
	s.check(t, "… ohne Autor und „Von“", "Gespeichert|false|false", describe(newsID))

	// Anlegen: Die News gibt es für das Löschen noch nicht
	author = s.lockUser(t, "SperrAutor2")
	var created news.Post
	deleted, saved = s.crossLocks(t, s.heldRole(t, author), s.deleteAccount(t, author),
		lockSide{"News anlegen", func(ctx context.Context) string {
			var err error
			created, err = service.Create(ctx, lockEditor(author), news.Input{Title: "Sperre neue News", Body: "Neu", Status: news.StatusDraft})
			return outcomeOf(err)
		}})
	s.check(t, "Konto löschen und News anlegen: gelöscht und angelegt", "/admin/users|ok", deleted+"|"+saved)
	s.check(t, "… ohne Autor und „Von“", "Sperre neue News|false|false", describe(created.ID))
	for _, newsID := range append(newsIDs, created.ID) {
		s.check(t, "Aufräumen: News löschen", "ok", outcomeOf(service.Delete(context.Background(), newsID)))
	}
}

// testLocksNewsSaving speichert dieselbe News zweimal und speichert sie, während sie gelöscht wird.
func (s *suite) testLocksNewsSaving(t *testing.T) {
	author := s.lockUser(t, "SperrAutor3")
	service := news.NewService(s.db, nil, s.appLogger)
	heldNews := func(newsID int64) heldRow {
		return heldRow{"SELECT 1 FROM news WHERE id = $1 FOR UPDATE", []any{newsID}}
	}
	saveForm := func(post news.Post, title string) lockSide {
		newsURL := "/management/news/" + strconv.FormatInt(post.ID, 10)
		form := formValues("title", title, "body", "Neu", "status", "published", "form_version", web.FormatFormVersion(post.UpdatedAt))
		return lockSide{"News speichern (" + title + ")", func(context.Context) string { return s.adminClient.postHTMX(t, newsURL, form).code() }}
	}
	deletion := func(newsID int64) lockSide {
		return lockSide{"News löschen", func(ctx context.Context) string { return outcomeOf(service.Delete(ctx, newsID)) }}
	}

	newsID := s.lockNews(t, "Sperre zweimal", author)
	post := s.loadedNews(t, newsID)
	first, second := s.crossLocks(t, heldNews(newsID), saveForm(post, "Erste"), saveForm(post, "Zweite"))
	s.check(t, "Zwei speichern denselben Stand: der zweite bekommt 409", "200|409", first+"|"+second)
	s.check(t, "… es gilt der erste, mit einer Version", "Erste|1", s.queryText(t, `
		SELECT title || '|' || (SELECT count(*) FROM revisions WHERE kind = 'news' AND entity_id = news.id) FROM news WHERE id = $1`, newsID))

	// Zuerst da ist das Speichern …
	saved, removed := s.crossLocks(t, heldNews(newsID), saveForm(s.loadedNews(t, newsID), "Dritte"), deletion(newsID))
	s.check(t, "News speichern, dann löschen: beides geht", "200|ok", saved+"|"+removed)

	// … oder das Löschen: Es hält die News und wartet auf eine Version
	newsID = s.lockNews(t, "Sperre weg", author)
	s.exec(t, "INSERT INTO revisions (kind, entity_id, version, title, body) VALUES ('news', $1, 1, 'Alt', 'Alt')", newsID)
	removed, saved = s.crossLocks(t, heldRow{"SELECT 1 FROM revisions WHERE kind = 'news' AND entity_id = $1 FOR UPDATE", []any{newsID}},
		deletion(newsID), saveForm(s.loadedNews(t, newsID), "Zu spät"))
	s.check(t, "News löschen und speichern: gelöscht, 404", "ok|404", removed+"|"+saved)
	s.check(t, "… keine Version bleibt", "0", s.queryText(t, "SELECT count(*) FROM revisions WHERE kind = 'news' AND entity_id = $1", newsID))
	s.exec(t, "DELETE FROM users WHERE id = $1", author)
}

// testLocksNewsCirculars löscht eine News, aus der zwei Rundmails entstanden sind, während das Konto
// gelöscht wird, das beide geschrieben hat. Beides ändert beide Rundmails. Die ältere liegt im Speicher
// hinter der jüngeren: Ohne eigene Reihenfolge geht das Löschen der News sie so durch.
func (s *suite) testLocksNewsCirculars(t *testing.T) {
	author, writer := s.lockUser(t, "SperrAutor4"), s.lockUser(t, "SperrSchreiber")
	newsID := s.lockNews(t, "Sperre zwei Rundmails", author)
	circularIDs := make([]int64, 2)
	for i := range circularIDs {
		circularIDs[i] = s.lockID(t, `INSERT INTO circular_mails (subject, body, source_news_id, author_user_id, author_name)
			VALUES ('Sperre aus News', 'Hallo', $1, $2, 'SperrSchreiber') RETURNING id`, newsID, writer)
	}
	// Jedes Ändern schreibt die Zeile neu, meist ans Ende; steht sie in einer Lücke davor, dann noch einmal
	isStoredLast := func() bool {
		return s.queryText(t, `SELECT ((SELECT ctid FROM circular_mails WHERE id = $1) > (SELECT ctid FROM circular_mails WHERE id = $2))::text`,
			circularIDs[0], circularIDs[1]) == "true"
	}
	for attempt := 0; attempt < 50 && !isStoredLast(); attempt++ {
		s.exec(t, "UPDATE circular_mails SET updated_at = now() WHERE id = $1", circularIDs[0])
	}
	s.check(t, "Vorbereitung: die ältere Rundmail liegt hinter der jüngeren", "true", strconv.FormatBool(isStoredLast()))

	deleted, removed := s.crossLocks(t, heldRow{"SELECT 1 FROM circular_mails WHERE id = $1 FOR UPDATE", []any{circularIDs[0]}},
		s.deleteAccount(t, writer), lockSide{"News löschen", func(ctx context.Context) string {
			return outcomeOf(news.NewService(s.db, nil, s.appLogger).Delete(ctx, newsID))
		}})
	s.check(t, "Konto löschen und News mit zwei Rundmails löschen: beides gelöscht", "/admin/users|ok", deleted+"|"+removed)
	s.check(t, "… die Rundmails bleiben ohne News und Konto", "0|0|2", s.countUser(t, writer)+"|"+s.queryText(t, `
		SELECT (SELECT count(*) FROM news WHERE id = $1) || '|' || count(*) FROM circular_mails
		WHERE id = ANY($2) AND source_news_id IS NULL AND author_user_id IS NULL`, newsID, circularIDs))
	s.exec(t, "DELETE FROM circular_mails WHERE id = ANY($1)", circularIDs)
	s.exec(t, "DELETE FROM news WHERE id = $1", newsID)
	s.exec(t, "DELETE FROM users WHERE id = $1", author)
}

// testLocksNewsCircularSender löscht eine News, während das Konto gelöscht wird, das die Rundmails daraus
// geschrieben und auch gesendet bzw. geplant hat. Leerte erst die Kaskade beide Verweise auf das Konto, schriebe
// sie dieselbe Zeile zweimal: PostgreSQL prüfte dabei auch den Verweis auf die News neu und bräuchte sie dafür.
func (s *suite) testLocksNewsCircularSender(t *testing.T) {
	author, sender := s.lockUser(t, "SperrAutor5"), s.lockUser(t, "SperrVersender")
	newsID := s.lockNews(t, "Sperre versendete News", author)
	circularIDs := []int64{
		s.lockID(t, `INSERT INTO circular_mails (subject, body, source_news_id, author_user_id, author_name, sender_user_id, sender_name, status, sent_at)
			VALUES ('Sperre gesendet', 'Hallo', $1, $2, 'SperrVersender', $2, 'SperrVersender', 'sent', now()) RETURNING id`, newsID, sender),
		s.lockID(t, `INSERT INTO circular_mails (subject, body, source_news_id, author_user_id, author_name, sender_user_id, sender_name, status, scheduled_at)
			VALUES ('Sperre geplant', 'Hallo', $1, $2, 'SperrVersender', $2, 'SperrVersender', 'scheduled', now() + interval '1 day') RETURNING id`, newsID, sender),
	}

	deleted, removed := s.crossLocks(t, heldRow{"SELECT 1 FROM circular_mails WHERE id = $1 FOR UPDATE", []any{circularIDs[0]}},
		s.deleteAccount(t, sender), lockSide{"News löschen", func(ctx context.Context) string {
			return outcomeOf(news.NewService(s.db, nil, s.appLogger).Delete(ctx, newsID))
		}})
	s.check(t, "Konto löschen, das Rundmails schrieb und versandte, und ihre News löschen: beides gelöscht", "/admin/users|ok", deleted+"|"+removed)
	s.check(t, "… die Rundmails bleiben mit den Namen, ohne News und Konto", "0|0|sent:SperrVersender:SperrVersender,scheduled:SperrVersender:SperrVersender",
		s.countUser(t, sender)+"|"+s.queryText(t, `SELECT (SELECT count(*) FROM news WHERE id = $1) || '|' ||
			string_agg(status || ':' || author_name || ':' || sender_name, ',' ORDER BY id) FROM circular_mails
			WHERE id = ANY($2) AND source_news_id IS NULL AND author_user_id IS NULL AND sender_user_id IS NULL`, newsID, circularIDs))
	s.exec(t, "DELETE FROM circular_mails WHERE id = ANY($1)", circularIDs)
	s.exec(t, "DELETE FROM users WHERE id = $1", author)
}

// ---------- Mediathek ----------

// lockImages legt ein Bild je Nummer an und liefert die IDs; die Nummer ist die letzte Stelle.
func (s *suite) lockImages(t *testing.T, numbers ...int) (mediaIDs []string) {
	t.Helper()
	for _, number := range numbers {
		mediaID := "00000000-0000-4000-8000-00000000030" + strconv.Itoa(number)
		s.exec(t, `INSERT INTO media (id, filename, content_type, size, width, height, web_content_type, web_size, thumbnail_content_type, thumbnail_size, sha256)
			VALUES ($1, 'sperre.png', 'image/png', 1, 1, 1, 'image/webp', 1, 'image/webp', 1, md5($2) || md5($2))`, mediaID, mediaID)
		mediaIDs = append(mediaIDs, mediaID)
	}
	return mediaIDs
}

// reportUsages meldet Bilder in einer eigenen Transaktion als Bilder der News sourceID, wie beim Speichern
// einer News.
func (s *suite) reportUsages(ctx context.Context, sourceID int64, mediaIDs []string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		return media.SyncUsagesInTx(ctx, tx, "news", sourceID, "Sperre", "/management/news/900001", mediaIDs)
	})
}

// testLocksMediaUsages meldet Bilder als verwendet, während jemand ihre Tags ändert oder ein Bild löscht.
func (s *suite) testLocksMediaUsages(t *testing.T) {
	store := media.NewStore(s.db)
	const sourceID = 900_001 // keine echte News: Die Verwendung hat keinen Fremdschlüssel darauf
	reportUsages := func(mediaIDs []string) lockSide {
		return lockSide{"Bilder melden", func(ctx context.Context) string {
			return outcomeOf(s.reportUsages(ctx, sourceID, mediaIDs))
		}}
	}
	tagsOf := func(mediaID string) string {
		return s.queryText(t, `SELECT string_agg(tag || ':' || is_auto::text, ',' ORDER BY tag) FROM media_tags WHERE media_id = $1`, mediaID)
	}

	// Beide ersetzen Tags desselben Bildes: Das Melden löscht „article“ und schreibt „news“, die Person
	// löscht „news“ und schreibt „article“
	mediaIDs := s.lockImages(t, 1, 2)
	for _, mediaID := range mediaIDs {
		s.exec(t, "INSERT INTO media_usages (media_id, source_type, source_id, title, url) VALUES ($1, 'article', 900002, 'Sperre', '/admin/articles/900002')", mediaID)
		s.exec(t, "INSERT INTO media_tags (media_id, tag, is_auto) VALUES ($1, 'article', true)", mediaID)
	}
	s.exec(t, "INSERT INTO media_tags (media_id, tag) VALUES ($1, 'news')", mediaIDs[0])
	reported, tagged := s.crossLocks(t, heldRow{"SELECT 1 FROM media_tags WHERE media_id = $1 FOR UPDATE", []any{mediaIDs[1]}},
		reportUsages(mediaIDs), lockSide{"Tags ändern", func(ctx context.Context) string {
			return outcomeOf(store.SetManualTags(ctx, mediaIDs[0], []string{"turnier", "article"}))
		}})
	s.check(t, "Bilder melden und Tags ändern: beides gespeichert", "ok|ok", reported+"|"+tagged)
	s.check(t, "… die Tags der Person gelten, der Tag der gemeldeten News bleibt, das andere Bild hat beide automatischen", "article:false,news:true,turnier:false|article:true,news:true",
		tagsOf(mediaIDs[0])+"|"+tagsOf(mediaIDs[1]))

	// Tags ändern, während das Bild gelöscht wird
	s.exec(t, "DELETE FROM media_usages WHERE media_id::text = ANY($1)", mediaIDs)
	deletion := func(mediaID string) lockSide {
		return lockSide{"Bild löschen", func(ctx context.Context) string { return outcomeOf(store.Delete(ctx, mediaID)) }}
	}
	heldTag := func(mediaID, tag string) heldRow {
		return heldRow{"SELECT 1 FROM media_tags WHERE media_id = $1 AND tag = $2 FOR UPDATE", []any{mediaID, tag}}
	}
	deleted, tagged := s.crossLocks(t, heldTag(mediaIDs[0], "article"), deletion(mediaIDs[0]),
		lockSide{"Tags ändern", func(ctx context.Context) string {
			return outcomeOf(store.SetManualTags(ctx, mediaIDs[0], []string{"finale"}))
		}})
	s.check(t, "Bild löschen und Tags ändern: gelöscht, Bild nicht gefunden", "ok|"+media.ErrNotFound.Error(), deleted+"|"+tagged)

	// Bilder melden, während eines davon gelöscht wird: Es fällt heraus, das andere zählt
	mediaIDs = append(mediaIDs[1:], s.lockImages(t, 3)...)
	s.exec(t, "INSERT INTO media_tags (media_id, tag) VALUES ($1, 'finale')", mediaIDs[1])
	deleted, reported = s.crossLocks(t, heldTag(mediaIDs[1], "finale"), deletion(mediaIDs[1]), reportUsages(mediaIDs))
	s.check(t, "Bild löschen und melden: gelöscht, die übrigen gemeldet", "ok|ok", deleted+"|"+reported)
	s.check(t, "… nur das vorhandene Bild ist verwendet", mediaIDs[0], s.queryText(t,
		"SELECT string_agg(media_id::text, ',') FROM media_usages WHERE source_type = 'news' AND source_id = $1", sourceID))
	s.exec(t, "DELETE FROM media WHERE id::text = ANY($1)", mediaIDs)

	s.testLocksRewrittenTag(t)
}

// testLocksRewrittenTag meldet dieselben zwei Bilder für zwei News, während der Tag des ersten gerade
// gelöscht und neu geschrieben wurde: Wer schon auf die alte Zeile wartet, sieht die neue erst mit der
// nächsten Anweisung – dann darf sie niemand halten, der auf ihn wartet.
func (s *suite) testLocksRewrittenTag(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
	defer cancel()
	mediaIDs := s.lockImages(t, 4, 5)
	for _, mediaID := range mediaIDs {
		s.exec(t, "INSERT INTO media_tags (media_id, tag, is_auto) VALUES ($1, 'news', true)", mediaID)
	}
	reportUsages := func(sourceID int64) chan string {
		return startSide(ctx, lockSide{"Bilder melden", func(ctx context.Context) string {
			return outcomeOf(s.reportUsages(ctx, sourceID, mediaIDs))
		}})
	}
	observer := s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	deadlocksBefore := s.countDeadlocks(t, ctx, observer, 0)

	// 1. Jemand schreibt den Tag des ersten Bildes neu und ist noch nicht fertig, der des zweiten ist gesperrt
	rewriter := s.connectForLocks(t, ctx)
	defer rewriter.Close(context.Background())
	for _, sql := range []string{"BEGIN", "DELETE FROM media_tags WHERE media_id = '" + mediaIDs[0] + "'",
		"INSERT INTO media_tags (media_id, tag, is_auto) VALUES ('" + mediaIDs[0] + "', 'news', true)"} {
		if _, err := rewriter.Exec(ctx, sql); err != nil {
			t.Fatalf("tag neu schreiben: %v", err)
		}
	}
	secondTag := s.holdRow(t, ctx, heldRow{"SELECT 1 FROM media_tags WHERE media_id = $1 FOR UPDATE", []any{mediaIDs[1]}})

	// 2. Die erste News wartet auf den alten Tag; er ist nach dem Commit weg, sie wartet auf den zweiten
	firstDone := reportUsages(900_003)
	firstPID := waitBlockedBy(t, ctx, observer, rewriter.PgConn().PID(), firstDone)
	if _, err := rewriter.Exec(ctx, "COMMIT"); err != nil {
		t.Fatalf("tag neu schreiben: %v", err)
	}
	rewriter.Close(ctx)
	s.check(t, "Die erste News wartet weiter, jetzt auf den zweiten Tag", strconv.FormatUint(uint64(firstPID), 10),
		strconv.FormatUint(uint64(waitBlockedBy(t, ctx, observer, secondTag.pid, firstDone)), 10))

	// 3. Die zweite News sieht den neuen Tag schon und stellt sich hinter der ersten an
	secondDone := reportUsages(900_004)
	waitBlockedBy(t, ctx, observer, firstPID, secondDone)
	secondTag.release()
	s.check(t, "Zwei News melden dieselben Bilder: beide gespeichert", "ok|ok", <-firstDone+"|"+<-secondDone)
	s.check(t, "… kein Deadlock, vier Verwendungen, je Bild ein Tag", "0|4|2", strconv.FormatInt(s.countDeadlocks(t, ctx, observer, 0)-deadlocksBefore, 10)+"|"+
		s.queryText(t, `SELECT (SELECT count(*) FROM media_usages WHERE media_id::text = ANY($1)) || '|' ||
			(SELECT count(*) FROM media_tags WHERE media_id::text = ANY($1) AND tag = 'news' AND is_auto)`, mediaIDs))
	s.exec(t, "DELETE FROM media WHERE id::text = ANY($1)", mediaIDs)
}
