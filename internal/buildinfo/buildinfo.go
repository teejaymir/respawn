// Package buildinfo tells which version of Respawn is running and since when. Admin → Übersicht
// shows both in the card "System", so an administrator can see at a glance whether the container
// was updated.
//
// The version is set when the image is built: scripts/container-image.sh passes it as the build
// argument IMAGE_VERSION (a release "0.3.0" or a branch with the short commit, "develop-1a2b3c4"),
// and the Dockerfile writes it into the variable version with the linker flag -X. A binary built
// any other way (make run, go run, tests) has no such value; it then reports the commit the Go
// toolchain recorded (debug.ReadBuildInfo, only with a git checkout and without -buildvcs=false),
// and finally "dev".
package buildinfo

import (
	"runtime/debug"
	"time"
)

// version is set by the linker (-X respawn/internal/buildinfo.version=…); empty without it.
var version string

// startedAt is the moment this process started; the package is initialised before anything else
// of Respawn runs.
var startedAt = time.Now()

// Version returns the running version: the value from the build, else the commit of the checkout
// ("dev-1a2b3c4", with "-dirty" when the working tree had changes), else "dev".
func Version() string {
	if version != "" {
		return version
	}
	return versionFromBuildInfo(debug.ReadBuildInfo)
}

// versionFromBuildInfo builds the fallback from the data the Go toolchain stored in the binary;
// readBuildInfo is debug.ReadBuildInfo, a parameter so that the test can give it other data.
func versionFromBuildInfo(readBuildInfo func() (*debug.BuildInfo, bool)) string {
	info, isAvailable := readBuildInfo()
	if !isAvailable {
		return "dev"
	}
	revision, isModified := "", false
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			revision = setting.Value
		case "vcs.modified":
			isModified = setting.Value == "true"
		}
	}
	if revision == "" {
		return "dev"
	}
	const shortRevisionLength = 7
	if len(revision) > shortRevisionLength {
		revision = revision[:shortRevisionLength]
	}
	if isModified {
		return "dev-" + revision + "-dirty"
	}
	return "dev-" + revision
}

// StartedAt returns when this process started.
func StartedAt() time.Time {
	return startedAt
}
