// Versioning of articles: what a version contains and how it is shown; the service records and restores it.

package articles

import (
	"context"

	"respawn/internal/messages"
	"respawn/internal/revisions"
	"respawn/web"
)

// mountRevisions mounts the version list, comparison and restore under
// /admin/articles/{id}/versions (permission articles.edit).
func (h *Handler) mountRevisions(mux web.Router) {
	h.revisionHandler.Mount(mux, revisions.Config{
		Kind:         revisions.KindArticle,
		BasePath:     "/admin/articles",
		AreaMenuItem: "articles",
		Permission:   PermEdit,
		LoadEntity: func(ctx context.Context, articleID int64) (revisions.Entity, error) {
			article, err := h.service.Get(ctx, articleID)
			return revisions.Entity{Title: article.Title, UpdatedAt: article.UpdatedAt}, err
		},
		Restore:         h.service.Restore,
		DescribeSetting: describeRevisionSetting,
	})
}

// Names of the settings in a version (keys of revisions.Snapshot.Settings).
const (
	settingStatus    = "status"
	settingAddress   = "address"
	settingPlacement = "placement"
)

// revisionSnapshot describes the stored state of an article for the
// versioning. The settings must look exactly like in migration
// 0007_revisions (version 1 of the prepared articles), otherwise the first
// unchanged save would show a phantom change: status "published"/"draft",
// address "/articles/<slug>", placement only for linked articles.
func revisionSnapshot(input Input) revisions.Snapshot {
	status := "draft"
	if input.IsPublished {
		status = "published"
	}
	settings := map[string]string{
		settingStatus:  status,
		settingAddress: publicURL(input.Slug),
	}
	if input.Placement != PlacementNone && input.Placement != "" {
		settings[settingPlacement] = input.Placement
	}
	return revisions.Snapshot{Title: input.Title, Body: input.Body, Settings: settings}
}

// describeRevisionSetting returns label and readable value of a setting for the
// version list (revisions.Config.DescribeSetting), e.g. "Status": "Entwurf".
func describeRevisionSetting(name, value string) (string, string) {
	switch name {
	case settingStatus:
		return messages.Text("articles.setting_status"), messages.TextWith("articles.setting_status_value", value == "published")
	case settingAddress:
		return messages.Text("articles.setting_address"), value
	case settingPlacement:
		return messages.Text("articles.setting_placement"), placementLabel(value)
	}
	return name, value
}
