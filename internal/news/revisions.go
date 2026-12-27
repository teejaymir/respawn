// Versioning of news: what a version contains and how it is shown; the service records and restores it.

package news

import (
	"context"
	"strconv"
	"time"

	"respawn/internal/messages"
	"respawn/internal/revisions"
	"respawn/web"
)

// mountRevisions mounts the version list, comparison and restore under
// /management/news/{id}/versions (management.access and news.edit).
func (h *Handler) mountRevisions(mux web.Router) {
	h.revisionHandler.Mount(mux, revisions.Config{
		Kind:               revisions.KindNews,
		BasePath:           "/management/news",
		AreaMenuItem:       "news",
		Permission:         PermEdit,
		IsInManagementArea: true,
		LoadEntity: func(ctx context.Context, postID int64) (revisions.Entity, error) {
			post, err := h.service.Get(ctx, postID)
			return revisions.Entity{Title: post.Title, UpdatedAt: post.UpdatedAt}, err
		},
		Restore:         h.service.Restore,
		DescribeSetting: h.describeRevisionSetting,
	})
}

// Names of the settings in a version (keys of revisions.Snapshot.Settings).
const (
	settingIsPinned    = "is_pinned"
	settingPublishedAt = "published_at"
)

// revisionSnapshot describes the stored state of a news post for the
// versioning. The settings must look exactly like in migration 0007_revisions
// (version 1 of the welcome news), otherwise the first unchanged save would
// show a phantom change: is_pinned "true"/"false", published_at "draft" or the
// time in UTC (RFC 3339).
//
// The notification switch is deliberately not part of it: toggling it alone must not create a version.
//
// Deliberately the time instead of the status (scheduled/published): a
// scheduled post is published by itself over time. With the status a phantom
// change would arise on the next save, whereas the time only changes
// through editing.
func revisionSnapshot(post Post) revisions.Snapshot {
	settings := map[string]string{settingIsPinned: strconv.FormatBool(post.IsPinned), settingPublishedAt: "draft"}
	if post.PublishedAt != nil {
		settings[settingPublishedAt] = post.PublishedAt.UTC().Format(time.RFC3339)
	}
	return revisions.Snapshot{Title: post.Title, Body: post.Body, Settings: settings}
}

// describeRevisionSetting returns label and readable value of a setting for the
// version list (revisions.Config.DescribeSetting), e.g. "Angepinnt": "ja".
func (h *Handler) describeRevisionSetting(name, value string) (string, string) {
	switch name {
	case settingIsPinned:
		return messages.Text("news.setting_pinned"), messages.TextWith("news.setting_pinned_value", value == "true")
	case settingPublishedAt:
		label := messages.Text("news.setting_publication")
		publishedAt, err := time.Parse(time.RFC3339, value)
		if err != nil {
			return label, messages.Text("news.setting_draft")
		}
		return label, messages.TextWith("news.setting_published_from", web.FormatDateTime(publishedAt, h.location))
	}
	return name, value
}
