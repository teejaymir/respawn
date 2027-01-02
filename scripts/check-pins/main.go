// Command check-pins checks that everything a release is built with has a checksum (part of make lint): the base images in
// the Dockerfile by digest, the actions in the workflows by commit. A tag can be moved, by its owner or by somebody who took over
// the account, and the next build would run whatever is behind it then.
//
// Without -write the program needs no network. With -write (make pins) it asks the registries which image each tag stands for now
// and writes the digests into the Dockerfile. That belongs to every release: a digest that is never renewed misses security
// updates. Actions are not touched, a new version of them is looked at first (docs/entwicklung/container-image.md).
//
// It finds the usual spellings, and nothing else is used here: "uses:" with its value in the same line and one per line. It does not
// look at files loaded with ADD, nor at "container:" and "image:" in a workflow.
//
// Exit code 1 if something has no checksum, 2 if the check could not run (e.g. a registry does not answer).
// Usage (from the project directory): go run ./scripts/check-pins [-write]
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const (
	dockerfilePath  = "Dockerfile"
	workflowPattern = ".gitea/workflows/*.y*ml" // .yaml and .yml
	// lookupTimeout is the time all registries together have to answer.
	lookupTimeout = time.Minute
)

func main() {
	shouldWrite := flag.Bool("write", false, "write the current digests of the base images into the "+dockerfilePath)
	flag.Parse()

	if *shouldWrite {
		if err := renewDockerfile(dockerfilePath); err != nil {
			fmt.Fprintln(os.Stderr, "check-pins:", err)
			os.Exit(2)
		}
	}
	problems, err := checkProject()
	if err != nil {
		fmt.Fprintln(os.Stderr, "check-pins:", err)
		os.Exit(2)
	}
	if len(problems) > 0 {
		for _, problem := range problems {
			fmt.Fprintln(os.Stderr, problem)
		}
		os.Exit(1)
	}
	fmt.Println("all base images and actions have a checksum")
}

// checkProject checks the Dockerfile and all workflows and returns the problems. Finding no workflow is an error: then the
// folder was renamed and the check would say nothing for ever.
func checkProject() ([]string, error) {
	dockerfile, err := os.ReadFile(dockerfilePath)
	if err != nil {
		return nil, err
	}
	paths, err := filepath.Glob(workflowPattern)
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("found no workflow in %s", workflowPattern)
	}
	workflows := map[string]string{}
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		workflows[path] = string(content)
	}
	return append(checkDockerfile(string(dockerfile)), checkWorkflows(workflows)...), nil
}

// renewDockerfile writes the current digest of every base image into the file and prints what changed. If one registry does not
// answer, the file stays as it is.
func renewDockerfile(path string) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), lookupTimeout)
	defer cancel()
	renewed, changes, err := renewDigests(string(content), func(image imageReference) (string, error) {
		return lookUpDigest(ctx, newRegistryClient(), image)
	})
	if err != nil {
		return err
	}
	for _, change := range changes {
		fmt.Println(change)
	}
	return os.WriteFile(path, []byte(renewed), 0o644)
}
