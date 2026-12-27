package revisions

import (
	"reflect"
	"testing"
)

// TestDescribeChanges checks the readable setting changes in the version list:
// an empty value (setting did not exist) stays empty, the label comes from the
// new value when there is one, and the stored changes are not modified.
func TestDescribeChanges(t *testing.T) {
	config := Config{DescribeSetting: func(name, value string) (string, string) {
		return "label of " + name + "=" + value, "shown " + value
	}}
	stored := Changes{Settings: []SettingChange{
		{Name: "is_pinned", OldValue: "false", NewValue: "true"},
		{Name: "published_at", OldValue: "", NewValue: "draft"},
		{Name: "placement", OldValue: "footer", NewValue: ""},
	}}
	described := config.describeChanges(stored)
	want := []SettingChange{
		{Name: "label of is_pinned=true", OldValue: "shown false", NewValue: "shown true"},
		{Name: "label of published_at=draft", OldValue: "", NewValue: "shown draft"},
		{Name: "label of placement=footer", OldValue: "shown footer", NewValue: ""},
	}
	if !reflect.DeepEqual(described.Settings, want) {
		t.Errorf("describeChanges() = %+v, want %+v", described.Settings, want)
	}
	if stored.Settings[0].Name != "is_pinned" {
		t.Error("describeChanges must not modify the stored changes")
	}

	// Without DescribeSetting the changes stay as stored
	if got := (Config{}).describeChanges(stored); !reflect.DeepEqual(got, stored) {
		t.Errorf("without DescribeSetting: got %+v", got)
	}
}

// TestBuildListItems checks that a row links to the comparison and shows readable settings.
func TestBuildListItems(t *testing.T) {
	config := Config{BasePath: "/management/news", DescribeSetting: func(name, value string) (string, string) {
		return "label of " + name, "shown " + value
	}}
	items := config.buildListItems(7, []ListedVersion{{Revision: Revision{Version: 3}, IsLatest: true,
		Changes: Changes{Settings: []SettingChange{{Name: "is_pinned", NewValue: "true"}}}}})
	if len(items) != 1 || items[0].URL != "/management/news/7/versions/3" || !items[0].IsLatest {
		t.Fatalf("items = %+v, want version 3 with its address", items)
	}
	want := []SettingChange{{Name: "label of is_pinned", NewValue: "shown true"}}
	if got := items[0].Changes.Settings; !reflect.DeepEqual(got, want) {
		t.Errorf("settings = %+v, want %+v", got, want)
	}
	if items := config.buildListItems(7, nil); len(items) != 0 {
		t.Errorf("empty page: %+v", items)
	}
}
