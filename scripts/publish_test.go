// Package scripts holds the tests of the shell scripts that publish a release: container-image.sh,
// publish-source.sh, check-release-tag.sh, newer-release.sh and check-private-data.sh, and of check-published.sh, which compares it afterwards. What
// they push is public for good, so their limits are checked against throwaway repositories and a fake container program. Needs git
// and bash.
package scripts

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const (
	homelabHost    = "git.homelab-example.org"
	privateAddress = "private.person@homelab-example.org"
	publicAddress  = "someone@users.noreply.github.com"
	privateDate    = "1767323045 +0100" // of all private commits and tags
)

// repository is a throwaway Git repository.
type repository struct {
	t   *testing.T
	dir string
}

// git runs a Git command in the repository as the private person and returns its trimmed output.
func (r repository) git(arguments ...string) string {
	r.t.Helper()
	return r.gitAs(privateAddress, arguments...)
}

// gitAs runs a Git command as the person with this mail address.
func (r repository) gitAs(address string, arguments ...string) string {
	r.t.Helper()
	command := exec.Command("git", arguments...)
	command.Dir = r.dir
	command.Env = append(cleanEnvironment(), "GIT_AUTHOR_NAME=Private", "GIT_AUTHOR_EMAIL="+address, "GIT_AUTHOR_DATE="+privateDate,
		"GIT_COMMITTER_NAME=Private", "GIT_COMMITTER_EMAIL="+address, "GIT_COMMITTER_DATE="+privateDate)
	output, err := command.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %s: %v\n%s", strings.Join(arguments, " "), err, output)
	}
	return strings.TrimSpace(string(output))
}

