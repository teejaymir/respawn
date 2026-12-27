package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// component is something that is compiled into Respawn and has its own license.
type component struct {
	name  string // e.g. "github.com/jackc/pgx/v5 v5.13.0"
	texts []licenseText
}

// licenseText is one license file of a component.
type licenseText struct {
	fileName string // relative to the component, with slashes, e.g. "json/LICENSE"
	content  string
}

// embeddedComponents are the ones that are no Go module: files below web/static, which go:embed puts into the
// program. A new library there gets an entry here, with its license text next to it.
var embeddedComponents = []struct{ name, licensePath string }{
	{name: "Archivo", licensePath: "web/static/fonts/Archivo-OFL.txt"},
	{name: "htmx", licensePath: "web/static/js/htmx-license.txt"},
}

// collectComponents returns everything compiled into the program: the linked Go modules, the Go standard
// library and embeddedComponents. The Go standard library stands there without its version, because the
// container and the computer of a developer may use different ones with the same license.
func collectComponents() ([]component, error) {
	packages, err := listPackages()
	if err != nil {
		return nil, err
	}
	components, err := collectModules(packages)
	if err != nil {
		return nil, err
	}

	goRoot, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		return nil, fmt.Errorf("go env GOROOT: %w", err)
	}
	goLicense, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(goRoot)), "LICENSE"))
	if err != nil {
		return nil, err
	}
	components = append(components, component{name: "Go (standard library)", texts: []licenseText{{"LICENSE", string(goLicense)}}})

	for _, embedded := range embeddedComponents {
		content, err := os.ReadFile(embedded.licensePath)
		if err != nil {
			return nil, err
		}
		components = append(components, component{name: embedded.name, texts: []licenseText{{filepath.Base(embedded.licensePath), string(content)}}})
	}
	return components, nil
}

// goPackage is the part of an entry of go list -json this program needs.
type goPackage struct {
	Dir    string
	Module *goModule // nil for the standard library
}

// goModule is the module of a package.
type goModule struct {
	Path    string
	Version string
	Dir     string
	Main    bool // Respawn itself
}

// listPackages returns the packages linked into the server, for the system of the container image: another
// system could need other modules. Only linked packages count, go.mod also names modules used by tests.
func listPackages() ([]goPackage, error) {
	command := exec.Command("go", "list", "-deps", "-json=Dir,Module", "./cmd/server")
	command.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux")
	command.Stderr = os.Stderr
	output, err := command.Output()
	if err != nil {
		return nil, fmt.Errorf("go list: %w", err)
	}
	var packages []goPackage
	decoder := json.NewDecoder(strings.NewReader(string(output)))
	for {
		var linkedPackage goPackage
		err := decoder.Decode(&linkedPackage)
		if errors.Is(err, io.EOF) {
			return packages, nil
		}
		if err != nil {
			return nil, fmt.Errorf("go list: %w", err)
		}
		packages = append(packages, linkedPackage)
	}
}

// collectModules returns the modules of the packages with their license files, sorted by name. A module without
// any license file is an error: nobody may pass it on.
func collectModules(packages []goPackage) ([]component, error) {
	modules := map[string]*component{}
	for _, linkedPackage := range packages {
		module := linkedPackage.Module
		if module == nil || module.Main {
			continue
		}
		name := module.Path + " " + module.Version
		if modules[name] == nil {
			modules[name] = &component{name: name}
		}
		texts, err := readLicenseTexts(module.Dir, linkedPackage.Dir)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		for _, text := range texts {
			if !slices.Contains(modules[name].texts, text) {
				modules[name].texts = append(modules[name].texts, text)
			}
		}
	}

	components := make([]component, 0, len(modules))
	for _, module := range modules {
		if len(module.texts) == 0 {
			return nil, fmt.Errorf("%s has no license file", module.name)
		}
		components = append(components, *module)
	}
	slices.SortFunc(components, func(first, second component) int { return strings.Compare(first.name, second.name) })
	return components, nil
}

// licenseFilePattern matches the usual names of license files, with and without an extension.
var licenseFilePattern = regexp.MustCompile(`(?i)^(LICEN[SC]E|COPYING|NOTICE)([.-].+)?$`)

// readLicenseTexts returns the license files in the directory of a package and in all directories above it up
// to the root of its module. Some modules contain code of others, whose license lies next to that code
// (go-jose/json).
func readLicenseTexts(moduleDir, packageDir string) ([]licenseText, error) {
	relativeDir, err := filepath.Rel(moduleDir, packageDir)
	if err != nil {
		return nil, err
	}
	if !filepath.IsLocal(relativeDir) {
		return nil, fmt.Errorf("package directory %s is outside the module", packageDir)
	}
	var texts []licenseText
	for {
		entries, err := os.ReadDir(filepath.Join(moduleDir, relativeDir))
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			// Some modules have a folder of that name, or a Go file license.go
			if entry.IsDir() || !licenseFilePattern.MatchString(entry.Name()) || strings.HasSuffix(entry.Name(), ".go") {
				continue
			}
			fileName := filepath.Join(relativeDir, entry.Name())
			content, err := os.ReadFile(filepath.Join(moduleDir, fileName))
			if err != nil {
				return nil, err
			}
			texts = append(texts, licenseText{fileName: filepath.ToSlash(fileName), content: string(content)})
		}
		if relativeDir == "." {
			return texts, nil
		}
		relativeDir = filepath.Dir(relativeDir)
	}
}
