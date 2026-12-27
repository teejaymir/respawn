//go:build e2e

package e2e

// Sperrfolgen rund um Artikel (Issue #202). Die Helfer (crossLocks, heldRole, deleteAccount …) stehen in
// lock_order_test.go, lockEditor in lock_order_news_test.go.

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"respawn/internal/articles"
	"respawn/internal/database"
)

// lockArticle legt einen Artikel an, den das Konto zuletzt bearbeitet hat, und liefert seine ID.
func (s *suite) lockArticle(t *testing.T, slug string, editorID int64) int64 {
	t.Helper()
	return s.lockID(t, "INSERT INTO articles (slug, title, body, updated_by, position) VALUES ($1, 'Sperrartikel', 'Text', $2, 2000) RETURNING id", slug, editorID)
}

// testLocksArticles prüft die Vorgänge, die Artikel sperren und auf ein Konto warten.
func (s *suite) testLocksArticles(t *testing.T) {
	s.testLocksArticleOrder(t)
	s.testLocksArticleEditedMeanwhile(t)
	s.testLocksArticlesAndAccount(t)
	s.testLocksArticleSaving(t)
}

// testLocksArticleOrder sortiert Artikel, während das Konto gelöscht wird, das zwei davon bearbeitet hat. Das Löschen
// leert deren „Zuletzt bearbeitet von“ in der Reihenfolge auf der Platte: hier erst den neueren, dann den älteren.
func (s *suite) testLocksArticleOrder(t *testing.T) {
	editor, other := s.lockUser(t, "SperrSortierer"), s.lockUser(t, "SperrAndere")
	articleIDs := []int64{s.lockArticle(t, "sperre-alt", editor), s.lockArticle(t, "sperre-mitte", other), s.lockArticle(t, "sperre-neu", editor)}
	s.exec(t, "UPDATE articles SET title = 'Verschoben' WHERE id = $1", articleIDs[0]) // steht danach hinter dem neueren
	ordered, deleted := s.crossLocks(t, heldRow{"SELECT 1 FROM articles WHERE id = $1 FOR UPDATE", []any{articleIDs[1]}},
		lockSide{"Artikel sortieren", func(ctx context.Context) string {
			return outcomeOf(articles.NewService(s.db, s.appLogger).Reorder(ctx, articleIDs))
		}}, s.deleteAccount(t, editor))
	s.check(t, "Artikel sortieren und Konto löschen: sortiert und gelöscht", "ok|/admin/users", ordered+"|"+deleted)
	s.check(t, "… beide Artikel ohne Bearbeiter", "2", s.queryText(t,
		"SELECT count(*)::text FROM articles WHERE id = ANY($1) AND updated_by IS NULL", articleIDs))
	s.exec(t, "DELETE FROM articles WHERE id = ANY($1)", articleIDs)
}

// testLocksArticleEditedMeanwhile löscht ein Konto, das nach der Vorsperre noch einen weiteren Artikel speichert. Das Sortieren
// hält ihn dann schon und wartet auf den anderen, den das Löschen hält. Gefunden hat das der Belastungstest.
func (s *suite) testLocksArticleEditedMeanwhile(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
	defer cancel()
	service := articles.NewService(s.db, s.appLogger)
	editor, other := s.lockUser(t, "SperrNachzügler"), s.lockUser(t, "SperrFremder")
	articleIDs := []int64{s.lockArticle(t, "sperre-spaet", other), s.lockArticle(t, "sperre-frueh", editor)}
	s.exec(t, "INSERT INTO revisions (kind, entity_id, version, title, body, created_by) VALUES ('article', $1, 1, 'Alt', 'Alt', $2)", articleIDs[1], editor)
	observer := s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	deadlocksBefore := s.countDeadlocks(t, ctx, observer, 1)

	// 1. Das Löschen hat die Artikel gesperrt und wartet auf die Versionen
	holder := s.holdRow(t, ctx, heldRow{"SELECT 1 FROM revisions WHERE created_by = $1 FOR UPDATE", []any{editor}})
	deleted := startSide(ctx, s.deleteAccount(t, editor))
	deleterPID := waitBlockedBy(t, ctx, observer, holder.pid, deleted)
	// 2. Das Konto speichert den anderen Artikel; hält das Löschen auch ihn, wartet es
	saved := startSide(ctx, s.saveArticle(t, service, articleIDs[0], editor, "Nachzügler"))
	s.checkBlockedBy(t, ctx, observer, "Nachzügler: das Speichern wartet auf das Löschen, das alle Artikel hält", deleterPID, saved)
	ordered := startSide(ctx, lockSide{"Artikel sortieren", func(ctx context.Context) string {
		return outcomeOf(service.Reorder(ctx, articleIDs))
	}})
	s.waitForLockWaiters(t, ctx, observer, 2, "Artikel sortieren", ordered)
	holder.release()

	s.check(t, "Konto löschen, Artikel speichern und sortieren: alles gelingt", "/admin/users|ok|ok", <-deleted+"|"+<-saved+"|"+<-ordered)
	s.check(t, "… kein Deadlock", "0", strconv.FormatInt(s.countDeadlocks(t, ctx, observer, 1)-deadlocksBefore, 10))
	s.exec(t, "DELETE FROM revisions WHERE kind = 'article' AND entity_id = ANY($1)", articleIDs)
	s.exec(t, "DELETE FROM articles WHERE id = ANY($1)", articleIDs)
}

