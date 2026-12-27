// Tests for the registration of usage sources (usages.go); who sees which title is checked in test/e2e.

package media

import (
	"testing"

	"respawn/internal/auth"
)

func TestForeignUsagesShowOnlyTheKind(t *testing.T) {
	const source = "test source"
	if name := DefineUsageSource(source, "test.manage"); name != source {
		t.Errorf("DefineUsageSource = %q, want %q", name, source)
	}
	defer delete(usageSources, source)

	// Nobody is logged in: no title, but the usage itself stays
	items := []Item{{Usages: []Usage{{SourceType: source, SourceID: 7, Title: "Secret draft", URL: "/management/drafts/7"}}}}
	hideForeignUsages(items, nil)
	if want := (Usage{SourceType: source, SourceID: 7}); len(items[0].Usages) != 1 || items[0].Usages[0] != want {
		t.Errorf("usages = %+v, want only %+v", items[0].Usages, want)
	}
}

func TestDefineUsageSourceRefusesMistakes(t *testing.T) {
	defer delete(usageSources, "test source")
	DefineUsageSource("test source", "test.manage")
	for name, permissions := range map[string][]auth.Permission{"test source": {"test.manage"}, "without permission": nil} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			DefineUsageSource(name, permissions...)
		}()
	}
}
