package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakePodman is a container program for check-published.sh. An image is a folder with its files as an archive, its settings, its ID,
// its digests (one per line) and its labels. Like the real one it reports a second digest for a list of images. An
// image with a file "refused" cannot be loaded. "Building" packs main.go of the source, so the result depends on what the script hands over.
const fakePodman = `#!/usr/bin/env bash
set -euo pipefail
images=${0%/*}/images
folder() { printf '%s/%s' "$images" "$(tr '/:' '__' <<<"$1")"; }
if [[ $1 == unshare ]]; then shift; printf '%s\n' "${@: -1}" >"${0%/*}/deleted"; exec "$@"; fi
[[ $1 == --root && $3 == --runroot && $2 == /var/tmp/respawn-check.* ]] || { echo "no storage of its own: $*" >&2; exit 1; }
shift 4
name="${*: -1}"
case "$1 $2" in
  "pull --quiet")
    [[ -d $(folder "$name") ]] || { echo "manifest unknown" >&2; exit 1; }
    [[ ! -e $(folder "$name")/refused ]] || { echo "toomanyrequests" >&2; exit 1; } ;;
  "image inspect")
    case "$4" in
      '{{.Id}}') cat "$(folder "$name")/id" ;;
      *revision*) cat "$(folder "$name")/revision" ;;
      *created*) cat "$(folder "$name")/created" ;;
      *image.version*) cat "$(folder "$name")/version" ;;
      *RepoDigests*) cat "$(folder "$name")/digests" ;;
      *) cat "$(folder "$name")/settings" ;;
    esac ;;
  "build --quiet")
    source_dir=$name labels=""
    while (($# > 0)); do
      [[ $1 != --build-arg ]] || labels+="$2,"
      [[ $1 != -t ]] || target=$(folder "$2")
      shift
    done
    mkdir -p "$target"
    tar -cf "$target/files.tar" --owner=0 --group=0 -C "$source_dir" main.go
    printf 'linux/amd64,{"Entrypoint":["/respawn"],"Labels":"%s"}\n' "$labels" >"$target/settings" ;;
  "create "*) echo "$name" ;;
  "export "*) cat "$(folder "$name")/files.tar" ;;
  *) echo "unexpected call: $*" >&2; exit 1 ;;
esac
`

// publishedRelease is everything check-published.sh looks at: the private repository, GitHub and the images on Docker Hub.
type publishedRelease struct {
	private, public repository
	podman          string
}

const checkedImage = "docker.io/someone/respawn"

// newPublishedRelease publishes v0.8.0 and v0.9.0 the way the workflows do, with the images that belong to them.
func newPublishedRelease(t *testing.T) publishedRelease {
	t.Helper()
	release := publishedRelease{newRepository(t), newPublicRepository(t), filepath.Join(t.TempDir(), "podman")}
	if err := os.WriteFile(release.podman, []byte(fakePodman), 0o755); err != nil {
		t.Fatal(err)
	}
	release.private.commit("Dockerfile", "FROM docker.io/a/b:1@sha256:abc AS prod\n", "pin the base image")
	for _, version := range []string{"0.8.0", "0.9.0"} {
		release.private.commit("main.go", "package main // "+version+"\n", version)
		release.private.release("v" + version)
		release.private.mustPublish(release.public.dir, "v"+version)
		release.putImage(version, version)
	}
	release.putImage("0.9.0", "latest")
	return release
}

// imageFolder returns the folder of an image in the fake registry.
func (r publishedRelease) imageFolder(tag string) string {
	return filepath.Join(filepath.Dir(r.podman), "images", strings.NewReplacer("/", "_", ":", "_").Replace(checkedImage+":"+tag))
}