// saveArticle speichert den Artikel mit dem Stand, den er jetzt hat.
func (s *suite) saveArticle(t *testing.T, service *articles.Service, articleID, userID int64, title string) lockSide {
	t.Helper()
	article, err := service.Get(context.Background(), articleID)
	if err != nil {
		t.Fatalf("artikel laden: %v", err)
	}
	return lockSide{title + " speichern", func(ctx context.Context) string {
		_, _, err := service.Update(ctx, lockEditor(userID), articleID, article.UpdatedAt,
			articles.Input{Title: title, Slug: article.Slug, Body: "Neu", Placement: articles.PlacementNone})
		if errors.Is(err, database.ErrChanged) {
			return "geändert"
		}
		return outcomeOf(err)
	}}
}

// describeArticle liefert Titel, ob es einen Bearbeiter gibt, und je Version, ob „Von“ da ist.
func (s *suite) describeArticle(t *testing.T, articleID int64) string {
	t.Helper()
	return s.queryText(t, `SELECT title || '|' || (updated_by IS NOT NULL)::text || '|' || (SELECT string_agg((created_by IS NOT NULL)::text, ',' ORDER BY version)
		FROM revisions WHERE kind = 'article' AND entity_id = articles.id) FROM articles WHERE id = $1`, articleID)
}

