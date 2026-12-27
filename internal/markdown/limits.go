// Limits of a Markdown text. goldmark has none: a short text can become a huge syntax tree or
// keep the parser busy for minutes. Every text is therefore measured before it is parsed, in one
// pass and without storing anything. The measurement does not understand Markdown, it only counts
// what is known to become expensive (found by reading goldmark and by measuring). Where it cannot
// tell, it counts too much. After an update of goldmark the measurements have to be repeated.

package markdown

import (
	"bytes"
	"errors"
	"unicode/utf8"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// ErrTooComplex reports that a text exceeds one of the limits below. Render and the other
// functions of this package then treat it as plain text.
var ErrTooComplex = errors.New("markdown text is too long or too complex")

// The limits of one text. Right at a limit, rendering takes at most a few tenths of a second;
// usual texts stay far below (TestRealisticTextsStayFarBelowTheLimits).
const (
	// maxCharacters is the length the forms accept as well (common.text_too_long). It bounds
	// everything that grows evenly with the text, such as the number of nodes.
	maxCharacters = 100_000

	// maxTableCells limits the cells of all tables: goldmark fills every short row up to the
	// number of columns, so cells grow with the square of the text.
	maxTableCells = 20_000

	// maxMarkersPerLine limits the list and quote markers in front of a line: each one opens a
	// block, and goldmark reads the rest of the line again for each.
	maxMarkersPerLine = 100

	// maxOpenBlockLines limits deepest nesting × lines: goldmark keeps a record for every line
	// and every block that is open in it, also for blank lines.
	maxOpenBlockLines = 250_000

	// maxEscapedPipes limits "\|": goldmark compares every code span in table cells with all of them.
	maxEscapedPipes = 1_000

	// maxSearchSteps limits the estimated steps (see the weights below) goldmark spends on
	// searching counterparts, link targets, lines and addresses. One step takes about a nanosecond,
	// with many open brackets in front of it a few more.
	maxSearchSteps = 250_000_000

	// maxLinkTargetBytes limits the targets and titles of all links and images together. One
	// link definition can be used any number of times, and every use writes it out again – a foreign
	// image without alternative text in a mail even twice, as target and as text of its link.
	maxLinkTargetBytes = 500_000
)

// Weights that turn counts into comparable search steps, from measurements with goldmark 1.8.7.
const (
	// delimiterPairWeight: every run of * _ ~ may be compared with all others of its paragraph.
	delimiterPairWeight = 2
	// linkTargetWeight: a target "](…" is read up to the end of its line.
	linkTargetWeight = 4
	// lineSearchWeight: the title and the label of a link may span all lines of a paragraph, and
	// for each of these lines goldmark looks through the paragraph again (blockReader.Value). One
	// bracket is enough for that, so the lines of every paragraph count.
	lineSearchWeight = 3
	// backtickWeight: a run of backticks without a counterpart of the same length is searched to
	// the end of the paragraph and creates a node per line. Of each length only the last run can
	// fail, so the longest run limits how often that happens. Runs behind a backslash are the
	// exception: they open one backtick shorter than they close, so each of them can fail.
	backtickWeight = 200
	// indentationWeight: every open block may read the indentation of every line again.
	indentationWeight = 3
	// addressWeight: at every "www." the pattern for addresses reads a host name of up to 256
	// bytes (extension/linkify.go), also inside the host name of the one before.
	addressWeight = 20_000
)

// tabColumns is the largest width of a tab.
const tabColumns = 4

// CheckLimits returns ErrTooComplex if source is too long or too complex to be rendered as
// Markdown. Every Validate of a Markdown field calls it, so that nobody saves a text that
// would later appear as plain text.
func CheckLimits(source string) error {
	sourceBytes := []byte(source)
	if !bytes.Contains(sourceBytes, []byte("]:")) {
		return checkBeforeParsing(sourceBytes)
	}
	// Only a text with link definitions has to be parsed to know how often they are used
	_, err := parse(sourceBytes)
	return err
}

// parse is the only way to the parser in this package: it checks the limits and returns the
// syntax tree of source.
func parse(source []byte) (ast.Node, error) {
	if err := checkBeforeParsing(source); err != nil {
		return nil, err
	}
	document := converter.Parser().Parse(text.NewReader(source))
	if linkTargetBytes(document) > maxLinkTargetBytes {
		return nil, ErrTooComplex
	}
	return document, nil
}

// checkBeforeParsing checks every limit that can be read from the text itself.
func checkBeforeParsing(source []byte) error {
	// The first comparison spares a very long text from being counted
	if len(source) > maxCharacters*utf8.UTFMax || utf8.RuneCount(source) > maxCharacters {
		return ErrTooComplex
	}
	if measured := measure(source); measured.exceedsLimits() {
		return ErrTooComplex
	}
	return nil
}

// linkTargetBytes adds up the targets and titles of all links and images. In the syntax tree
// they share the memory of their definition; only the output repeats them.
func linkTargetBytes(document ast.Node) int {
	total := 0
	_ = ast.Walk(document, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch typedNode := node.(type) {
		case *ast.Link:
			total += len(typedNode.Destination) + len(typedNode.Title)
		case *ast.Image:
			total += len(typedNode.Destination) + len(typedNode.Title)
		}
		return ast.WalkContinue, nil
	})
	return total
}

