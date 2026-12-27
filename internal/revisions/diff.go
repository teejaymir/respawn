// Line-by-line text comparison (like "diff"): which lines were added,
// which were removed, which stayed the same.

package revisions

import "strings"

// ChangeKind is the kind of a line in the comparison; the value also serves as
// CSS modifier (.diff__line--added etc.).
type ChangeKind string

const (
	Unchanged ChangeKind = "unchanged"
	Added     ChangeKind = "added"
	Removed   ChangeKind = "removed"
)

// Line is a line in the comparison.
type Line struct {
	Kind ChangeKind
	Text string
}

// maxComparisonCells limits the effort (old lines × new lines). Above that
// the old text is shown as removed and the new one as added – with
// normal texts (a few hundred lines) this does not occur.
const maxComparisonCells = 4_000_000

// diffLines compares two texts line by line via the longest common
// subsequence. Common start and common end are split off beforehand, so that
// small changes in long texts stay fast.
func diffLines(oldText, newText string) []Line {
	oldLines, newLines := splitLines(oldText), splitLines(newText)

	// Split off the common start and the common end
	commonPrefix := 0
	for commonPrefix < len(oldLines) && commonPrefix < len(newLines) && oldLines[commonPrefix] == newLines[commonPrefix] {
		commonPrefix++
	}
	commonSuffix := 0
	for commonSuffix < len(oldLines)-commonPrefix && commonSuffix < len(newLines)-commonPrefix &&
		oldLines[len(oldLines)-1-commonSuffix] == newLines[len(newLines)-1-commonSuffix] {
		commonSuffix++
	}

	var result []Line
	for _, text := range oldLines[:commonPrefix] {
		result = append(result, Line{Unchanged, text})
	}
	result = append(result, diffMiddle(
		oldLines[commonPrefix:len(oldLines)-commonSuffix],
		newLines[commonPrefix:len(newLines)-commonSuffix])...)
	for _, text := range oldLines[len(oldLines)-commonSuffix:] {
		result = append(result, Line{Unchanged, text})
	}
	return result
}

// diffMiddle compares the middle parts via the longest common subsequence
// (dynamic programming).
func diffMiddle(oldLines, newLines []string) []Line {
	oldCount, newCount := len(oldLines), len(newLines)
	if oldCount*newCount > maxComparisonCells {
		result := make([]Line, 0, oldCount+newCount)
		for _, text := range oldLines {
			result = append(result, Line{Removed, text})
		}
		for _, text := range newLines {
			result = append(result, Line{Added, text})
		}
		return result
	}
	// commonLength[i][j] = length of the common subsequence of oldLines[i:] and newLines[j:]
	commonLength := make([][]int32, oldCount+1)
	for i := range commonLength {
		commonLength[i] = make([]int32, newCount+1)
	}
	for i := oldCount - 1; i >= 0; i-- {
		for j := newCount - 1; j >= 0; j-- {
			if oldLines[i] == newLines[j] {
				commonLength[i][j] = commonLength[i+1][j+1] + 1
			} else {
				commonLength[i][j] = max(commonLength[i+1][j], commonLength[i][j+1])
			}
		}
	}
	var result []Line
	i, j := 0, 0
	for i < oldCount && j < newCount {
		switch {
		case oldLines[i] == newLines[j]:
			result = append(result, Line{Unchanged, oldLines[i]})
			i++
			j++
		case commonLength[i+1][j] >= commonLength[i][j+1]:
			result = append(result, Line{Removed, oldLines[i]})
			i++
		default:
			result = append(result, Line{Added, newLines[j]})
			j++
		}
	}
	for ; i < oldCount; i++ {
		result = append(result, Line{Removed, oldLines[i]})
	}
	for ; j < newCount; j++ {
		result = append(result, Line{Added, newLines[j]})
	}
	return result
}

// splitLines splits a text into lines; an empty text has no lines.
func splitLines(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// Block is a section of the comparison view: lines or a
// collapsed run of unchanged lines.
type Block struct {
	Lines       []Line
	HiddenCount int // > 0: this many unchanged lines are hidden
}

// contextLines: this many unchanged lines remain visible around each change.
const contextLines = 3

// collapseUnchanged groups a comparison for display: long
// unchanged runs are collapsed except for contextLines lines before and after
// changes.
func collapseUnchanged(lines []Line) []Block {
	var blocks []Block
	var visibleLines []Line
	closeVisibleBlock := func() {
		if len(visibleLines) > 0 {
			blocks = append(blocks, Block{Lines: visibleLines})
			visibleLines = nil
		}
	}
	for start := 0; start < len(lines); {
		if lines[start].Kind != Unchanged {
			visibleLines = append(visibleLines, lines[start])
			start++
			continue
		}
		// Run of unchanged lines [start, end)
		end := start
		for end < len(lines) && lines[end].Kind == Unchanged {
			end++
		}
		keepAtStart := contextLines // after a change
		if start == 0 {
			keepAtStart = 0
		}
		keepAtEnd := contextLines // before a change
		if end == len(lines) {
			keepAtEnd = 0
		}
		if end-start <= keepAtStart+keepAtEnd+1 {
			visibleLines = append(visibleLines, lines[start:end]...)
		} else {
			visibleLines = append(visibleLines, lines[start:start+keepAtStart]...)
			closeVisibleBlock()
			blocks = append(blocks, Block{HiddenCount: end - start - keepAtStart - keepAtEnd})
			visibleLines = append(visibleLines, lines[end-keepAtEnd:end]...)
		}
		start = end
	}
	closeVisibleBlock()
	return blocks
}