// putImage stores the image of a version under a tag, built from the files of the private repository.
func (r publishedRelease) putImage(version, tag string) {
	t := r.private.t
	t.Helper()
	revision := r.private.git("rev-parse", "v"+version+"^{commit}")
	source := t.TempDir()
	r.run("git -C '" + r.private.dir + "' show v" + version + ":main.go >'" + source + "/main.go' && chmod 644 '" + source + "/main.go'")
	r.run("'" + r.podman + "' --root /var/tmp/respawn-check.test --runroot x build --quiet --build-arg IMAGE_VERSION=" + version +
		" --build-arg IMAGE_REVISION=" + revision + " --build-arg IMAGE_SOURCE=https://github.com/teejaymir/respawn" +
		" --build-arg IMAGE_CREATED=2027-01-01T10:00:00Z -t " + checkedImage + ":" + tag + " '" + source + "'")
	for name, content := range map[string]string{"id": "image of " + version, "revision": revision, "created": "2027-01-01T10:00:00Z",
		"version": version, "digests": checkedImage + "@sha256:" + version} {
		if err := os.WriteFile(filepath.Join(r.imageFolder(tag), name), []byte(content+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// run executes shell lines.
func (r publishedRelease) run(lines string) {
	r.private.t.Helper()
	if output, err := exec.Command("bash", "-ec", lines).CombinedOutput(); err != nil {
		r.private.t.Fatalf("%s: %v\n%s", lines, err, output)
	}
}

// changeImage runs shell lines in the folder of the image of 0.9.0, the archive unpacked under files.
func (r publishedRelease) changeImage(lines string) {
	r.private.t.Helper()
	r.run("cd '" + r.imageFolder("0.9.0") + "' && mkdir files && tar -xf files.tar -C files\n" + lines +
		"\ntar -cf files.tar --owner=${owner:-0} --group=0 -C files $(ls files)")
}

// check runs the script in a repository; further variables overwrite the usual ones.
func (r publishedRelease) check(in repository, version string, environment ...string) (bool, string) {
	r.private.t.Helper()
	return in.runScript("check-published.sh", strings.Fields(version), append([]string{"CONTAINER_CLI=" + r.podman, "PUBLIC_IMAGE=" + checkedImage,
		"PUBLIC_REPOSITORY=" + r.public.dir}, environment...)...)
}

// TestCheckPublished checks that every kind of manipulation is found, and that an untouched release passes.
func TestCheckPublished(t *testing.T) {
	if runtime.GOARCH != "amd64" {
		t.Skip("the script only runs on x86-64")
	}
	const filesDiffer, settingsDiffer = "DIFFERENT: files of the image", "DIFFERENT: settings of the image"
	for _, testCase := range []struct {
		name, version string
		change        func(publishedRelease)
		reason        string // empty: the check passes
	}{
		{"untouched", "0.9.0", nil, ""},
		{"older version, :latest belongs to the newer one", "0.8.0", nil, ""},
		{"other content", "0.9.0", func(r publishedRelease) { r.changeImage("echo 'package main // 0.9.1' | tr -d '\\n' >files/main.go") }, filesDiffer},
		{"additional file", "0.9.0", func(r publishedRelease) { r.changeImage("echo x >files/backdoor") }, filesDiffer},
		{"additional link", "0.9.0", func(r publishedRelease) { r.changeImage("ln -s /data files/link") }, filesDiffer},
		{"other rights", "0.9.0", func(r publishedRelease) { r.changeImage("chmod 4755 files/main.go") }, filesDiffer},
		{"other owner", "0.9.0", func(r publishedRelease) { r.changeImage("owner=65532") }, filesDiffer},
		{"other start command", "0.9.0", func(r publishedRelease) { r.changeImage("sed -i 's#/respawn\"#/backdoor\"#' settings") }, settingsDiffer},
		{"image of another version", "0.9.0", func(r publishedRelease) { r.putImage("0.8.0", "0.9.0") }, "DIFFERENT: commit in the image"},
		{"another :latest", "0.9.0", func(r publishedRelease) { r.putImage("0.8.0", "latest") }, "DIFFERENT: :latest is another image, sha256:0.8.0. It calls itself 0.8.0"},
		{"another :latest with control characters", "0.9.0", func(r publishedRelease) {
			r.putImage("0.8.0", "latest")
			r.run("printf '0.8.0\\033[2K' >'" + r.imageFolder("latest") + "/version'")
		}, "DIFFERENT: :latest is another image, sha256:0.8.0. It names no version"},
		{"another :latest and a higher tag that was never published", "0.9.0", func(r publishedRelease) {
			r.putImage("0.8.0", "latest")
			r.private.commit("main.go", "package main // develop", "unreleased")
			r.private.git("tag", "-a", "v0.10.0", "-m", "not on main")
		}, "DIFFERENT: :latest is another image"},
		{"list behind :latest", "0.9.0", func(r publishedRelease) {
			r.run("echo '" + checkedImage + "@sha256:other' >>'" + r.imageFolder("latest") + "/digests'")
		}, "DIFFERENT: several images behind :latest (sha256:0.9.0 and sha256:other)"},
		{"list behind the version", "0.9.0", func(r publishedRelease) {
			r.run("echo '" + checkedImage + "@sha256:other' >>'" + r.imageFolder("0.9.0") + "/digests'")
		}, "DIFFERENT: several images behind :0.9.0"},
		{"no :latest", "0.9.0", func(r publishedRelease) { r.run("rm -r '" + r.imageFolder("latest") + "'") }, "NOT CHECKED: :latest"},
		{":latest cannot be loaded", "0.9.0", func(r publishedRelease) { r.run("touch '" + r.imageFolder("latest") + "/refused'") }, "NOT CHECKED: :latest"},
		{"no image", "0.9.0", func(r publishedRelease) { r.run("rm -r '" + r.imageFolder("0.9.0") + "'") }, "cannot load " + checkedImage + ":0.9.0"},
		{"control characters in a label", "0.9.0", func(r publishedRelease) {
			r.changeImage("printf '%040d\\033[2Ksame: everything' 0 >revision")
		}, "does not come from our workflow"},
		{"other files on GitHub", "0.9.0", func(r publishedRelease) { r.public.git("update-ref", "refs/tags/v0.9.0", "v0.8.0^{commit}") }, "DIFFERENT: files of v0.9.0 on GitHub"},
		{"tag missing on GitHub", "0.9.0", func(r publishedRelease) { r.public.git("tag", "-d", "v0.9.0") }, "NOT CHECKED: v0.9.0 on GitHub"},
		{"release not on GitHub yet", "0.9.0", func(r publishedRelease) {
			r.public.git("tag", "-d", "v0.9.0")
			r.public.git("update-ref", "refs/heads/main", "v0.8.0^{commit}")
		}, "NOT CHECKED: main on GitHub"},
		{"other files on main on GitHub", "0.9.0", func(r publishedRelease) { r.public.git("update-ref", "refs/heads/main", "v0.8.0^{commit}") }, "DIFFERENT: files on main on GitHub"},
		{"unknown version", "0.9.5", nil, "tag v0.9.5 not found"},
		{"tag instead of a version", "v0.9.0", nil, "usage:"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			release := newPublishedRelease(t)
			if testCase.change != nil {
				testCase.change(release)
			}
			succeeded, output := release.check(release.private, testCase.version)
			if testCase.reason != "" {
				expectRefused(t, testCase.name, succeeded, output, testCase.reason)
			} else if !succeeded || strings.Contains(output, "DIFFERENT") || !strings.Contains(output, testCase.version+" is what its source says") {
				t.Errorf("succeeded = %v, output:\n%s", succeeded, output)
			}
			if strings.HasPrefix(testCase.reason, "NOT CHECKED") && strings.Contains(output, "DIFFERENT") {
				t.Errorf("what could not be loaded is reported as a manipulation:\n%s", output)
			}
			if strings.Contains(output, "\033") {
				t.Errorf("control characters of the image reach the terminal: %q", output)
			}
			if deleted, err := os.ReadFile(filepath.Join(filepath.Dir(release.podman), "deleted")); err == nil {
				if _, err := os.Stat(strings.TrimSpace(string(deleted))); !os.IsNotExist(err) {
					t.Errorf("the working directory %s is still there", deleted)
				}
			} else if testCase.reason != "usage:" && !strings.Contains(testCase.reason, "not found") {
				t.Error("the script did not clean up")
			}
		})
	}
}

// TestCheckPublishedLatestOnRequest checks the end of a repair: when the highest version was removed, :latest has to be another one,
// and only on request it is compared with that. Without the request the last line says that nobody looked at it.
func TestCheckPublishedLatestOnRequest(t *testing.T) {
	if runtime.GOARCH != "amd64" {
		t.Skip("the script only runs on x86-64")
	}
	release := newPublishedRelease(t)
	succeeded, output := release.check(release.private, "0.8.0")
	if !succeeded || !strings.HasSuffix(output, "0.8.0 is what its source says. Not compared: :latest and main on GitHub, they belong to v0.9.0\n") {
		t.Errorf("without the request: succeeded = %v, output:\n%s", succeeded, output)
	}
	succeeded, output = release.check(release.private, "--latest 0.8.0")
	expectRefused(t, "still the removed version", succeeded, output, "DIFFERENT: :latest is another image, sha256:0.9.0")
	release.putImage("0.8.0", "latest")
	succeeded, output = release.check(release.private, "--latest 0.8.0")
	if !succeeded || !strings.HasSuffix(output, "0.8.0 is what its source says. Not compared: main on GitHub, it belongs to v0.9.0\n") {
		t.Errorf("after the repair: succeeded = %v, output:\n%s", succeeded, output)
	}
}

// TestCheckPublishedFromGitHub checks that somebody without the private repository can compare too. The commit named in the image
// does not exist there, the script says so.
func TestCheckPublishedFromGitHub(t *testing.T) {
	if runtime.GOARCH != "amd64" {
		t.Skip("the script only runs on x86-64")
	}
	release := newPublishedRelease(t)
	clone := repository{t, t.TempDir()}
	clone.git("clone", "-q", release.public.dir, ".")
	succeeded, output := release.check(clone, "0.9.0")
	if !succeeded || !strings.Contains(output, "that cannot be checked here") {
		t.Errorf("succeeded = %v, output:\n%s", succeeded, output)
	}
	release.changeImage("echo x >files/backdoor")
	succeeded, output = release.check(clone, "0.9.0")
	expectRefused(t, "manipulated image", succeeded, output, "DIFFERENT: files of the image")
}

// TestCheckPublishedWithoutGitHub checks that a clone from GitHub does not report an attack only because GitHub does not answer:
// without it nobody knows whether the commit named in the image had to exist here.
func TestCheckPublishedWithoutGitHub(t *testing.T) {
	if runtime.GOARCH != "amd64" {
		t.Skip("the script only runs on x86-64")
	}
	release := newPublishedRelease(t)
	clone := repository{t, t.TempDir()}
	clone.git("clone", "-q", release.public.dir, ".")
	succeeded, output := release.check(clone, "0.9.0", "PUBLIC_REPOSITORY="+t.TempDir())
	expectRefused(t, "GitHub does not answer", succeeded, output, "NOT CHECKED: commit in the image")
	if strings.Contains(output, "DIFFERENT") {
		t.Errorf("an outage is reported as a manipulation:\n%s", output)
	}
}

// TestCheckPublishedLineEndings checks that Git settings of the computer do not change the files that are built.
func TestCheckPublishedLineEndings(t *testing.T) {
	if runtime.GOARCH != "amd64" {
		t.Skip("the script only runs on x86-64")
	}
	release := newPublishedRelease(t)
	release.private.git("config", "core.autocrlf", "true")
	release.private.git("config", "tar.umask", "077")
	if succeeded, output := release.check(release.private, "0.9.0"); !succeeded {
		t.Errorf("another Git setting looks like a manipulation:\n%s", output)
	}
}

// TestCheckPublishedAsRoot checks that root is refused before anything is loaded: "podman unshare" does not work there, the storage
// with the checked image would stay.
func TestCheckPublishedAsRoot(t *testing.T) {
	release := newPublishedRelease(t)
	programs := t.TempDir()
	if err := os.WriteFile(filepath.Join(programs, "id"), []byte("#!/bin/sh\necho 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	succeeded, output := release.check(release.private, "0.9.0", "PATH="+programs+":"+os.Getenv("PATH"))
	expectRefused(t, "root", succeeded, output, "run it as a normal user")
}
