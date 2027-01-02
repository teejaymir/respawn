package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var (
	oldDigest = "sha256:" + strings.Repeat("a", 64)
	newDigest = "sha256:" + strings.Repeat("b", 64)
	commit    = strings.Repeat("1", 40)
)

// expectProblems checks that every problem contains the wanted text of its place, and that there are no others.
func expectProblems(t *testing.T, name string, problems, wanted []string) {
	t.Helper()
	if len(problems) != len(wanted) {
		t.Fatalf("%s: got %q, want %d problems", name, problems, len(wanted))
	}
	for index, problem := range problems {
		if !strings.Contains(problem, wanted[index]) {
			t.Errorf("%s: got %q, want %q in it", name, problem, wanted[index])
		}
	}
}

// TestCheckDockerfile checks which images need a digest: foreign ones in every spelling, own stages not.
func TestCheckDockerfile(t *testing.T) {
	const needsDigest = "needs registry, tag and digest"
	for name, testCase := range map[string]struct {
		dockerfile string
		wanted     []string
	}{
		"complete":                 {"FROM docker.io/library/golang:1.27-alpine@" + oldDigest + " AS base\nFROM base AS build\nFROM scratch\nCOPY --from=build /a /a", nil},
		"without digest":           {"FROM docker.io/library/golang:1.27-alpine AS base", []string{needsDigest}},
		"without tag":              {"FROM docker.io/library/golang@" + oldDigest, []string{needsDigest}},
		"without registry":         {"FROM golang:1.27@" + oldDigest, []string{needsDigest}},
		"short digest":             {"FROM docker.io/library/golang:1.27@sha256:aaaa", []string{needsDigest}},
		"variable":                 {"ARG V=1\nFROM docker.io/library/golang:${V}@" + oldDigest, []string{needsDigest}},
		"lower case, platform":     {"from --platform=linux/amd64 docker.io/library/golang:1.27 as base", []string{"docker.io/library/golang:1.27 needs"}},
		"text behind the stage":    {"FROM docker.io/library/golang:1.27 AS base # comment", []string{needsDigest}},
		"copied from an image":     {"FROM scratch\nCOPY --chown=1:1 --from=docker.io/library/busybox:1 /bin/sh /sh", []string{"busybox:1 needs"}},
		"copied, broken line":      {"FROM scratch\nCOPY \\\n  --from=docker.io/library/busybox:1 /bin/sh /sh", []string{"busybox:1 needs"}},
		"mounted from an image":    {"FROM scratch\nRUN --mount=type=cache,target=/c --mount=type=bind,from=docker.io/library/busybox:1,target=/b true", []string{"busybox:1 needs"}},
		"mounted from a stage":     {"FROM docker.io/a/b:1@" + oldDigest + " AS base\nFROM scratch\nRUN --mount=from=base,target=/b true", nil},
		"two copies in one text":   {"FROM scratch\nRUN --mount=from=docker.io/a/b:1 --mount=from=docker.io/c/d:1 true", []string{"a/b:1 needs", "c/d:1 needs"}},
		"program for the build":    {"# syntax=docker/dockerfile:1\nFROM docker.io/a/b:1@" + oldDigest, []string{"docker/dockerfile:1 needs"}},
		"in a comment":             {"FROM docker.io/library/golang:1.27@" + oldDigest + "\n# COPY --from=busybox a b\n# FROM busybox", nil},
		"no image at all":          {"RUN true", []string{"found no base image"}},
		"two images, one unpinned": {"FROM docker.io/a/b:1@" + oldDigest + "\nFROM gcr.io/c/d:nonroot", []string{"gcr.io/c/d:nonroot needs"}},
	} {
		expectProblems(t, name, checkDockerfile(testCase.dockerfile), testCase.wanted)
	}
}

