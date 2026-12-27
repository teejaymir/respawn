// Command check-licenses writes and checks THIRD_PARTY_LICENSES.txt, the license texts of everything that is
// compiled into Respawn (part of make lint). MIT, BSD, ISC and Apache-2.0 demand that their text travels with
// every copy of the program, so the file is in the container image as well (Dockerfile, /licenses/).
//
// What the file contains is described at collectComponents. Without -write the program only compares: a new,
// updated or removed dependency makes it fail until make licenses has written the file again. It does not
// judge whether a license is compatible with the AGPL; whoever adds a dependency checks that (README.md).
//
// Exit code 1 if the file is out of date, 2 if the check could not run (e.g. a module without a license).
// Usage (from the project directory): go run ./scripts/check-licenses [-write]
package main

import (
	"flag"
	"fmt"
	"os"
)

// licensesPath is the file this program writes, relative to the project directory.
const licensesPath = "THIRD_PARTY_LICENSES.txt"

func main() {
	shouldWrite := flag.Bool("write", false, "write "+licensesPath+" instead of checking it")
	flag.Parse()

	components, err := collectComponents()
	if err != nil {
		fmt.Fprintln(os.Stderr, "check-licenses:", err)
		os.Exit(2)
	}
	wanted := renderLicenses(components)

	if *shouldWrite {
		if err := os.WriteFile(licensesPath, []byte(wanted), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "check-licenses:", err)
			os.Exit(2)
		}
		fmt.Printf("%s written, %d components\n", licensesPath, len(components))
		return
	}
	if err := compareWithFile(licensesPath, wanted); err != nil {
		fmt.Fprintln(os.Stderr, "check-licenses:", err)
		os.Exit(1)
	}
	fmt.Printf("%s is up to date, %d components\n", licensesPath, len(components))
}

// compareWithFile reports an error if the file is missing or does not have exactly the wanted content.
func compareWithFile(path, wanted string) error {
	current, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("%w (run: make licenses)", err)
	}
	if string(current) != wanted {
		return fmt.Errorf("%s is out of date (run: make licenses)", path)
	}
	return nil
}
