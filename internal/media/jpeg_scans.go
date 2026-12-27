// Limit on the scans of a JPEG file. A progressive JPEG sends its image in several scans, and the decoder
// goes through the whole image for each of them. The scans can be nearly empty, so a small file can keep a
// processing slot busy for minutes.

package media

import (
	"bytes"
	"errors"
	"io"
)

// maxJPEGScans is the largest number of scans of an accepted JPEG. Encoders write 1 (baseline), about 10
// (progressive, libjpeg), up to 16 (optimized progressive) or 18 (progressive with four colours). Metadata
// before the first scan does not count (newJPEGSource). Measured with 60 megapixels, the limit means up to 25
// seconds in the worst case; 100 scans took more than a minute.
const maxJPEGScans = 20

// errTooManyScans aborts the decoding of a JPEG with more than maxJPEGScans scans.
var errTooManyScans = errors.New("JPEG has too many scans")

// newJPEGSource returns what the decoder reads of a JPEG file, limited to maxJPEGScans scans. It leaves out the
// metadata before the first scan: the decoder skips it anyway, and a color profile for printing or a preview
// often contains the bytes of a scan marker, so ordinary files would be refused. The count stays reliable,
// because it covers every byte the decoder gets, however broken the file is.
func newJPEGSource(data []byte) io.Reader {
	header := []byte{0xFF, 0xD8}
	imageData, err := walkJPEG(data, func(marker byte, segment, _ []byte) {
		if !isSkippedByDecoder(marker) {
			header = append(header, segment...)
		}
	})
	if err != nil { // unusual structure: the decoder may still read it, so it gets and counts everything
		return newScanLimitReader(bytes.NewReader(data))
	}
	return newScanLimitReader(io.MultiReader(bytes.NewReader(header), bytes.NewReader(imageData)))
}

// isSkippedByDecoder reports whether image/jpeg ignores the segments of a marker: comments and all
// application segments except APP0 (JFIF) and APP14 (Adobe), which say how to read the colors.
func isSkippedByDecoder(marker byte) bool {
	return marker == 0xFE || marker >= 0xE1 && marker <= 0xEF && marker != 0xEE
}

// scanLimitReader passes on a JPEG file and fails as soon as it has seen more than maxJPEGScans scans. It
// counts the bytes FF DA (Start of Scan) wherever they stand: every scan the decoder finds begins with
// them, whatever is between the scans, while a count along the segments could take another path through a
// broken file than the decoder.
type scanLimitReader struct {
	source     io.Reader
	scanCount  int
	endsWithFF bool // the last byte passed on was FF, the marker may continue in the next read
}

// newScanLimitReader wraps the content of a JPEG file as the decoder gets it.
func newScanLimitReader(source io.Reader) *scanLimitReader {
	return &scanLimitReader{source: source}
}

// Read implements io.Reader. With the first scan too many it returns no bytes at all, because the decoder
// ignores an error that comes together with bytes.
func (limited *scanLimitReader) Read(buffer []byte) (int, error) {
	if limited.scanCount > maxJPEGScans {
		return 0, errTooManyScans
	}
	count, err := limited.source.Read(buffer)
	for _, value := range buffer[:count] {
		if limited.endsWithFF && value == 0xDA {
			limited.scanCount++
		}
		limited.endsWithFF = value == 0xFF
	}
	if limited.scanCount > maxJPEGScans {
		return 0, errTooManyScans
	}
	return count, err
}