// testLocksArticlesAndAccount löscht ein Konto, während es selbst einen Artikel anlegt oder ändert und während
// jemand einen Artikel löscht, den es bearbeitet hat.
func (s *suite) testLocksArticlesAndAccount(t *testing.T) {
	service := articles.NewService(s.db, s.appLogger)
	addVersion := func(articleID, userID int64) {
		s.exec(t, "INSERT INTO revisions (kind, entity_id, version, title, body, created_by) VALUES ('article', $1, 1, 'Alt', 'Alt', $2)", articleID, userID)
	}

	// Löschen des Artikels: hält ihn und wartet auf die Version, deren Konto gerade gelöscht wird
	editor := s.lockUser(t, "SperrArtikel1")
	articleID := s.lockArticle(t, "sperre-loeschen", editor)
	addVersion(articleID, editor)
	deleted, removed := s.crossLocks(t, s.heldRole(t, editor), s.deleteAccount(t, editor),
		lockSide{"Artikel löschen", func(ctx context.Context) string { return outcomeOf(service.Delete(ctx, articleID)) }})
	s.check(t, "Konto einer Bearbeiterin und Artikel löschen: beides gelöscht", "/admin/users|ok", deleted+"|"+removed)
	s.check(t, "… Konto, Artikel und Versionen sind weg", "0|0|0", s.countUser(t, editor)+"|"+s.queryText(t, `
		SELECT (SELECT count(*) FROM articles WHERE id = $1) || '|' || (SELECT count(*) FROM revisions WHERE kind = 'article' AND entity_id = $1)`, articleID))

	// Speichern: einmal der zuletzt selbst bearbeitete Artikel, einmal ein fremder mit eigener alter Version
	other := s.lockUser(t, "SperrArtikel2")
	for _, isOwn := range []bool{true, false} {
		editor = s.lockUser(t, "SperrArtikel3"+strconv.FormatBool(isOwn))
		lastEditor, slug := editor, "sperre-eigener"
		if !isOwn {
			lastEditor, slug = other, "sperre-fremder"
		}
		articleID = s.lockArticle(t, slug, lastEditor)
		addVersion(articleID, editor)
		deleted, saved := s.crossLocks(t, s.heldRole(t, editor), s.deleteAccount(t, editor), s.saveArticle(t, service, articleID, editor, "Gespeichert"))
		s.check(t, "Konto löschen und Artikel speichern ("+slug+"): beides", "/admin/users|ok", deleted+"|"+saved)
		s.check(t, "… ohne Bearbeiter und „Von“", "Gespeichert|false|false,false", s.describeArticle(t, articleID))
		s.check(t, "Aufräumen: Artikel löschen", "ok", outcomeOf(service.Delete(context.Background(), articleID)))
	}

	// Anlegen: Den Artikel gibt es für das Löschen noch nicht
	editor = s.lockUser(t, "SperrArtikel4")
	var created articles.Article
	deleted, saved := s.crossLocks(t, s.heldRole(t, editor), s.deleteAccount(t, editor),
		lockSide{"Artikel anlegen", func(ctx context.Context) string {
			var err error
			created, err = service.Create(ctx, lockEditor(editor), articles.Input{Title: "Sperre neu", Slug: "sperre-angelegt", Placement: articles.PlacementNone})
			return outcomeOf(err)
		}})
	s.check(t, "Konto löschen und Artikel anlegen: gelöscht und angelegt", "/admin/users|ok", deleted+"|"+saved)
	s.check(t, "… ohne Bearbeiter und „Von“", "Sperre neu|false|false", s.describeArticle(t, created.ID))
	s.check(t, "Aufräumen: Artikel löschen", "ok", outcomeOf(service.Delete(context.Background(), created.ID)))
}

// testLocksArticleSaving speichert denselben Stand eines Artikels zweimal gleichzeitig und verschiebt ihn dabei:
// Einer gewinnt, der andere erfährt es.
func (s *suite) testLocksArticleSaving(t *testing.T) {
	service := articles.NewService(s.db, s.appLogger)
	editor := s.lockUser(t, "SperrArtikel5")
	articleID := s.lockArticle(t, "sperre-doppelt", editor)
	held := heldRow{"SELECT 1 FROM articles WHERE id = $1 FOR UPDATE", []any{articleID}}
	first, second := s.crossLocks(t, held, s.saveArticle(t, service, articleID, editor, "Erster"), s.saveArticle(t, service, articleID, editor, "Zweiter"))
	s.check(t, "Artikel zweimal speichern: Der zweite erfährt von der Änderung", "ok|geändert", first+"|"+second)
	s.check(t, "… der erste Stand gilt, mit einer Version", "Erster|true|true", s.describeArticle(t, articleID))

	// Zweimal gleichzeitig nach oben: Der zweite Schritt baut auf dem ersten auf
	above := []int64{s.lockArticle(t, "sperre-oben-1", editor), s.lockArticle(t, "sperre-oben-2", editor)}
	s.exec(t, "UPDATE articles SET position = 3000 + array_position($1::bigint[], id) WHERE id = ANY($1)", append(above, articleID))
	moveUp := lockSide{"Artikel verschieben", func(ctx context.Context) string { return outcomeOf(service.Move(ctx, articleID, -1)) }}
	first, second = s.crossLocks(t, held, moveUp, moveUp)
	s.check(t, "Artikel zweimal nach oben: zwei Schritte", "ok|ok|sperre-doppelt sperre-oben-1 sperre-oben-2", first+"|"+second+"|"+
		s.queryText(t, "SELECT string_agg(slug, ' ' ORDER BY position) FROM articles WHERE slug LIKE 'sperre-%'"))
	for _, id := range append(above, articleID) {
		s.check(t, "Aufräumen: Artikel löschen", "ok", outcomeOf(service.Delete(context.Background(), id)))
	}
}
