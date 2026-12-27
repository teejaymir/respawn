// The list of exceptions: reading it, comparing it with the violations and writing it.
package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// violationKey identifies a violation in exceptions.txt. It has no line number, so that
// editing a file does not break the list; several places with the same key are one entry.
type violationKey struct {
	rule   string
	path   string
	symbol string
}

// exception is one entry of exceptions.txt.
type exception struct {
	violationKey
	maxLines int // upper limit, only for the length rules
	line     int // line in exceptions.txt
}

// key returns the key that an exception for this violation has.
func (found violation) key() violationKey {
	return violationKey{rule: found.rule, path: found.path, symbol: found.symbol}
}

// String returns the key as it is written in exceptions.txt.
func (key violationKey) String() string {
	return strings.TrimSpace(key.rule + " " + key.path + " " + key.symbol)
}

// parseExceptions reads exceptions.txt. Unreadable and repeated entries are returned as
// messages, the others stay usable.
func parseExceptions(content string) (exceptions []exception, problems []string) {
	firstLine := map[violationKey]int{}
	for index, line := range strings.Split(content, "\n") {
		entryText, _, _ := strings.Cut(line, "#")
		fields := strings.Fields(entryText)
		if len(fields) == 0 {
			continue
		}
		entry, err := parseException(fields)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s:%d: unreadable entry: %v", exceptionsPath, index+1, err))
			continue
		}
		entry.line = index + 1
		if previous, isRepeated := firstLine[entry.violationKey]; isRepeated {
			problems = append(problems, fmt.Sprintf("%s:%d: duplicate of line %d, remove it: %s",
				exceptionsPath, entry.line, previous, entry.violationKey))
			continue
		}
		firstLine[entry.violationKey] = entry.line
		exceptions = append(exceptions, entry)
	}
	return exceptions, problems
}

// parseException reads the fields of one entry: rule, path, symbol (not for file-length)
// and the upper limit (only for the length rules).
func parseException(fields []string) (exception, error) {
	rule := fields[0]
	hasLimit := slices.Contains(lengthRules, rule)
	if !hasLimit && !slices.Contains(layerRules, rule) {
		return exception{}, fmt.Errorf("unknown rule %q", rule)
	}
	format := "<rule> <path> <symbol>"
	switch rule {
	case ruleFileLength:
		format = "<rule> <path> <limit>"
	case ruleFunctionLength:
		format = "<rule> <path> <function> <limit>"
	}
	if len(fields) != len(strings.Fields(format)) {
		return exception{}, fmt.Errorf("%s needs the form %s", rule, format)
	}

	entry := exception{violationKey: violationKey{rule: rule, path: fields[1]}}
	if rule != ruleFileLength {
		entry.symbol = fields[2]
	}
	if hasLimit {
		maxLines, err := strconv.Atoi(fields[len(fields)-1])
		if err != nil || maxLines <= 0 {
			return exception{}, fmt.Errorf("%q is no number of lines", fields[len(fields)-1])
		}
		entry.maxLines = maxLines
	}
	return entry, nil
}

// compareWithExceptions returns a message for every violation that is not covered by an
// entry, for every entry that no violation needs any more and for every limit that is too
// high for the length there is now.
func compareWithExceptions(violations []violation, exceptions []exception) []string {
	entryByKey := map[violationKey]exception{}
	for _, entry := range exceptions {
		entryByKey[entry.violationKey] = entry
	}

	var problems []string
	for _, found := range violations {
		entry, isListed := entryByKey[found.key()]
		if isListed && found.lines <= entry.maxLines {
			continue
		}
		problems = append(problems, describeViolation(found, entry.maxLines))
	}
	longestByKey := findLongest(violations)
	for _, entry := range exceptions {
		if lines, isNeeded := longestByKey[entry.violationKey]; isNeeded {
			// One step of room stays allowed, so that not every removed line changes the list.
			step := limitStepOf(entry.rule)
			if newLimit := roundUp(lines, step); entry.maxLines-newLimit > step {
				problems = append(problems, fmt.Sprintf("%s:%d: limit %d is too high for %d lines, lower it to %d: %s",
					exceptionsPath, entry.line, entry.maxLines, lines, newLimit, entry.violationKey))
			}
			continue
		}
		reason := "the violation is gone"
		if normalLimit := normalLimitOf(entry.rule); normalLimit > 0 {
			reason = fmt.Sprintf("it is gone or within the limit of %d lines again", normalLimit)
		}
		problems = append(problems, fmt.Sprintf("%s:%d: unused entry (%s), remove it: %s",
			exceptionsPath, entry.line, reason, entry.violationKey))
	}
	return problems
}

// describeViolation returns the message for a violation. exceptionLimit is the upper limit
// of its entry in exceptions.txt, 0 without one.
func describeViolation(found violation, exceptionLimit int) string {
	place := fmt.Sprintf("%s:%d: %s: ", found.path, found.line, found.rule)
	if found.lines == 0 {
		return fmt.Sprintf("%s%s: %s", place, found.symbol, found.advice)
	}
	subject := "file"
	if found.symbol != "" {
		subject = found.symbol
	}
	if exceptionLimit > 0 {
		return fmt.Sprintf("%s%s has %d lines, its exception allows %d; %s", place, subject, found.lines, exceptionLimit, found.advice)
	}
	return fmt.Sprintf("%s%s has %d lines, the limit is %d; %s", place, subject, found.lines, normalLimitOf(found.rule), found.advice)
}

// normalLimitOf returns the limit of a length rule without an exception, 0 for the others.
func normalLimitOf(rule string) int {
	switch rule {
	case ruleFileLength:
		return maxFileLines
	case ruleFunctionLength:
		return maxFunctionLines
	}
	return 0
}

// limitStepOf returns the step of the limits of a length rule, 1 for the others.
func limitStepOf(rule string) int {
	switch rule {
	case ruleFileLength:
		return fileLimitStep
	case ruleFunctionLength:
		return functionLimitStep
	}
	return 1
}

// findLongest returns every key that has a violation, with the greatest length for it (0
// for the layer rules). Functions of the same name in one file, such as init, share a key.
func findLongest(violations []violation) map[violationKey]int {
	longestByKey := map[violationKey]int{}
	for _, found := range violations {
		longestByKey[found.key()] = max(longestByKey[found.key()], found.lines)
	}
	return longestByKey
}

// formatAsExceptions writes the violations as entries of exceptions.txt, grouped by rule
// and sorted by path within a rule.
func formatAsExceptions(violations []violation) string {
	longestByKey := findLongest(violations)
	var groups []string
	for _, rule := range slices.Concat(layerRules, lengthRules) {
		var entries []string
		for key, lines := range longestByKey {
			if key.rule != rule {
				continue
			}
			entry := key.String()
			if slices.Contains(lengthRules, rule) {
				entry += " " + strconv.Itoa(roundUp(lines, limitStepOf(rule)))
			}
			entries = append(entries, entry+"\n")
		}
		if len(entries) > 0 {
			slices.Sort(entries)
			groups = append(groups, strings.Join(entries, ""))
		}
	}
	return strings.Join(groups, "\n")
}

// roundUp rounds a length up to the next multiple of step.
func roundUp(lines, step int) int {
	return (lines + step - 1) / step * step
}