// TestCheckWorkflows checks that an action needs a full commit, its version, and the same one everywhere.
func TestCheckWorkflows(t *testing.T) {
	pinned := "    steps:\n      - uses: actions/checkout@" + commit + " # v4.4.0\n"
	for name, testCase := range map[string]struct {
		workflow string
		wanted   []string
	}{
		"complete":             {pinned, nil},
		"tag":                  {"      - uses: actions/checkout@v4", []string{"needs a full commit"}},
		"short commit":         {"      - uses: actions/checkout@1111111 # v4.4.0", []string{"needs a full commit"}},
		"container":            {"      - uses: docker://alpine:3", []string{"needs a full commit"}},
		"no version":           {"      - uses: actions/checkout@" + commit, []string{"needs its version"}},
		"major version only":   {"      - uses: actions/checkout@" + commit + " # v4", []string{"needs its version"}},
		"other commit":         {"      - uses: actions/checkout@" + strings.Repeat("2", 40) + " # v4.4.0", []string{"another commit"}},
		"other version":        {"      - uses: actions/checkout@" + commit + " # v5.0.0", []string{"another commit or version"}},
		"quotes, in one line":  {"      - {name: x, uses: \"actions/checkout@v4\"}", []string{"needs a full commit"}},
		"second action":        {pinned + "      - name: x\n        uses: other/action@main", []string{"other/action@main needs"}},
		"no action":            {"on: push", []string{"found no action"}},
		"action in a comment":  {pinned + "      # - uses: other/action@main", nil},
		"another action, same": {"      - uses: other/action/path@" + strings.Repeat("2", 40) + " # v1.0.0", nil},
	} {
		expectProblems(t, name, checkWorkflows(map[string]string{"a.yaml": pinned, "b.yaml": testCase.workflow}), testCase.wanted)
	}
}

// TestProjectIsPinned checks the real files, so that go test already notices it.
func TestProjectIsPinned(t *testing.T) {
	t.Chdir("../..")
	problems, err := checkProject()
	if err != nil || len(problems) > 0 {
		t.Errorf("problems %q, error %v", problems, err)
	}
	t.Chdir(t.TempDir())
	if err := os.WriteFile(dockerfilePath, []byte("FROM scratch"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := checkProject(); err == nil {
		t.Error("a project without workflows passes the check")
	}
	if err := os.MkdirAll(".gitea/workflows", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(".gitea/workflows/other.yml", []byte("uses: other/action@main"), 0o644); err != nil {
		t.Fatal(err)
	}
	problems, err = checkProject()
	if err != nil || !strings.Contains(strings.Join(problems, "\n"), "other/action@main needs") {
		t.Errorf("a workflow ending in .yml is not checked: %q, %v", problems, err)
	}
}

// TestRenewDigests checks that only digests change, in every place, and nothing after an error.
func TestRenewDigests(t *testing.T) {
	dockerfile := "FROM docker.io/a/b:1@" + oldDigest + " AS x\nFROM gcr.io/c/d:2@" + oldDigest + "\nCOPY --from=docker.io/a/b:1@" + oldDigest + " /a /a\n"
	lookUp := func(image imageReference) (string, error) {
		if image.Registry == "docker.io" {
			return newDigest, nil
		}
		return image.Digest, nil
	}
	renewed, changes, err := renewDigests(dockerfile, lookUp)
	wanted := "FROM docker.io/a/b:1@" + newDigest + " AS x\nFROM gcr.io/c/d:2@" + oldDigest + "\nCOPY --from=docker.io/a/b:1@" + newDigest + " /a /a\n"
	if err != nil || renewed != wanted {
		t.Errorf("error %v, got:\n%s\nwant:\n%s", err, renewed, wanted)
	}
	if text := strings.Join(changes, "\n"); !strings.Contains(text, oldDigest+" → "+newDigest) || !strings.Contains(text, "gcr.io/c/d:2: unchanged") {
		t.Errorf("the changes are not described: %q", changes)
	}
	if _, _, err := renewDigests("FROM docker.io/a/b:1", lookUp); err == nil {
		t.Error("an image without a digest was renewed")
	}
	if _, _, err := renewDigests(dockerfile, func(imageReference) (string, error) { return "", errors.New("down") }); err == nil {
		t.Error("the error of the registry got lost")
	}
}

// TestRenewDockerfileKeepsFile checks that the file stays as it is when a registry does not answer.
func TestRenewDockerfileKeepsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), dockerfilePath)
	content := "FROM registry.invalid/a/b:1@" + oldDigest + "\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := renewDockerfile(path); err == nil {
		t.Error("no error without a registry")
	}
	if after, err := os.ReadFile(path); err != nil || string(after) != content {
		t.Errorf("the file changed to %q, error %v", after, err)
	}
}

