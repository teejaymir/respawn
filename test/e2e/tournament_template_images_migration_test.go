//go:build e2e

package e2e

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/tournaments"
)

// applyMigrationsAfter spielt alle Migrationen nach der mit dem Pfad ein (Gegenstück zu applyMigrationsBefore).
func applyMigrationsAfter(t *testing.T, pool *pgxpool.Pool, migrationPath string) {
	t.Helper()
	migrationPaths, err := filepath.Glob(filepath.Join(filepath.Dir(migrationPath), "*.sql"))
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(migrationPaths)
	for _, path := range migrationPaths[slices.Index(migrationPaths, migrationPath)+1:] {
		applyMigrationFile(t, pool, path)
	}
}

// TestTournamentTemplateImagesMigration prüft die Migration 0052 auf Bestand: Sie trägt die Bilder aller Versionen so ein, wie es das
// nächste Speichern täte.
func TestTournamentTemplateImagesMigration(t *testing.T) {
	ctx := context.Background()
	pool := newFreshDatabase(t)
	migrationPath := applyMigrationsBefore(t, pool, "0052")
	exec := func(sql string, arguments ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, arguments...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	// readLines liefert die Zeilen einer Abfrage mit einer Textspalte
	readLines := func(sql string) string {
		t.Helper()
		rows, err := pool.Query(ctx, sql)
		if err != nil {
			t.Fatal(err)
		}
		lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(lines, "\n")
	}

	// 1. Bestand: Bilder, von denen eins schon verwendet und eins von Hand mit „tournaments“ getaggt ist, und die Vorlagen
	const (
		onlyOld    = "aaaaaaaa-0000-4000-8000-000000000001" // nur in der alten Version, als Original verlinkt
		both       = "aaaaaaaa-0000-4000-8000-000000000002" // in beiden Versionen und in einer zweiten Vorlage
		tagged     = "aaaaaaaa-0000-4000-8000-000000000003" // von Hand getaggt
		unused     = "aaaaaaaa-0000-4000-8000-000000000004"
		deleted    = "aaaaaaaa-0000-4000-8000-00000000000f" // gibt es nicht mehr
		usagesSQL  = `SELECT concat_ws('|', right(media_id::text, 1), source_type, source_id, title, url) FROM media_usages ORDER BY 1`
		tagsSQL    = `SELECT concat_ws('|', right(media_id::text, 1), tag, is_auto) FROM media_tags ORDER BY 1`
		versionSQL = `INSERT INTO tournament_template_versions (template_id, version, name, rules, team_size, round_minutes) VALUES ($1, $2, $3, $4, 1, 30)`
	)
	for _, mediaID := range []string{onlyOld, both, tagged, unused} {
		exec(`INSERT INTO media (id, filename, content_type, size, width, height, web_content_type, web_size, thumbnail_content_type, thumbnail_size, sha256)
			VALUES ($1, 'karte.png', 'image/png', 1, 1, 1, 'image/webp', 1, 'image/webp', 1, 'x')`, mediaID)
	}
	exec(`INSERT INTO media_usages (media_id, source_type, source_id, title, url) VALUES ($1, 'news', 5, 'News', '/management/news/5')`, both)
	exec(`INSERT INTO media_tags (media_id, tag, is_auto) VALUES ($1, 'news', true), ($2, 'tournaments', false)`, both, tagged)
	exec(`INSERT INTO tournament_templates (id) OVERRIDING SYSTEM VALUE VALUES (101), (102), (103)`)
	exec(versionSQL, 101, 1, "Alt", "[Karte](/media/"+onlyOld+"/original) ![](/media/"+both+")")
	exec(versionSQL, 101, 2, "Neu", "![](/media/"+both+"/thumbnail) ![](/media/"+both+") ![](/media/"+deleted+")")
	exec(versionSQL, 102, 1, "Zweite", "![](/media/"+both+") ![](/media/"+tagged+")")
	exec(versionSQL, 103, 1, "Ohne Bild", "Karten unter /media/ ansehen")

	// 2. Migration: Bilder aller Versionen, Titel der neuesten; das gelöschte und das unbenutzte Bild fehlen
	applyMigrationFile(t, pool, migrationPath)
	const templatePath = "/management/tournament-templates/"
	wantUsages := strings.Join([]string{
		"1|tournaments|101|Neu|" + templatePath + "101",
		"2|news|5|News|/management/news/5",
		"2|tournaments|101|Neu|" + templatePath + "101",
		"2|tournaments|102|Zweite|" + templatePath + "102",
		"3|tournaments|102|Zweite|" + templatePath + "102"}, "\n")
	wantTags := "1|tournaments|t\n2|news|t\n2|tournaments|t\n3|tournaments|f"
	checkState := func(moment string) {
		t.Helper()
		if usages := readLines(usagesSQL); usages != wantUsages {
			t.Errorf("%s: usages\n%s\nwant\n%s", moment, usages, wantUsages)
		}
		if tags := readLines(tagsSQL); tags != wantTags {
			t.Errorf("%s: tags\n%s\nwant\n%s", moment, tags, wantTags)
		}
	}
	checkState("after the migration")

	// 3. Ein echtes Speichern jeder Vorlage (nur die Teamgröße ändert sich) kommt zum selben Ergebnis. Der Service gehört zum
	//    neuesten Schema, deshalb kommen vorher die übrigen Migrationen
	applyMigrationsAfter(t, pool, migrationPath)
	service := tournaments.NewService(pool, slog.New(slog.NewTextHandler(io.Discard, nil)))
	for _, templateID := range []int64{101, 102, 103} {
		template, err := service.GetTemplate(ctx, templateID)
		if err != nil {
			t.Fatal(err)
		}
		latest, teamSize := template.Latest, template.Latest.TeamSize+1
		isCreated, err := service.SaveTemplateVersion(ctx, templateID, latest.CreatedAt, tournaments.TemplateInput{Name: latest.Name, Rules: latest.Rules,
			TeamSize: &teamSize, RoundMinutes: &latest.RoundMinutes, Format: latest.Format}, 0)
		if err != nil || !isCreated {
			t.Fatalf("saving template %d: created %t, %v", templateID, isCreated, err)
		}
	}
	checkState("after saving")
}
