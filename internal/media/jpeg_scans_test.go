// Tests for the limit on the scans of a JPEG file (jpeg_scans.go) and for the order of an upload:
// first a processing slot, then the file.

package media

import (
	"bytes"
	"context"
	"errors"
	"image/jpeg"
	"io"
	"mime/multipart"
	"slices"
	"testing"
	"testing/iotest"
)

// scanJPEG builds a grey or colour JPEG of 16×16 pixels with exactly the given scans (complete SOS segments
// without marker and length); every scan describes empty blocks. frameMarker is 0xC0 (sequential) or 0xC2
// (progressive).
func scanJPEG(frameMarker byte, componentCount int, scanHeaders [][]byte) []byte {
	// 1. Quantization table with ones, frame header, Huffman tables with a single code of one bit:
	//    "no difference" for DC and "end of block" for AC
	result := []byte{0xFF, 0xD8}
	result = append(result, jpegSegment(0xDB, append([]byte{0}, bytes.Repeat([]byte{1}, 64)...))...)
	frame := []byte{8, 0, 16, 0, 16, byte(componentCount)}
	for component := range componentCount {
		frame = append(frame, byte(component+1), 0x11, 0)
	}
	result = append(result, jpegSegment(frameMarker, frame)...)
	for _, tableClass := range []byte{0x00, 0x10} {
		table := make([]byte, 18)
		table[0], table[1] = tableClass, 1
		result = append(result, jpegSegment(0xC4, table)...)
	}

	// 2. The scans; zero bits are enough for all blocks
	for _, scanHeader := range scanHeaders {
		result = append(result, jpegSegment(0xDA, scanHeader)...)
		result = append(result, make([]byte, 8)...)
	}
	return append(result, 0xFF, 0xD9)
}

// repeatedScans returns the header of a complete sequential scan of one component count times.
func repeatedScans(count int) [][]byte {
	return slices.Repeat([][]byte{{1, 1, 0, 0, 63, 0}}, count)
}

// progressiveScans returns the scans libjpeg writes by default for a progressive JPEG: 10 for colour photos.
func progressiveScans() [][]byte {
	return [][]byte{
		{3, 1, 0, 2, 0, 3, 0, 0, 0, 0x01}, // DC of all components without the last bit
		{1, 1, 0, 1, 5, 0x02}, {1, 3, 0, 1, 63, 0x01}, {1, 2, 0, 1, 63, 0x01},
		{1, 1, 0, 6, 63, 0x02}, {1, 1, 0, 1, 63, 0x21},
		{3, 1, 0, 2, 0, 3, 0, 0, 0, 0x10}, // the last bit of DC
		{1, 3, 0, 1, 63, 0x10}, {1, 2, 0, 1, 63, 0x10}, {1, 1, 0, 1, 63, 0x10},
	}
}