// TestLookUpDigest checks the way through a registry that wants a token, and the answers that must not become a digest.
func TestLookUpDigest(t *testing.T) {
	const list = `{"manifests":[]}`
	sum := sha256.Sum256([]byte(list))
	for name, testCase := range map[string]struct {
		contentType, realmScheme, token string
		status                          int
		wantedError                     string
	}{
		"list of architectures": {indexTypes[0], "https", "abc", http.StatusOK, ""},
		"older spelling":        {indexTypes[1], "https", "abc", http.StatusOK, ""},
		"single architecture":   {"application/vnd.oci.image.manifest.v1+json", "https", "abc", http.StatusOK, "instead of the list"},
		"login page":            {"text/html", "https", "abc", http.StatusOK, "instead of the list"},
		"unknown tag":           {indexTypes[0], "https", "abc", http.StatusNotFound, "404"},
		"no token":              {indexTypes[0], "https", "", http.StatusOK, "got no token"},
		"token without https":   {indexTypes[0], "http", "abc", http.StatusOK, "no https address"},
	} {
		t.Run(name, func(t *testing.T) {
			var server *httptest.Server
			server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/token" && r.URL.Query().Get("scope") == "repository:library/golang:pull" && r.URL.Query().Get("service") == "test":
					_, _ = w.Write([]byte(`{"token":"` + testCase.token + `"}`))
				case r.URL.Path != "/v2/library/golang/manifests/1.27":
					http.Error(w, "unexpected "+r.URL.String(), http.StatusTeapot)
				case r.Header.Get("Authorization") != "Bearer abc":
					realm := testCase.realmScheme + strings.TrimPrefix(server.URL, "https") + "/token"
					w.Header().Set("WWW-Authenticate", `Bearer realm="`+realm+`",service="test",scope="repository:library/golang:pull"`)
					w.WriteHeader(http.StatusUnauthorized)
				default:
					w.Header().Set("Content-Type", testCase.contentType)
					w.WriteHeader(testCase.status)
					_, _ = w.Write([]byte(list))
				}
			}))
			defer server.Close()
			image := imageReference{Registry: strings.TrimPrefix(server.URL, "https://"), Repository: "library/golang", Tag: "1.27"}
			digest, err := lookUpDigest(context.Background(), server.Client(), image)
			if testCase.wantedError != "" {
				if err == nil || !strings.Contains(err.Error(), testCase.wantedError) {
					t.Errorf("digest %q, error %v, want an error with %q", digest, err, testCase.wantedError)
				}
				return
			}
			if wanted := "sha256:" + hex.EncodeToString(sum[:]); err != nil || digest != wanted {
				t.Errorf("digest %q, error %v, want %q", digest, err, wanted)
			}
		})
	}
}

// TestClientStaysOnHTTPS checks that a redirect cannot lead to an unprotected address.
func TestClientStaysOnHTTPS(t *testing.T) {
	client := newRegistryClient()
	for address, isAllowed := range map[string]bool{"https://example.org/": true, "http://example.org/": false} {
		request := httptest.NewRequest(http.MethodGet, address, nil)
		if err := client.CheckRedirect(request, nil); (err == nil) != isAllowed {
			t.Errorf("redirect to %s: error %v, want allowed = %v", address, err, isAllowed)
		}
	}
}