// ---------- Measuring ----------

// measurement is what one pass over a text has counted.
type measurement struct {
	lines         int
	tableCells    int
	escapedPipes  int
	searchSteps   int
	mostMarkers   int // most list and quote markers in front of one line
	deepestLevel  int // deepest possible nesting
	indentColumns int // columns of indentation, all lines together
	paragraph     paragraphMeasurement
}

// paragraphMeasurement counts within the lines between two blank lines. A paragraph of goldmark
// never reaches beyond them, but there may be several in between.
type paragraphMeasurement struct {
	lines           int
	bytes           int
	columns         int // most columns of a line that may be the delimiter row of a table
	delimiterRuns   int // runs of * or _, and every single ~
	closingBrackets int
	longestBacktick int // longest run of backticks
	cutBacktickRuns int // runs of two or more backticks behind a backslash
}

// measure counts everything that has a limit.
func measure(source []byte) measurement {
	var measured measurement
	for len(source) > 0 {
		// Only "\n" ends a line, as in goldmark; a lone "\r" does not
		lineLength := bytes.IndexByte(source, '\n') + 1
		if lineLength == 0 {
			lineLength = len(source)
		}
		measured.addLine(source[:lineLength])
		source = source[lineLength:]
	}
	measured.endParagraph()
	return measured
}

// exceedsLimits reports whether one of the limits is exceeded.
func (measured *measurement) exceedsLimits() bool {
	searchSteps := measured.searchSteps + indentationWeight*measured.deepestLevel*measured.indentColumns
	return measured.tableCells > maxTableCells ||
		measured.escapedPipes > maxEscapedPipes ||
		measured.mostMarkers > maxMarkersPerLine ||
		measured.deepestLevel*measured.lines > maxOpenBlockLines ||
		searchSteps > maxSearchSteps
}

// addLine counts one line including its line break.
func (measured *measurement) addLine(line []byte) {
	measured.lines++
	// The same function as in goldmark: a non-breaking space, for example, is not blank
	if util.IsBlank(line) {
		measured.endParagraph()
		return
	}
	measured.addNesting(line)
	measured.addCharacters(line)
	measured.paragraph.lines++
	measured.paragraph.bytes += len(line)
	measured.paragraph.columns = max(measured.paragraph.columns, delimiterRowColumns(line))
}

