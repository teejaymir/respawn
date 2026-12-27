package main

import (
	"slices"
	"strings"
)

// header explains the file to somebody who finds it in the container image.
const header = `Third-party licenses of Respawn

Respawn itself is licensed under the GNU Affero General Public License, version 3 or later (see LICENSE).
The program also contains the components listed below, each under its own license. Components with the
same text share one entry.

The Discord logos are trademarks of Discord Inc. They are not licensed under the GNU Affero General Public License.

This file is generated, do not edit it: make licenses (scripts/check-licenses).
`

// separator stands before every entry.
var separator = strings.Repeat("=", 80)

// renderLicenses returns the content of the file: one entry per different text, with the components that use it.
// Entries and names are sorted, so that the same dependencies always give the same file.
func renderLicenses(components []component) string {
	namesByText := map[string][]string{}
	for _, component := range components {
		for _, text := range component.texts {
			content := normalizeText(text.content)
			namesByText[content] = append(namesByText[content], component.name+" ("+text.fileName+")")
		}
	}

	type entry struct {
		names []string
		text  string
	}
	entries := make([]entry, 0, len(namesByText))
	for text, names := range namesByText {
		slices.Sort(names)
		entries = append(entries, entry{names: names, text: text})
	}
	// The first name is enough for the order: a file of a component stands in exactly one entry
	slices.SortFunc(entries, func(first, second entry) int { return strings.Compare(first.names[0], second.names[0]) })

	var output strings.Builder
	output.WriteString(header)
	for _, entry := range entries {
		output.WriteString("\n" + separator + "\n")
		output.WriteString(strings.Join(entry.names, "\n"))
		output.WriteString("\n" + separator + "\n\n")
		output.WriteString(entry.text)
	}
	return output.String()
}

// normalizeText unifies what differs between copies of the same license without changing a word: line ends,
// spaces at the end of a line, empty lines around the text.
func normalizeText(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \t")
	}
	return strings.Trim(strings.Join(lines, "\n"), "\n") + "\n"
}