func TestJPEGWithTooManyScansIsRejected(t *testing.T) {
	// 1. The file is a valid JPEG for the decoder – only the number of scans is the problem
	manyScans := scanJPEG(0xC0, 1, repeatedScans(101))
	if _, err := jpeg.Decode(bytes.NewReader(manyScans)); err != nil {
		t.Fatalf("the test file is no valid JPEG: %v", err)
	}
	// Any number of fill bytes may stand before a marker
	withFillBytes := bytes.ReplaceAll(manyScans, []byte{0xFF, 0xDA}, []byte{0xFF, 0xFF, 0xFF, 0xDA})
	for name, source := range map[string][]byte{"101 scans": manyScans, "101 scans with fill bytes": withFillBytes} {
		if _, err := processUpload(source); err != errUnreadable {
			t.Errorf("%s: err = %v, want errUnreadable", name, err)
		}
		if _, err := processFavicon(source); err != errUnreadable {
			t.Errorf("%s as favicon: err = %v, want errUnreadable", name, err)
		}
	}

	// 2. What encoders really write still passes
	for name, source := range map[string][]byte{
		"progressive JPEG":          scanJPEG(0xC2, 3, progressiveScans()),
		"as many scans as allowed":  scanJPEG(0xC0, 1, repeatedScans(maxJPEGScans)),
		"baseline JPEG with a scan": testJPEG(t, 64, 48, 1),
	} {
		if _, err := processUpload(source); err != nil {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

// TestScanLimitIgnoresMetadata: a color profile for printing contains the bytes FF DA by chance, more often than
// a JPEG may have scans. Only what the decoder reads counts – there also behind a broken segment.
func TestScanLimitIgnoresMetadata(t *testing.T) {
	// 1. Four colours as print shops send them: 18 progressive scans, the Adobe marker the decoder needs, a
	//    profile in two parts, EXIF and a comment full of FF DA
	scanHeaders := [][]byte{{4, 1, 0, 2, 0, 3, 0, 4, 0, 0, 0, 0x01}}
	for component := byte(1); component <= 4; component++ {
		scanHeaders = append(scanHeaders, []byte{1, component, 0, 1, 5, 0x02}, []byte{1, component, 0, 6, 63, 0x02},
			[]byte{1, component, 0, 1, 63, 0x21}, []byte{1, component, 0, 1, 63, 0x10})
	}
	scanHeaders = append(scanHeaders, []byte{4, 1, 0, 2, 0, 3, 0, 4, 0, 0, 0, 0x10})
	plain := scanJPEG(0xC2, 4, scanHeaders)
	manyMarkers := bytes.Repeat([]byte{0x12, 0xFF, 0xDA, 0x34}, 5*maxJPEGScans)
	profile := slices.Concat(
		jpegSegment(0xE2, append([]byte("ICC_PROFILE\x00\x01\x02"), manyMarkers...)),
		jpegSegment(0xE2, append([]byte("ICC_PROFILE\x00\x02\x02"), manyMarkers...)))
	printed := slices.Concat(plain[:2], jpegSegment(0xEE, []byte("Adobe\x00\x64\x00\x00\x00\x00\x00")), profile,
		jpegSegment(0xE1, append([]byte("Exif\x00\x00"), manyMarkers...)), jpegSegment(0xFE, manyMarkers), plain[2:])
	processed, err := processUpload(printed)
	if err != nil {
		t.Fatalf("CMYK with a colour profile: %v", err)
	}
	if !bytes.Contains(processed.Original.Data, profile) {
		t.Error("the original lost its colour profile")
	}

	// 2. FF 00 is no segment for the decoder: it reads on right behind it and finds all scans
	manyScans := scanJPEG(0xC0, 1, repeatedScans(101))
	hidden := slices.Concat(manyScans[:2], jpegSegment(0x00, manyScans[2:]), manyScans[2:])
	if _, err := jpeg.Decode(bytes.NewReader(hidden)); err != nil {
		t.Fatalf("the test file is no valid JPEG: %v", err)
	}
	if _, err := processUpload(hidden); err != errUnreadable {
		t.Errorf("101 scans behind a broken segment: err = %v, want errUnreadable", err)
	}
}

// TestScanLimitCountsAcrossReads checks that a marker split over two reads counts, and that no byte gets
// lost or changed on the way.
func TestScanLimitCountsAcrossReads(t *testing.T) {
	allowed := scanJPEG(0xC0, 1, repeatedScans(maxJPEGScans))
	read, err := io.ReadAll(newScanLimitReader(iotest.OneByteReader(bytes.NewReader(allowed))))
	if err != nil || !bytes.Equal(read, allowed) {
		t.Errorf("%d scans: err = %v, content unchanged: %v", maxJPEGScans, err, bytes.Equal(read, allowed))
	}
	tooMany := scanJPEG(0xC0, 1, repeatedScans(maxJPEGScans+1))
	limited := newScanLimitReader(iotest.OneByteReader(bytes.NewReader(tooMany)))
	if _, err := io.ReadAll(limited); !errors.Is(err, errTooManyScans) {
		t.Errorf("%d scans: err = %v, want errTooManyScans", maxJPEGScans+1, err)
	}
	if count, err := limited.Read(make([]byte, 16)); count != 0 || !errors.Is(err, errTooManyScans) {
		t.Errorf("reading on after the limit: %d bytes, err = %v", count, err)
	}
}

// TestUploadWaitsForASlotBeforeReading checks that a waiting upload does not hold its file in memory:
// the temporary file is gone, so reading it first would fail with another error than the cancelled wait.
func TestUploadWaitsForASlotBeforeReading(t *testing.T) {
	// 1. A file on disk whose content is already removed
	request := uploadRequest(t, 1)
	reader, err := request.MultipartReader()
	if err != nil {
		t.Fatal(err)
	}
	form, err := reader.ReadForm(0)
	if err != nil {
		t.Fatal(err)
	}
	fileHeader := form.File["file"][0]
	if err := form.RemoveAll(); err != nil {
		t.Fatal(err)
	}

	// 2. All slots are taken and the request is cancelled
	library := NewLibrary(nil, nil)
	for range cap(library.processingSlots) {
		library.processingSlots <- struct{}{}
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	uploads := map[string]func(context.Context, *multipart.FileHeader, int64) (Uploaded, error){
		"image": library.Upload, "favicon": library.UploadFavicon}
	for name, upload := range uploads {
		if _, err := upload(cancelled, fileHeader, 1); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: err = %v, want context.Canceled", name, err)
		}
		// A file that is too large does not wait at all
		if _, err := upload(cancelled, &multipart.FileHeader{Size: 1 << 40}, 1); err != errFileTooLarge {
			t.Errorf("%s: too large file: err = %v, want errFileTooLarge", name, err)
		}
	}
}

// jpegWithTwoSizes builds a file in which the raw bytes and the bytes without metadata (newJPEGSource) show
// different sizes. FF 00 is a segment for walkJPEG and only filling for the decoder, which then finds the header
// of an application segment inside. That one swallows the comment in the raw file; without the comment it
// swallows the small frame header instead, and the large one behind it counts.
func jpegWithTwoSizes(largeSide uint16) []byte {
	frame := func(side uint16) []byte {
		return jpegSegment(0xC2, []byte{8, byte(side >> 8), byte(side), byte(side >> 8), byte(side), 1, 1, 0x11, 0})
	}
	swallowed := append(frame(16), jpegSegment(0xE0, nil)...)
	comment := jpegSegment(0xFE, make([]byte, len(swallowed)-4))

	result := []byte{0xFF, 0xD8}
	result = append(result, jpegSegment(0xE0, []byte("JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00"))...)
	result = append(result, 0xFF, 0x00, 0x00, 0x06, 0xFF, 0xE1, 0, byte(len(comment)+2))
	result = append(result, comment...)
	result = append(result, swallowed...)
	result = append(result, frame(largeSide)...)
	// Tables and the one scan of an ordinary file, without its frame header
	ordinary := scanJPEG(0xC2, 1, [][]byte{{1, 1, 0, 0, 0, 0}})
	return append(result, bytes.Replace(ordinary[2:], frame(16), nil, 1)...)
}

// TestJPEGSizeIsCheckedOnWhatIsDecoded: the limit on the pixels must apply to the size the decoder allocates memory
// for. With 65535×65535 pixels a file of a few hundred bytes would take the whole application down.
func TestJPEGSizeIsCheckedOnWhatIsDecoded(t *testing.T) {
	source := jpegWithTwoSizes(8000) // above maxPixels, but harmless should the check fail
	if config, err := jpeg.DecodeConfig(bytes.NewReader(source)); err != nil || config.Width != 16 {
		t.Fatalf("raw file: %+v, %v, want 16 pixels", config, err)
	}
	if config, err := jpeg.DecodeConfig(newJPEGSource(source)); err != nil || config.Width != 8000 {
		t.Fatalf("file without metadata: %+v, %v, want 8000 pixels", config, err)
	}
	if _, err := processUpload(source); err != errTooManyPixels {
		t.Errorf("upload: err = %v, want errTooManyPixels", err)
	}
	if _, err := processFavicon(source); err != errTooManyPixels {
		t.Errorf("favicon: err = %v, want errTooManyPixels", err)
	}
}
