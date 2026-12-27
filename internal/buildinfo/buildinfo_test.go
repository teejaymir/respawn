package buildinfo

import (
	"runtime/debug"
	"testing"
)

// TestVersionFromBuildInfo checks the fallback for binaries built without the version from the image:
// the short commit, "-dirty" for a changed working tree, "dev" without any information.
func TestVersionFromBuildInfo(t *testing.T) {
	buildWith := func(settings ...debug.BuildSetting) func() (*debug.BuildInfo, bool) {
		return func() (*debug.BuildInfo, bool) { return &debug.BuildInfo{Settings: settings}, true }
	}
	tests := []struct {
		name string
		read func() (*debug.BuildInfo, bool)
		want string
	}{
		{"clean checkout", buildWith(debug.BuildSetting{Key: "vcs.revision", Value: "0123456789abcdef"}, debug.BuildSetting{Key: "vcs.modified", Value: "false"}), "dev-0123456"},
		{"changed working tree", buildWith(debug.BuildSetting{Key: "vcs.revision", Value: "0123456789abcdef"}, debug.BuildSetting{Key: "vcs.modified", Value: "true"}), "dev-0123456-dirty"},
		{"no commit recorded (-buildvcs=false)", buildWith(), "dev"},
		{"no build information", func() (*debug.BuildInfo, bool) { return nil, false }, "dev"},
	}
	for _, test := range tests {
		if got := versionFromBuildInfo(test.read); got != test.want {
			t.Errorf("%s: version = %q, want %q", test.name, got, test.want)
		}
	}
}

// TestVersionPrefersTheValueFromTheBuild: the linker value wins over everything else.
func TestVersionPrefersTheValueFromTheBuild(t *testing.T) {
	previous := version
	t.Cleanup(func() { version = previous })
	version = "0.3.0"
	if got := Version(); got != "0.3.0" {
		t.Errorf("Version() = %q, want the value from the build", got)
	}
}

// TestStartedAtIsFixed: the start time does not move.
func TestStartedAtIsFixed(t *testing.T) {
	if StartedAt().IsZero() || !StartedAt().Equal(StartedAt()) {
		t.Errorf("StartedAt() = %v, want a fixed moment", StartedAt())
	}
}