// endParagraph adds up what depends on the size of the whole paragraph and starts a new one.
func (measured *measurement) endParagraph() {
	paragraph := measured.paragraph
	measured.tableCells += paragraph.columns * paragraph.lines
	measured.searchSteps += paragraph.closingBrackets*paragraph.bytes +
		delimiterPairWeight*paragraph.delimiterRuns*paragraph.delimiterRuns +
		backtickWeight*(paragraph.longestBacktick+paragraph.cutBacktickRuns)*paragraph.bytes +
		lineSearchWeight*paragraph.lines*paragraph.lines
	measured.paragraph = paragraphMeasurement{}
}

// addCharacters counts the special characters of a line. Escaped ones count as well.
func (measured *measurement) addCharacters(line []byte) {
	paragraph := &measured.paragraph
	linkTargets, backtickRun := 0, 0
	previous := byte(0)
	for i, character := range line {
		if character == '`' {
			backtickRun++
			paragraph.longestBacktick = max(paragraph.longestBacktick, backtickRun)
			if backtickRun == 2 && i >= 2 && line[i-2] == '\\' {
				paragraph.cutBacktickRuns++
			}
		} else {
			backtickRun = 0
		}
		switch character {
		case '*', '_':
			if previous != character {
				paragraph.delimiterRuns++
			}
		case '~':
			// goldmark skips long runs of ~ character by character
			paragraph.delimiterRuns++
		case ']':
			paragraph.closingBrackets++
		case '(':
			if previous == ']' {
				linkTargets++
			}
		case '|':
			if previous == '\\' {
				measured.escapedPipes++
			}
		case 'w':
			if bytes.HasPrefix(line[i:], []byte("www.")) {
				measured.searchSteps += addressWeight
			}
		}
		previous = character
	}
	measured.searchSteps += linkTargetWeight * linkTargets * len(line)
}

// addNesting counts how deep a line may be nested: by the markers in front of it and by its
// indentation, because an indented line continues the blocks of earlier lines. A nested block
// needs a marker of its own or two columns of indentation.
func (measured *measurement) addNesting(line []byte) {
	markers, columns := 0, 0
	for position := 0; position < len(line); {
		switch line[position] {
		case ' ':
			columns++
			position++
			continue
		case '\t':
			columns += tabColumns
			position++
			continue
		}
		markerLength := containerMarkerLength(line[position:])
		if markerLength == 0 {
			break
		}
		markers++
		position += markerLength
	}
	measured.mostMarkers = max(measured.mostMarkers, markers)
	measured.deepestLevel = max(measured.deepestLevel, markers+columns/2)
	measured.indentColumns += columns
}

// containerMarkerLength returns the length of the quote or list marker at the start of rest
// (">", "-", "12."), or 0. A list marker counts only in front of a space or the end of the line.
func containerMarkerLength(rest []byte) int {
	length := 0
	switch rest[0] {
	case '>':
		return 1
	case '-', '+', '*':
		length = 1
	default:
		for length < len(rest) && util.IsNumeric(rest[length]) {
			length++
		}
		if length == 0 || length == len(rest) || (rest[length] != '.' && rest[length] != ')') {
			return 0
		}
		length++
	}
	if length < len(rest) && !util.IsSpace(rest[length]) {
		return 0
	}
	return length
}

// delimiterRowColumns returns the number of columns if line may be the delimiter row of a table
// (":--|--:"), otherwise 0. The characters of list and quote markers are allowed too, because
// a table may stand inside a list or a quote. A row of plain numbers counts as well; it has no
// more columns than its table.
func delimiterRowColumns(line []byte) int {
	columns := 1
	hasDash := false
	for _, character := range line {
		switch {
		case character == '|':
			columns++
		case character == '-':
			hasDash = true
		case character == ':', character == '>', character == '+', character == '*', character == '.', character == ')',
			util.IsNumeric(character), util.IsSpace(character):
		default:
			return 0
		}
	}
	if !hasDash {
		return 0
	}
	return columns
}