// write saves a file of the repository without committing it.
func (r repository) write(name, content string) {
	r.t.Helper()
	path := filepath.Join(r.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// commit saves a file and commits everything on the current branch.
func (r repository) commit(name, content, message string) {
	r.t.Helper()
	r.write(name, content)
	r.git("add", "-A")
	r.git("commit", "-q", "-m", message)
}

// release presets the version in the example settings, sets an annotated tag on that commit, as in Gitea, and moves origin/main there.
func (r repository) release(tag string) {
	r.t.Helper()
	r.commit("deploy/.env.example", "# RESPAWN_VERSION=latest\nRESPAWN_VERSION="+strings.TrimPrefix(tag, "v")+"\n", "prepare "+tag)
	r.git("tag", "-a", tag, "-m", "Release "+tag)
	r.git("update-ref", "refs/remotes/origin/main", "HEAD")
}

// cleanEnvironment is the environment without Git settings of the person running the tests.
func cleanEnvironment() []string {
	return []string{"PATH=" + os.Getenv("PATH"), "HOME=/nonexistent", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "TMPDIR=" + os.TempDir()}
}

// wrapGit returns a PATH with a git in front that runs the given shell lines first; "$@" is the call, real_git
// the program itself. So a test can change something or fail in the middle of a script.
func wrapGit(t *testing.T, lines string) string {
	t.Helper()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	script := "#!/usr/bin/env bash\nreal_git='" + realGit + "'\n" + lines + "\nexec \"$real_git\" \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return "PATH=" + dir + ":" + os.Getenv("PATH")
}

// newRepository creates the private repository: an old commit with a file deleted later, a LICENSE, and
// push.followTags switched on, as some people have it.
func newRepository(t *testing.T) repository {
	t.Helper()
	private := repository{t, t.TempDir()}
	private.git("init", "-q", "-b", "main")
	private.git("config", "push.followTags", "true")
	private.commit("old-secret.txt", "deleted later, never public", "private beginning at "+homelabHost)
	private.git("tag", "-a", "v0.1.0", "-m", "Release 0.1.0")
	private.git("rm", "-q", "old-secret.txt")
	private.commit("LICENSE", "AGPL", "add a license")
	private.commit("main.go", "package main // 1", "first version")
	return private
}

// newPublicRepository creates the empty target.
func newPublicRepository(t *testing.T) repository {
	t.Helper()
	public := repository{t, t.TempDir()}
	public.git("init", "-q", "--bare", "-b", "main")
	return public
}

// runScript runs a script in the repository and returns whether it succeeded, and its output.
func (r repository) runScript(script string, arguments []string, environment ...string) (bool, string) {
	r.t.Helper()
	path, err := filepath.Abs(script)
	if err != nil {
		r.t.Fatal(err)
	}
	command := exec.Command("bash", append([]string{path}, arguments...)...)
	command.Dir = r.dir
	command.Env = append(cleanEnvironment(), environment...)
	output, err := command.CombinedOutput()
	if _, isExit := err.(*exec.ExitError); err != nil && !isExit {
		r.t.Fatal(err)
	}
	return err == nil, string(output)
}

// publish runs publish-source.sh for a tag; further variables overwrite the usual ones.
func (r repository) publish(target, tag string, environment ...string) (bool, string) {
	r.t.Helper()
	return r.runScript("publish-source.sh", nil, append([]string{"GIT_REF=refs/tags/" + tag, "HOMELAB_REPOSITORY=" + homelabHost,
		"PUBLISH_URL=" + target, "PUBLISH_AUTHOR_NAME=Public", "PUBLISH_AUTHOR_EMAIL=" + publicAddress}, environment...)...)
}

// mustPublish publishes and expects success.
func (r repository) mustPublish(target, tag string) string {
	r.t.Helper()
	succeeded, output := r.publish(target, tag)
	if !succeeded {
		r.t.Fatalf("publishing %s failed:\n%s", tag, output)
	}
	return output
}

// expectRefused checks that a script failed for the expected reason.
func expectRefused(t *testing.T, name string, succeeded bool, output, reason string) {
	t.Helper()
	if succeeded || !strings.Contains(output, reason) {
		t.Errorf("%s: succeeded = %v, want a refusal with %q, got:\n%s", name, succeeded, reason, output)
	}
}

// allObjects returns type and content of everything stored in the repository, reachable or not.
func (r repository) allObjects() (types map[string]int, content string) {
	r.t.Helper()
	types = map[string]int{}
	var all strings.Builder
	for _, line := range strings.Split(r.git("cat-file", "--batch-all-objects", "--batch-check=%(objecttype) %(objectname)"), "\n") {
		objectType, name, found := strings.Cut(line, " ")
		if !found {
			continue
		}
		types[objectType]++
		if objectType != "tree" {
			all.WriteString(r.git("cat-file", objectType, name) + "\n")
		}
	}
	return types, all.String()
}

// TestPublishSource publishes two releases: every one is a single commit with exactly the files of its tag, and
// nothing of the private history arrives, not even an unreachable object.
func TestPublishSource(t *testing.T) {
	private, public := newRepository(t), newPublicRepository(t)
	private.release("v0.7.0")
	private.mustPublish(public.dir, "v0.7.0")
	private.commit("work.txt", "in between", "private work")
	private.commit("main.go", "package main // 2", "second version")
	private.release("v0.10.0")
	public.git("tag", "website", "main")
	website := repository{t, t.TempDir()}
	website.git("clone", "-q", public.dir, ".")
	website.commit("patch.txt", "proposed on the website", "patch")
	website.git("push", "-q", "origin", "HEAD:refs/heads/patch-1") // a branch made on the website is no obstacle
	private.mustPublish(public.dir, "v0.10.0")
	public.git("branch", "-q", "-D", "patch-1")
	public.git("reflog", "expire", "--expire=now", "--all")
	public.git("gc", "-q", "--prune=now")
	if tag := private.git("tag", "--list", "website"); tag != "" {
		t.Error("a public tag arrived among the private ones")
	}
	public.git("tag", "-d", "website")

	const person = "|Public|" + publicAddress + "|1767323045 +0000|Public|" + publicAddress + "|1767323045 +0000"
	if got, want := public.git("log", "--date=raw", "--format=%s|%an|%ae|%ad|%cn|%ce|%cd", "main"),
		"Release 0.10.0"+person+"\nRelease 0.7.0"+person; got != want {
		t.Errorf("public commits:\n%s\nwant:\n%s", got, want)
	}
	if got, want := public.git("for-each-ref", "--format=%(refname) %(objecttype)"),
		"refs/heads/main commit\nrefs/tags/v0.10.0 commit\nrefs/tags/v0.7.0 commit"; got != want {
		t.Errorf("public refs:\n%s\nwant:\n%s", got, want)
	}
	for _, tag := range []string{"v0.7.0", "v0.10.0"} {
		if got, want := public.git("rev-parse", tag+"^{tree}"), private.git("rev-parse", tag+"^{tree}"); got != want {
			t.Errorf("%s: files %s, want those of the private tag %s", tag, got, want)
		}
	}
	types, content := public.allObjects()
	if types["commit"] != 2 || types["tag"] != 0 {
		t.Errorf("stored objects = %v, want 2 commits and no tag", types)
	}
	for _, secret := range []string{"homelab-example.org", "deleted later, never public", "private beginning", "private work"} {
		if strings.Contains(content, secret) {
			t.Errorf("%q is public", secret)
		}
	}
	if !strings.Contains(content, "package main // 2") {
		t.Error("the search does not see the files, the check above proves nothing")
	}
}

// TestPublishSourceRepeated checks repeated and late runs: they change nothing.
func TestPublishSourceRepeated(t *testing.T) {
	private, public := newRepository(t), newPublicRepository(t)
	private.release("v0.7.0")
	if succeeded, output := private.publish(public.dir, "v0.7.0", "DRY_RUN=true"); !succeeded || !strings.Contains(output, "dry-run: nothing pushed") {
		t.Fatalf("dry run: succeeded = %v\n%s", succeeded, output)
	}
	if refs := public.git("for-each-ref"); refs != "" {
		t.Fatalf("the dry run pushed %s", refs)
	}
	private.mustPublish(public.dir, "v0.7.0")
	private.commit("main.go", "package main // 2", "second version")
	private.release("v0.9.0")
	private.mustPublish(public.dir, "v0.9.0")
	private.commit("main.go", "package main // 3", "third version")
	private.release("v0.9.1")
	private.commit("main.go", "package main // 4", "fourth version")
	private.release("v0.10.0")
	private.mustPublish(public.dir, "v0.10.0")
	before := public.git("for-each-ref")

	for _, tag := range []string{"v0.7.0", "v0.10.0"} {
		if output := private.mustPublish(public.dir, tag); !strings.Contains(output, tag+" is already public, nothing to do") {
			t.Errorf("repeating %s:\n%s", tag, output)
		}
	}
	succeeded, output := private.publish(public.dir, "v0.9.1")
	expectRefused(t, "late version", succeeded, output, "v0.9.1 is older than the public v0.10.0")
	if after := public.git("for-each-ref"); after != before {
		t.Errorf("public refs changed from\n%s\nto\n%s", before, after)
	}

	// What was fetched from one target does not count for the next
	other := newPublicRepository(t)
	private.mustPublish(other.dir, "v0.9.0")
	private.mustPublish(other.dir, "v0.10.0")
	if tags := other.git("tag"); tags != "v0.10.0\nv0.9.0" {
		t.Errorf("tags of the second target: %s", tags)
	}
}

// TestPublishSourceRefuses checks everything that stops a publication; the target stays as it was.
func TestPublishSourceRefuses(t *testing.T) {
	changePublicMain := func(public repository, tag string) {
		clone := repository{public.t, public.t.TempDir()}
		clone.git("clone", "-q", public.dir, ".")
		clone.commit("foreign.txt", "changed on the website", "foreign change")
		clone.git("push", "-q", "origin", "HEAD:main")
		if tag != "" {
			clone.git("push", "-q", "origin", "HEAD:refs/tags/"+tag)
		}
	}
	cases := []struct {
		name, tag, reason string
		prepare           func(private, public repository)
		environment       []string
	}{
		{"tag beside main", "v0.8.0", "tag v0.8.0 is not on main", func(private, _ repository) {
			private.git("switch", "-q", "-c", "develop")
			private.commit("main.go", "package main // develop", "unreleased")
			private.git("tag", "-a", "v0.8.0", "-m", "Release")
		}, nil},
		{"tag on a merged commit of develop", "v0.8.0", "tag v0.8.0 is not on main", func(private, _ repository) {
			private.git("switch", "-q", "-c", "develop")
			private.commit("main.go", "package main // half done", "half done")
			private.git("tag", "-a", "v0.8.0", "-m", "Release")
			private.commit("main.go", "package main // done", "done")
			private.git("switch", "-q", "main")
			private.git("merge", "-q", "--no-ff", "-m", "Release 0.9.0", "develop")
			private.release("v0.9.0")
		}, nil},
		{"version before the license", "v0.1.0", "tag v0.1.0 contains no LICENSE", nil, nil},
		{"no version tag", "v0.8.0-rc1", "is not published (only tags vX.Y.Z)", nil, nil},
		{"unknown tag", "v0.8.0", "tag v0.8.0 not found", nil, nil},
		{"private host in a file", "v0.8.0", "private data: address of the own Gitea in docs/a.md", func(private, _ repository) {
			private.commit("docs/a.md", "see https://Git.Homelab-Example.org/x", "mention")
			private.release("v0.8.0")
		}, nil},
		{"private author address", "v0.8.0", "private data: address of the own Gitea in author, committer or message", func(private, _ repository) {
			private.commit("main.go", "package main // 2", "second version")
			private.release("v0.8.0")
		}, []string{"PUBLISH_AUTHOR_EMAIL=" + privateAddress}},
		{"private address of another domain", "v0.8.0", "private data: mail address from the commits in author, committer or message", func(private, _ repository) {
			private.gitAs("other.person@mail-example.net", "commit", "-q", "--allow-empty", "-m", "from another person")
			private.release("v0.8.0")
		}, []string{"PUBLISH_AUTHOR_EMAIL=other.person@mail-example.net"}},
		{"foreign commit on the public main", "v0.8.0", " in the public repository is no release", func(private, public repository) {
			private.commit("main.go", "package main // 2", "second version")
			private.release("v0.8.0")
			changePublicMain(public, "")
		}, nil},
		{"foreign commit with another tag", "v0.8.0", " in the public repository is no release", func(private, public repository) {
			private.commit("main.go", "package main // 2", "second version")
			private.release("v0.8.0")
			changePublicMain(public, "website")
		}, nil},
		{"private branch pushed by hand", "v0.8.0", " in the public repository is no release", func(private, public repository) {
			private.commit("main.go", "package main // 2", "second version")
			private.release("v0.8.0")
			private.git("-c", "push.followTags=false", "push", "-q", public.dir, "HEAD:refs/heads/develop") // the branch alone
		}, nil},
		{"foreign commit with a tag like a version", "v0.8.0", " in the public repository is no release", func(private, public repository) {
			private.commit("main.go", "package main // 2", "second version")
			private.release("v0.8.0")
			changePublicMain(public, "vorschau")
		}, nil},
		{"private tag pushed by hand", "v0.8.0", " in the public repository is no release", func(private, public repository) {
			private.commit("main.go", "package main // 2", "second version")
			private.release("v0.8.0")
			private.git("push", "-q", public.dir, "v0.8.0")
		}, nil},
		{"same version with other files", "v0.8.0", "v0.8.0 is public with other files", func(private, public repository) {
			private.commit("main.go", "package main // 2", "second version")
			private.release("v0.8.0")
			changePublicMain(public, "v0.8.0")
		}, nil},
		{"target refuses the tag, main stays too", "v0.8.0", "push failed, v0.8.0 is not public so far", func(private, public repository) {
			private.commit("main.go", "package main // 2", "second version")
			private.release("v0.8.0")
			public.write("hooks/update", "#!/bin/sh\ncase $1 in refs/tags/*) exit 1;; esac\n")
			if err := os.Chmod(filepath.Join(public.dir, "hooks/update"), 0o755); err != nil {
				public.t.Fatal(err)
			}
		}, nil},
		{"incomplete history", "v0.7.0", "the history is incomplete", func(private, _ repository) {
			private.write(".git/shallow", private.git("rev-parse", "HEAD")+"\n")
		}, nil},
		{"target not reachable", "v0.7.0", "public repository not reachable or login refused", nil, []string{"PUBLISH_URL=/nonexistent/respawn.git"}},
		{"no variable", "v0.7.0", "HOMELAB_REPOSITORY missing", nil, []string{"HOMELAB_REPOSITORY="}},
		{"login data in the address", "v0.7.0", "PUBLISH_URL must not contain login data", nil, []string{"PUBLISH_URL=https://name:token@example.org/x.git"}},
		{"unencrypted address", "v0.7.0", "PUBLISH_URL must begin with https://", nil, []string{"PUBLISH_URL=http://example.org/x.git"}},
		{"no token", "v0.7.0", "PUBLISH_TOKEN missing", nil, []string{"PUBLISH_URL=https://example.org/x.git"}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			private, public := newRepository(t), newPublicRepository(t)
			private.release("v0.7.0")
			private.mustPublish(public.dir, "v0.7.0")
			if testCase.prepare != nil {
				testCase.prepare(private, public)
			}
			before := public.git("for-each-ref")
			succeeded, output := private.publish(public.dir, testCase.tag, testCase.environment...)
			expectRefused(t, testCase.name, succeeded, output, testCase.reason)
			if after := public.git("for-each-ref"); after != before {
				t.Errorf("public refs changed from\n%s\nto\n%s", before, after)
			}
		})
	}
}

// TestPublishSourceAfterReset checks the way back from docs/entwicklung/quellcode-veroeffentlichen.md: after somebody
// changed the public main and it is set back to the last release, the next one goes through.
func TestPublishSourceAfterReset(t *testing.T) {
	private, public := newRepository(t), newPublicRepository(t)
	private.release("v0.7.0")
	private.mustPublish(public.dir, "v0.7.0")
	clone := repository{t, t.TempDir()}
	clone.git("clone", "-q", public.dir, ".")
	clone.commit("foreign.txt", "changed on the website", "foreign change")
	clone.git("push", "-q", "origin", "HEAD:main")
	private.commit("main.go", "package main // 2", "second version")
	private.release("v0.8.0")
	succeeded, output := private.publish(public.dir, "v0.8.0")
	expectRefused(t, "before the reset", succeeded, output, " in the public repository is no release")

	public.git("update-ref", "refs/heads/main", "v0.7.0")
	private.mustPublish(public.dir, "v0.8.0")
	if got, want := public.git("log", "--format=%s", "main"), "Release 0.8.0\nRelease 0.7.0"; got != want {
		t.Errorf("public commits:\n%s\nwant:\n%s", got, want)
	}
}

// TestPublishSourceHistoryByHand checks a public repository filled by hand from the private one: the run for the
// same tag must not call that fine, although the files are the same.
func TestPublishSourceHistoryByHand(t *testing.T) {
	private, public := newRepository(t), newPublicRepository(t)
	private.release("v0.7.0")
	private.git("push", "-q", public.dir, "main", "v0.7.0")
	succeeded, output := private.publish(public.dir, "v0.7.0")
	expectRefused(t, "history by hand", succeeded, output, " in the public repository is no release")
}

// TestPublishSourceRace changes the public repository while the script is building its commit: nothing is
// overwritten, and a tag that somebody else set does not count as published.
func TestPublishSourceRace(t *testing.T) {
	for _, foreignRefs := range [][]string{{"refs/heads/main"}, {"refs/heads/main", "refs/tags/v0.8.0"}, {"refs/tags/v0.8.0"}} {
		private, public := newRepository(t), newPublicRepository(t)
		private.release("v0.7.0")
		private.mustPublish(public.dir, "v0.7.0")
		private.commit("main.go", "package main // 2", "second version")
		private.release("v0.8.0")
		clone := repository{t, t.TempDir()}
		clone.git("clone", "-q", public.dir, ".")
		clone.commit("foreign.txt", "changed in between", "foreign change")
		wants := map[string]string{"refs/heads/main": clone.git("rev-parse", "HEAD~1")}
		push := `[[ $1 != commit-tree ]] || "$real_git" -C '` + clone.dir + `' push -q origin`
		for _, ref := range foreignRefs {
			push += " HEAD:" + ref
			wants[ref] = clone.git("rev-parse", "HEAD")
		}

		succeeded, output := private.publish(public.dir, "v0.8.0", wrapGit(t, push))
		expectRefused(t, strings.Join(foreignRefs, " and "), succeeded, output, "push failed, v0.8.0 is not public so far")
		for _, ref := range []string{"refs/heads/main", "refs/tags/v0.8.0"} {
			if got := public.git("for-each-ref", "--format=%(objectname)", ref); got != wants[ref] {
				t.Errorf("%v: %s = %q, want %q", foreignRefs, ref, got, wants[ref])
			}
		}
	}
}

// TestPublishSourceBrokenConnection lets the push fail after the other side accepted it: the script reports what
// is really public, and says so when it cannot find out.
func TestPublishSourceBrokenConnection(t *testing.T) {
	private := newRepository(t)
	private.release("v0.7.0")
	afterPush := `if [[ $1 == push ]]; then "$real_git" "$@"; touch pushed; exit 1; fi`

	public := newPublicRepository(t)
	succeeded, output := private.publish(public.dir, "v0.7.0", wrapGit(t, afterPush))
	if !succeeded || !strings.Contains(output, "published: v0.7.0") || public.git("tag") != "v0.7.0" {
		t.Errorf("accepted push: succeeded = %v, want the version reported as published:\n%s", succeeded, output)
	}

	if err := os.Remove(filepath.Join(private.dir, "pushed")); err != nil {
		t.Fatal(err)
	}
	other := newPublicRepository(t)
	succeeded, output = private.publish(other.dir, "v0.7.0", wrapGit(t, afterPush+"\n[[ $1 != ls-remote || ! -e pushed ]] || exit 128"))
	expectRefused(t, "no answer after the push", succeeded, output, "look there whether v0.7.0 exists, then repeat the run")
}

// TestPublishSourceCount gives the new commit a private parent, as a mistake in the script would: the count before
// the push is the last thing that keeps the history here.
func TestPublishSourceCount(t *testing.T) {
	private, public := newRepository(t), newPublicRepository(t)
	private.release("v0.7.0")
	path := wrapGit(t, `[[ $1 != commit-tree ]] || set -- commit-tree "$2" -p "v0.1.0^{commit}" "${@:3}"`)
	succeeded, output := private.publish(public.dir, "v0.7.0", path)
	expectRefused(t, "private parent", succeeded, output, "2 commits would be public, expected 1")
	if refs := public.git("for-each-ref"); refs != "" {
		t.Errorf("pushed all the same: %s", refs)
	}
}

// TestPublishSourceNoMain checks a target that is neither empty nor has a main.
func TestPublishSourceNoMain(t *testing.T) {
	private, public := newRepository(t), newPublicRepository(t)
	private.release("v0.7.0")
	private.git("push", "-q", public.dir, "HEAD:refs/heads/other")
	succeeded, output := private.publish(public.dir, "v0.7.0")
	expectRefused(t, "no main", succeeded, output, "the public repository is not empty but has no branch main")
}

// TestPublishSourceToken checks the login over https: the token arrives as a header, follows no redirect and
// appears in no output. A refused login does not count as an empty repository.
func TestPublishSourceToken(t *testing.T) {
	private := newRepository(t)
	private.release("v0.7.0")
	const token = "github-token-for-the-test"
	encoded := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + token))

	for _, testCase := range []struct {
		name   string
		answer http.HandlerFunc
	}{
		{"login refused", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }},
		{"redirect", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/elsewhere"+r.URL.Path+"?"+r.URL.RawQuery, http.StatusFound)
		}},
	} {
		var mutex sync.Mutex
		var paths, headers []string
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mutex.Lock()
			paths, headers = append(paths, r.URL.Path), append(headers, r.Header.Get("Authorization"))
			mutex.Unlock()
			testCase.answer(w, r)
		}))
		succeeded, output := private.publish(server.URL+"/respawn.git", "v0.7.0", "PUBLISH_TOKEN="+token, "GIT_SSL_NO_VERIFY=1")
		server.Close()
		expectRefused(t, testCase.name, succeeded, output, "public repository not reachable or login refused")
		if len(paths) == 0 || headers[0] != "Basic "+encoded {
			t.Errorf("%s: requests %v with headers %v, want the token in the first one", testCase.name, paths, headers)
		}
		if strings.Contains(strings.Join(paths, " "), "elsewhere") {
			t.Errorf("%s: the redirect was followed: %v", testCase.name, paths)
		}
		if strings.Contains(output, token) || strings.Contains(output, encoded) {
			t.Errorf("%s: the token is in the output:\n%s", testCase.name, output)
		}
	}
}

