package main

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
)

var (
	// baseImage matches "FROM image AS stage", whatever stands behind the options. copiedImage matches "COPY --from=image" and
	// "RUN --mount=type=bind,from=image", buildProgram "# syntax=image", which BuildKit loads and runs. commentLine is any other comment.
	baseImage    = regexp.MustCompile(`(?im)^\s*FROM\s+(?:--\S+\s+)*(\S+)(?:\s+AS\s+(\S+))?`)
	copiedImage  = regexp.MustCompile(`\s--(?:from=|mount=(?:[^\s,]*,)*from=)([^\s,]+)`)
	buildProgram = regexp.MustCompile(`(?im)^\s*#\s*syntax\s*=\s*(\S+)`)
	commentLine  = regexp.MustCompile(`(?m)^\s*#.*$`)
	// pinnedImage matches an image with registry, tag and digest. The tag says what make pins renews and what a reader sees.
	pinnedImage = regexp.MustCompile(`^([a-z0-9.-]+\.[a-z]+)/([a-z0-9._/-]+):([\w.-]+)@(sha256:[0-9a-f]{64})$`)
	// actionUse matches "uses: action" with the comment behind it, also in quotes or in the middle of a line.
	actionUse = regexp.MustCompile(`(?m)^[^#\n]*\buses["']?:[ \t]*["']?([^\s"',}]+)["']?[ \t]*(?:#[ \t]*(\S+))?`)
	// pinnedAction matches an action with a full commit; a short one could also be the name of a branch.
	pinnedAction = regexp.MustCompile(`^([\w.-]+/[\w./-]+)@([0-9a-f]{40})$`)
	fullVersion  = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)
)

// imageReference is an image with a digest, taken apart.
type imageReference struct {
	Registry   string // e.g. docker.io
	Repository string // e.g. library/golang
	Tag        string
	Digest     string
}

// externalImages returns all images of a Dockerfile that are not one of its own stages, each once.
func externalImages(dockerfile string) []string {
	stages := map[string]bool{"scratch": true}
	var images []string
	addForeign := func(image string) {
		if !stages[strings.ToLower(image)] && !slices.Contains(images, image) {
			images = append(images, image)
		}
	}
	for _, match := range baseImage.FindAllStringSubmatch(dockerfile, -1) {
		addForeign(match[1])
		if match[2] != "" {
			stages[strings.ToLower(match[2])] = true
		}
	}
	for _, match := range copiedImage.FindAllStringSubmatch(commentLine.ReplaceAllString(dockerfile, ""), -1) {
		addForeign(match[1])
	}
	for _, match := range buildProgram.FindAllStringSubmatch(dockerfile, -1) {
		addForeign(match[1])
	}
	return images
}

// checkDockerfile returns a problem for every foreign image without a digest.
func checkDockerfile(dockerfile string) []string {
	images := externalImages(dockerfile)
	if len(images) == 0 {
		return []string{dockerfilePath + ": found no base image"}
	}
	var problems []string
	for _, image := range images {
		if !pinnedImage.MatchString(image) {
			problems = append(problems, fmt.Sprintf("%s: %s needs registry, tag and digest (registry/name:tag@sha256:…)", dockerfilePath, image))
		}
	}
	return problems
}

// checkWorkflows returns a problem for every action without a full commit, without its version as a comment, or with another
// commit than in the workflow before. The key of the map is the path of the file.
func checkWorkflows(workflows map[string]string) []string {
	paths := make([]string, 0, len(workflows))
	for path := range workflows {
		paths = append(paths, path)
	}
	sort.Strings(paths)

	var problems []string
	commits := map[string]string{}
	for _, path := range paths {
		uses := actionUse.FindAllStringSubmatch(workflows[path], -1)
		if len(uses) == 0 {
			problems = append(problems, path+": found no action")
		}
		for _, use := range uses {
			action, version := use[1], use[2]
			match := pinnedAction.FindStringSubmatch(action)
			switch {
			case match == nil:
				problems = append(problems, fmt.Sprintf("%s: %s needs a full commit instead of a tag or branch (name@<40 characters> # vX.Y.Z)", path, action))
			case !fullVersion.MatchString(version):
				problems = append(problems, fmt.Sprintf("%s: %s needs its version as a comment (# vX.Y.Z)", path, action))
			case commits[match[1]] != "" && commits[match[1]] != match[2]+" "+version:
				problems = append(problems, fmt.Sprintf("%s: %s has another commit or version than in another workflow", path, action))
			default:
				commits[match[1]] = match[2] + " " + version
			}
		}
	}
	return problems
}

// renewDigests replaces the digest of every foreign image with the one lookUp returns for its tag, and describes each image in a
// line. After an error nothing is replaced.
func renewDigests(dockerfile string, lookUp func(imageReference) (string, error)) (renewed string, changes []string, err error) {
	renewed = dockerfile
	for _, image := range externalImages(dockerfile) {
		match := pinnedImage.FindStringSubmatch(image)
		if match == nil {
			return "", nil, fmt.Errorf("%s: cannot renew %s, it needs registry, tag and digest first", dockerfilePath, image)
		}
		reference := imageReference{Registry: match[1], Repository: match[2], Tag: match[3], Digest: match[4]}
		digest, err := lookUp(reference)
		if err != nil {
			return "", nil, fmt.Errorf("%s: %w", image, err)
		}
		name := strings.TrimSuffix(image, "@"+reference.Digest)
		if digest == reference.Digest {
			changes = append(changes, name+": unchanged")
			continue
		}
		renewed = strings.ReplaceAll(renewed, image, name+"@"+digest)
		changes = append(changes, fmt.Sprintf("%s: %s → %s", name, reference.Digest, digest))
	}
	return renewed, changes, nil
}
