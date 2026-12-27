// The service for tournament templates: a template is a list of immutable versions, tournaments refer to one of them.
// A template and the images it uses are saved in one transaction: either all of it or nothing.

package tournaments

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/media"
)

// mediaUsageSource is the name under which templates report the images of their rules to the media library.
var mediaUsageSource = media.DefineUsageSource("tournaments", PermManage)

// ListTemplates returns all templates by name with the number of versions and tournaments.
func (s *Service) ListTemplates(ctx context.Context) ([]Template, error) {
	return s.store.ListTemplates(ctx)
}

// GetTemplate returns a template with the rules of its latest version and the list of its versions; ErrTemplateNotFound.
func (s *Service) GetTemplate(ctx context.Context, templateID int64) (TemplateDetails, error) {
	return s.store.GetTemplate(ctx, templateID)
}

// GetTemplateVersion returns a version; ErrTemplateVersionNotFound.
func (s *Service) GetTemplateVersion(ctx context.Context, versionID int64) (TemplateVersion, error) {
	return s.store.GetTemplateVersion(ctx, versionID)
}

// GetTournamentRules returns the version the tournament was read with, together with its rules. It looks for that
// version, not for the one the tournament has by now: name, number and rules always belong together, also when somebody
// switches the version meanwhile. If the version is gone, the tournament was deleted or moved to another template since
// it was read; ErrTournamentNotFound, because the tournament as the caller knows it no longer exists.
func (s *Service) GetTournamentRules(ctx context.Context, tournament Tournament) (VersionWithRules, error) {
	rules, err := s.store.GetRules(ctx, tournament.Version.ID)
	if errors.Is(err, ErrTemplateVersionNotFound) {
		return VersionWithRules{}, ErrTournamentNotFound
	}
	return VersionWithRules{TemplateVersion: tournament.Version, Rules: rules}, err
}

// GetVersionOfTemplate returns the version of a template with the number, with its rules; ErrTemplateVersionNotFound.
func (s *Service) GetVersionOfTemplate(ctx context.Context, templateID int64, versionNumber int32) (VersionWithRules, error) {
	return s.store.GetVersionOfTemplate(ctx, templateID, versionNumber)
}

// FindNewerVersion returns the latest version of the template of used if it is newer than used, otherwise nil.
func (s *Service) FindNewerVersion(ctx context.Context, used TemplateVersion) (*NewerVersion, error) {
	return s.store.FindNewerVersion(ctx, used)
}

// ListLatestVersions returns the latest version of each template by name (choice in the tournament form).
func (s *Service) ListLatestVersions(ctx context.Context) ([]TemplateVersion, error) {
	return s.store.ListLatestVersions(ctx)
}

// ListTournamentsOfTemplate returns the tournaments that use a version of the template, newest first.
func (s *Service) ListTournamentsOfTemplate(ctx context.Context, templateID int64) ([]TemplateTournament, error) {
	return s.store.ListTournamentsOfTemplate(ctx, templateID)
}

// CreateTemplate creates a template with version 1 and returns its ID; ErrNameTaken. Check the input with Validate first.
func (s *Service) CreateTemplate(ctx context.Context, input TemplateInput, actorUserID int64) (templateID int64, err error) {
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var err error
		if templateID, err = s.store.CreateTemplateInTx(ctx, tx, input, actorUserID); err != nil {
			return err
		}
		return s.syncTemplateImagesInTx(ctx, tx, templateID, input.Name)
	})
	if err != nil {
		return 0, err
	}
	return templateID, nil
}

// SaveTemplateVersion adds a version if something changed compared with the latest one; isCreated reports whether it did.
// loadedAt is created_at of the latest version as the form was loaded: if somebody has saved the template since then,
// nothing is saved (ErrTemplateChanged). Other errors: ErrTemplateNotFound, ErrNameTaken. Check the input with Validate first.
func (s *Service) SaveTemplateVersion(ctx context.Context, templateID int64, loadedAt time.Time, input TemplateInput, actorUserID int64) (isCreated bool, err error) {
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var err error
		if isCreated, err = s.store.SaveTemplateVersionInTx(ctx, tx, templateID, loadedAt, input, actorUserID); err != nil || !isCreated {
			return err
		}
		return s.syncTemplateImagesInTx(ctx, tx, templateID, input.Name)
	})
	if err != nil {
		return false, err
	}
	return isCreated, nil
}

// syncTemplateImagesInTx reports the images of all versions, not only of the latest: old versions stay visible, and
// tournaments keep using them. name is that of the latest version. Last step of the transaction (media.SyncUsagesInTx).
func (s *Service) syncTemplateImagesInTx(ctx context.Context, tx pgx.Tx, templateID int64, name string) error {
	allRules, err := s.store.ListRulesWithImagesInTx(ctx, tx, templateID)
	if err != nil {
		return err
	}
	var mediaIDs []string
	for _, rules := range allRules {
		mediaIDs = append(mediaIDs, media.IDsInMarkdown(rules)...)
	}
	slices.Sort(mediaIDs)
	return media.SyncUsagesInTx(ctx, tx, mediaUsageSource, templateID, name, managementTemplateURL(templateID), slices.Compact(mediaIDs))
}

// DeleteTemplate deletes a template with all versions and releases its images. Errors: ErrTemplateNotFound, ErrTemplateInUse.
func (s *Service) DeleteTemplate(ctx context.Context, templateID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := s.store.DeleteTemplateInTx(ctx, tx, templateID); err != nil {
			return err
		}
		return media.SyncUsagesInTx(ctx, tx, mediaUsageSource, templateID, "", "", nil)
	})
}