// TestPublishSourceOldGit checks that a Git ignoring the login data stops the run.
func TestPublishSourceOldGit(t *testing.T) {
	private := newRepository(t)
	private.release("v0.7.0")
	oldGit := t.TempDir()
	if err := os.WriteFile(filepath.Join(oldGit, "git"), []byte("#!/bin/sh\necho git version 2.30.2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	succeeded, output := private.publish("/nonexistent", "v0.7.0", "PATH="+oldGit+":"+os.Getenv("PATH"))
	expectRefused(t, "old git", succeeded, output, "git 2.30.2 is too old")
}

// TestCheckPrivateData checks what the search finds and what may pass.
func TestCheckPrivateData(t *testing.T) {
	cases := []struct {
		name, file, content string
		reason              string // empty = nothing found
	}{
		{"clean", "a.txt", "https://git.example.org, someone@users.noreply.github.com, homelab.example.org, root", ""},
		{"host in other letters", "a.txt", "GIT.HOMELAB-EXAMPLE.ORG", "private data: address of the own Gitea in a.txt"},
		{"another host of the domain", "docs/b.md", "nas.homelab-example.org", "private data: address of the own Gitea in docs/b.md"},
		{"mail address from the commits", "a.txt", "mail to other.person@mail-example.net", "private data: mail address from the commits in a.txt"},
		{"mail address of the committer", "a.txt", "mail to committer@mail-example.net", "private data: mail address from the commits in a.txt"},
		{"mail address from the tag", "a.txt", "mail to tagger@mail-example.net", "private data: mail address from the commits in a.txt"},
		{"in a picture", "a.png", "\x89PNG\r\n\x1a\n\x00\x00tEXt\x00git.homelab-example.org\x00\xff", "private data: address of the own Gitea in a.png"},
		{"in a file name", "Homelab-Example.org.conf", "x", "private data: address of the own Gitea in a file name: Homelab-Example.org.conf"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			private := newRepository(t)
			private.git("commit", "-q", "--allow-empty", "--author", "Other <Other.Person@mail-example.net>", "-m", "from another person")
			private.gitAs("committer@mail-example.net", "commit", "-q", "--allow-empty", "--author", "Public <"+publicAddress+">", "-m", "with a public address")
			private.gitAs("root", "commit", "-q", "--allow-empty", "-m", "from a computer without an address")
			private.commit(testCase.file, testCase.content, "add a file")
			private.gitAs("tagger@mail-example.net", "tag", "-a", "v0.7.0", "-m", "Release 0.7.0")
			// From a subfolder: the whole repository is searched all the same
			private.write("sub/folder/x", "")
			inSubfolder := repository{t, filepath.Join(private.dir, "sub", "folder")}
			succeeded, output := inSubfolder.runScript("check-private-data.sh", []string{"HEAD"}, "HOMELAB_REPOSITORY="+homelabHost)
			if testCase.reason == "" {
				if !succeeded {
					t.Errorf("want nothing found, got:\n%s", output)
				}
				return
			}
			expectRefused(t, testCase.name, succeeded, output, testCase.reason)
			if strings.Contains(output, privateAddress) || strings.Contains(strings.ToLower(output), "other.person") {
				t.Errorf("the output names the private address:\n%s", output)
			}
		})
	}
}

// TestCheckPrivateDataBrokenSearch checks that a search that fails does not count as "nothing found".
func TestCheckPrivateDataBrokenSearch(t *testing.T) {
	for command, reason := range map[string]string{"grep": "searching the files failed", "ls-tree": "searching the file names failed"} {
		succeeded, output := newRepository(t).runScript("check-private-data.sh", []string{"HEAD"}, "HOMELAB_REPOSITORY="+homelabHost,
			wrapGit(t, "[[ $1 != "+command+" ]] || exit 128"))
		expectRefused(t, command, succeeded, output, reason)
	}
}

// TestCheckPrivateDataVariable checks the variable: a value that would find nothing is refused.
func TestCheckPrivateDataVariable(t *testing.T) {
	private := newRepository(t)
	for value, reason := range map[string]string{
		"":                                "HOMELAB_REPOSITORY missing",
		"https://git.homelab-example.org": "must be only a host",
		"git.homelab-example.org/teeja":   "must be only a host",
		"gitea":                           "must be only a host",
		" ":                               "must be only a host",
	} {
		succeeded, output := private.runScript("check-private-data.sh", []string{"HEAD"}, "HOMELAB_REPOSITORY="+value)
		expectRefused(t, "value "+value, succeeded, output, reason)
	}
	private.commit("a.txt", "https://192.0.2.7:3000/x and example.org", "mention an address")
	for value, wantsHit := range map[string]bool{"192.0.2.7": true, "192.0.2.7:3000": true, "10.0.2.7": false, "Example.org": true, "homelab-other.org": false} {
		succeeded, output := private.runScript("check-private-data.sh", []string{"HEAD"}, "HOMELAB_REPOSITORY="+value)
		if succeeded == wantsHit || (wantsHit && !strings.Contains(output, "in a.txt")) {
			t.Errorf("value %s: succeeded = %v, want a hit = %v\n%s", value, succeeded, wantsHit, output)
		}
	}
}

// fakeContainerCLI writes a program that logs every call with its stdin; it fails for calls containing failsOn.
func fakeContainerCLI(t *testing.T, failsOn string) (program, logFile string) {
	t.Helper()
	dir := t.TempDir()
	program, logFile = filepath.Join(dir, "container"), filepath.Join(dir, "calls.log")
	script := "#!/usr/bin/env bash\ninput=\n[[ $1 != login ]] || input=\" <<< $(cat)\"\n" +
		"[[ $1 != build || $BUILDX_NO_DEFAULT_ATTESTATIONS == 1 ]] || input=' with an attestation'\necho \"$*$input\" >>'" + logFile + "'\n"
	if failsOn != "" {
		script += "[[ \"$*\" != *'" + failsOn + "'* ]]\n"
	}
	if err := os.WriteFile(program, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return program, logFile
}

// buildImage runs container-image.sh with the values of the workflow and returns the calls of the container program,
// builds shortened to their tags.
func (r repository) buildImage(ref, failsOn string, environment ...string) (succeeded bool, calls []string, output string) {
	r.t.Helper()
	program, logFile := fakeContainerCLI(r.t, failsOn)
	succeeded, output = r.runScript("container-image.sh", nil, append([]string{"GIT_REF=" + ref, "GIT_SHA=" + r.git("rev-parse", "HEAD"),
		"CONTAINER_CLI=" + program, "REGISTRY=" + homelabHost, "IMAGE_OWNER=Teeja", "PUSH=true", "REGISTRY_TOKEN=gitea-token",
		"DOCKERHUB_IMAGE=docker.io/someone/respawn", "DOCKERHUB_USERNAME=someone", "DOCKERHUB_TOKEN=hub-token"}, environment...)...)
	log, err := os.ReadFile(logFile)
	if err != nil && !os.IsNotExist(err) {
		r.t.Fatal(err)
	}
	for _, call := range strings.Split(strings.TrimSpace(string(log)), "\n") {
		if fields := strings.Fields(call); len(fields) > 0 && fields[0] == "build" {
			call = "build"
			for index, field := range fields {
				if field == "-t" {
					call += " " + fields[index+1]
				}
			}
			if strings.HasSuffix(strings.Join(fields, " "), " with an attestation") {
				call += " with an attestation"
			}
		}
		if call != "" {
			calls = append(calls, call)
		}
	}
	return succeeded, calls, output
}

// TestContainerImage checks which image goes to which registry: Docker Hub gets releases only, and every login ends
// with a logout, even after a failed push.
func TestContainerImage(t *testing.T) {
	const (
		own    = homelabHost + "/teeja/respawn"
		hub    = "docker.io/someone/respawn"
		logout = "logout " + homelabHost
	)
	ownLogin := "login " + homelabHost + " -u Teeja --password-stdin <<< gitea-token"
	hubLogin := "login docker.io -u someone --password-stdin <<< hub-token"
	hubLogout := []string{logout, "logout docker.io", "logout https://index.docker.io/v1/"}
	releaseBuild := "build " + own + ":0.7.0 " + own + ":latest " + hub + ":0.7.0 " + hub + ":latest"
	ownPushes := []string{ownLogin, "push " + own + ":0.7.0", "push " + own + ":latest"}
	cases := []struct {
		name, ref, failsOn string
		environment        []string
		succeeds           bool
		calls              []string
	}{
		{"develop", "refs/heads/develop", "", nil, true, []string{"build " + own + ":develop", ownLogin, "push " + own + ":develop", logout}},
		{"develop without login data for Docker Hub", "refs/heads/develop", "", []string{"DOCKERHUB_USERNAME=", "DOCKERHUB_TOKEN="}, true,
			[]string{"build " + own + ":develop", ownLogin, "push " + own + ":develop", logout}},
		{"release", "refs/tags/v0.7.0", "", nil, true,
			append(append(append([]string{releaseBuild}, ownPushes...), hubLogin, "push "+hub+":0.7.0", "push "+hub+":latest"), hubLogout...)},
		{"release, Docker Hub refuses the push", "refs/tags/v0.7.0", "push " + hub, nil, false,
			append(append(append([]string{releaseBuild}, ownPushes...), hubLogin, "push "+hub+":0.7.0"), hubLogout...)},
		{"release with IMAGE_TAG", "refs/tags/v0.7.0", "", []string{"IMAGE_TAG=test"}, true,
			[]string{"build " + own + ":test", ownLogin, "push " + own + ":test", logout}},
		{"release without Docker Hub", "refs/tags/v0.7.0", "", []string{"DOCKERHUB_IMAGE="}, true,
			append(append([]string{"build " + own + ":0.7.0 " + own + ":latest"}, ownPushes...), logout)},
		{"make image", "refs/heads/feature/x", "", []string{"IMAGE_TAG=dev", "IMAGE_NAME=localhost/respawn", "PUSH=false", "REGISTRY=", "DOCKERHUB_IMAGE="}, true,
			[]string{"build localhost/respawn:dev"}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			private := newRepository(t)
			private.release("v0.7.0")
			succeeded, calls, output := private.buildImage(testCase.ref, testCase.failsOn, testCase.environment...)
			if succeeded != testCase.succeeds || strings.Join(calls, "\n") != strings.Join(testCase.calls, "\n") {
				t.Errorf("succeeded = %v, calls:\n%s\nwant %v:\n%s\noutput:\n%s", succeeded, strings.Join(calls, "\n"),
					testCase.succeeds, strings.Join(testCase.calls, "\n"), output)
			}
			if strings.Contains(output, "gitea-token") || strings.Contains(output, "hub-token") {
				t.Errorf("a token is in the output:\n%s", output)
			}
		})
	}
}

// TestContainerImageLatest checks that :latest stays on the highest version when the run of an older tag is repeated. Only a tag that
// may be published counts as higher.
func TestContainerImageLatest(t *testing.T) {
	const own, hub = homelabHost + "/teeja/respawn", "docker.io/someone/respawn"
	private := newRepository(t)
	private.release("v0.9.0")
	private.release("v0.10.0")
	private.commit("main.go", "package main // develop", "unreleased")
	private.git("tag", "-a", "v0.11.0", "-m", "not on main")
	private.git("tag", "-a", "v1.0.0-rc1", "-m", "no version")

	for _, testCase := range []struct {
		name, tag   string
		environment []string
		build       string
	}{
		{"highest version", "v0.10.0", nil, own + ":0.10.0 " + own + ":latest " + hub + ":0.10.0 " + hub + ":latest"},
		{"older version", "v0.9.0", nil, own + ":0.9.0 " + hub + ":0.9.0"},
		{"older version without Docker Hub", "v0.9.0", []string{"DOCKERHUB_IMAGE="}, own + ":0.9.0"},
	} {
		succeeded, calls, output := private.buildImage("refs/tags/"+testCase.tag, "", testCase.environment...)
		if !succeeded || calls[0] != "build "+testCase.build {
			t.Errorf("%s: succeeded = %v, calls %q, want a build of %q\n%s", testCase.name, succeeded, calls, testCase.build, output)
		}
		if hasLatest := strings.Contains(strings.Join(calls, "\n"), "push "+own+":latest"); hasLatest != strings.Contains(testCase.build, ":latest") {
			t.Errorf("%s: pushed :latest = %v", testCase.name, hasLatest)
		}
		if strings.Contains(output, "error:") {
			t.Errorf("%s: the search for the highest version prints errors:\n%s", testCase.name, output)
		}
	}
}

// TestNewerReleaseFails checks that a failed search is an error. As an empty answer it would move :latest.
func TestNewerReleaseFails(t *testing.T) {
	noRepository := repository{t, t.TempDir()}
	succeeded, output := noRepository.runScript("newer-release.sh", []string{"v0.9.0"})
	expectRefused(t, "outside a repository", succeeded, output, "not a git repository")
	succeeded, output = newRepository(t).runScript("newer-release.sh", []string{"0.9.0"})
	expectRefused(t, "version without v", succeeded, output, "usage:")
	if succeeded, output := newRepository(t).runScript("newer-release.sh", []string{"v0.9.0"}); !succeeded || output != "" {
		t.Errorf("without any tag: succeeded = %v, output %q", succeeded, output)
	}
}

// TestCheckReleaseTag checks that a tag is refused when the example settings name another version: with them somebody would install
// that one, with all its known gaps.
func TestCheckReleaseTag(t *testing.T) {
	for _, testCase := range []struct{ name, settings, reason string }{
		{"right version", "# RESPAWN_VERSION=0.7.0\nRESPAWN_VERSION=0.8.0\nAPP_PORT=8080\n", ""},
		{"older version", "RESPAWN_VERSION=0.7.0\n", "installs RESPAWN_VERSION=0.7.0"},
		{"longer version", "RESPAWN_VERSION=0.8.01\n", "installs RESPAWN_VERSION=0.8.01"},
		{"latest", "RESPAWN_VERSION=latest\n", "installs RESPAWN_VERSION=latest"},
		{"empty", "RESPAWN_VERSION=\n", "installs RESPAWN_VERSION="},
		{"set twice", "RESPAWN_VERSION=0.8.0\nRESPAWN_VERSION=0.7.0\n", "must set RESPAWN_VERSION once"},
		{"only in a comment", "# RESPAWN_VERSION=0.8.0\n", "must set RESPAWN_VERSION once"},
		{"no file", "", "contains no deploy/.env.example"},
	} {
		private := newRepository(t)
		if testCase.settings != "" {
			private.commit("deploy/.env.example", testCase.settings, "settings")
		}
		private.git("tag", "-a", "v0.8.0", "-m", "Release 0.8.0")
		private.git("update-ref", "refs/remotes/origin/main", "HEAD")
		succeeded, output := private.runScript("check-release-tag.sh", []string{"refs/tags/v0.8.0"})
		if testCase.reason == "" {
			if !succeeded {
				t.Errorf("%s was refused:\n%s", testCase.name, output)
			}
			continue
		}
		expectRefused(t, testCase.name, succeeded, output, testCase.reason)
	}
}

// TestContainerImageRefuses checks that a missing value or private data stops the run before the build.
func TestContainerImageRefuses(t *testing.T) {
	for _, testCase := range []struct {
		name, ref, file, reason string
		environment             []string
	}{
		{"no registry", "refs/heads/develop", "", "REGISTRY missing", []string{"REGISTRY="}},
		{"no token for Gitea", "refs/heads/develop", "", "REGISTRY_TOKEN missing", []string{"REGISTRY_TOKEN="}},
		{"release without user name for Docker Hub", "refs/tags/v0.7.0", "", "DOCKERHUB_USERNAME missing", []string{"DOCKERHUB_USERNAME="}},
		{"release without token for Docker Hub", "refs/tags/v0.7.0", "", "DOCKERHUB_TOKEN missing", []string{"DOCKERHUB_TOKEN="}},
		{"another public registry", "refs/tags/v0.7.0", "", "DOCKERHUB_IMAGE must look like", []string{"DOCKERHUB_IMAGE=someone/respawn"}},
		{"private data on develop", "refs/heads/develop", homelabHost, "private data: address of the own Gitea in a.txt", nil},
		{"private data in a release", "refs/tags/v0.7.0", privateAddress, "private data: address of the own Gitea in a.txt", nil},
		{"main", "refs/heads/main", "", "no image is built for ref refs/heads/main", nil},
		{"release beside main", "refs/tags/v0.8.0", "", "tag v0.8.0 is not on main", nil},
		{"release before the license", "refs/tags/v0.1.0", "", "tag v0.1.0 contains no LICENSE", nil},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			private := newRepository(t)
			if testCase.file != "" {
				private.commit("a.txt", testCase.file, "mention")
			}
			private.release("v0.7.0")
			private.commit("main.go", "package main // develop", "unreleased")
			private.git("tag", "-a", "v0.8.0", "-m", "Release")
			succeeded, calls, output := private.buildImage(testCase.ref, "", testCase.environment...)
			expectRefused(t, testCase.name, succeeded, output, testCase.reason)
			if len(calls) > 0 {
				t.Errorf("the container program was called: %v", calls)
			}
		})
	}
}
