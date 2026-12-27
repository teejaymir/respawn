// Package revisions versions texts: on every save of a news post or
// an article the state (title, text, settings) is recorded –
// but only if something has changed. One then sees what has changed compared to
// the previous version and can restore earlier states.
//
// The areas (news, articles) include the package: on saving they record their
// state in the same transaction (RecordInTx) and mount the version list, comparison and
// restore under their own address (Handler.Mount).
package revisions

import (
	"maps"
	"slices"
	"time"
)

// Kinds of versioned entries (column revisions.kind).
const (
	KindNews    = "news"
	KindArticle = "article"
)

// Snapshot is the state of an entry. Settings are the settings as
// language-neutral pairs (e.g. "status": "published"); Config.DescribeSetting
// turns them into the labels the version list shows.
type Snapshot struct {
	Title    string            `db:"title"`
	Body     string            `db:"body"`
	Settings map[string]string `db:"settings"`
}

// equals reports whether two states are equal (then no new version is created).
func (snapshot Snapshot) equals(other Snapshot) bool {
	return snapshot.Title == other.Title && snapshot.Body == other.Body &&
		maps.Equal(snapshot.Settings, other.Settings)
}

// Revision is a stored version.
type Revision struct {
	Snapshot
	Version       int       `db:"version"`
	CreatedByName string    `db:"created_by_name"` // nickname; empty if unknown (e.g. prepared content)
	CreatedAt     time.Time `db:"created_at"`
}

// SettingChange is a changed setting – stored values from compareSnapshots,
// readable ones after Config.describeChanges ("Status": "Entwurf" → "Veröffentlicht").
type SettingChange struct {
	Name     string
	OldValue string
	NewValue string
}

// Changes summarizes what has changed compared to the previous version.
type Changes struct {
	IsFirstVersion bool
	TitleChanged   bool
	AddedLines     int
	RemovedLines   int
	Settings       []SettingChange
}

// HasChanges reports whether anything at all has changed.
func (changes Changes) HasChanges() bool {
	return changes.IsFirstVersion || changes.TitleChanged || changes.AddedLines > 0 ||
		changes.RemovedLines > 0 || len(changes.Settings) > 0
}

// compareSnapshots determines the changes from previous to current; without
// a predecessor (nil) current is the first version.
func compareSnapshots(previous *Snapshot, current Snapshot) Changes {
	if previous == nil {
		return Changes{IsFirstVersion: true}
	}
	changes := Changes{TitleChanged: previous.Title != current.Title}
	for _, line := range diffLines(previous.Body, current.Body) {
		switch line.Kind {
		case Added:
			changes.AddedLines++
		case Removed:
			changes.RemovedLines++
		}
	}
	// Compare all settings of both states in a fixed (alphabetical) order
	settingNames := map[string]bool{}
	for name := range previous.Settings {
		settingNames[name] = true
	}
	for name := range current.Settings {
		settingNames[name] = true
	}
	for _, name := range slices.Sorted(maps.Keys(settingNames)) {
		if oldValue, newValue := previous.Settings[name], current.Settings[name]; oldValue != newValue {
			changes.Settings = append(changes.Settings, SettingChange{Name: name, OldValue: oldValue, NewValue: newValue})
		}
	}
	return changes
}
