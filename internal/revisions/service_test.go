package revisions

import (
	"strings"
	"testing"
)

// TestCompareWithPreviousAcrossPages checks the versions at the page boundary: the last one of a page is
// compared with the version after it, which is not listed itself; only version 1 is the first version and
// only the first one on the first page the latest.
func TestCompareWithPreviousAcrossPages(t *testing.T) {
	revisionWithLines := func(version int) Revision {
		return Revision{Version: version, Snapshot: Snapshot{Body: strings.Repeat("line\n", version)}}
	}

	firstPage := compareWithPrevious([]Revision{revisionWithLines(3), revisionWithLines(2), revisionWithLines(1)}, 2, true)
	if len(firstPage) != 2 || firstPage[0].Version != 3 || firstPage[1].Version != 2 {
		t.Fatalf("first page: %+v, want versions 3 and 2", firstPage)
	}
	if !firstPage[0].IsLatest || firstPage[1].IsLatest {
		t.Error("only the first version on the first page is the latest")
	}
	if changes := firstPage[1].Changes; changes.IsFirstVersion || changes.AddedLines != 1 {
		t.Errorf("last version on the first page: %+v, want one added line", changes)
	}

	secondPage := compareWithPrevious([]Revision{revisionWithLines(1)}, 2, false)
	if len(secondPage) != 1 || !secondPage[0].Changes.IsFirstVersion || secondPage[0].IsLatest {
		t.Errorf("second page: %+v, want only the first version, not the latest", secondPage)
	}
	if versions := compareWithPrevious(nil, 2, false); len(versions) != 0 {
		t.Errorf("empty page: %+v", versions)
	}
}
