// Fuzz tests for the hand-written image metadata parsers in exif.go and
// process.go. They check one thing only: arbitrary bytes must never make the
// parsers panic. Errors are expected and fine. Run them with `go test -fuzz`
// (see docs/entwicklung/tests.md); without -fuzz the seed corpus runs as a
// normal unit test.

package media

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// fuzzContentTypes are the image types whose metadata parsers are fuzzed.
var fuzzContentTypes = []string{"image/jpeg", "image/png", "image/webp", "image/gif"}

// tinyJPEG returns the smallest useful JPEG: one 1×1 pixel.
func tinyJPEG(f *testing.F) []byte {
	f.Helper()
	var buffer bytes.Buffer
	picture := image.NewRGBA(image.Rect(0, 0, 1, 1))
	picture.Set(0, 0, color.RGBA{200, 10, 10, 255})
	if err := jpeg.Encode(&buffer, picture, &jpeg.Options{Quality: 75}); err != nil {
		f.Fatal(err)
	}
	return buffer.Bytes()
}

// tinyPNG returns the smallest useful PNG: one 1×1 pixel.
func tinyPNG(f *testing.F) []byte {
	f.Helper()
	var buffer bytes.Buffer
	picture := image.NewRGBA(image.Rect(0, 0, 1, 1))
	picture.Set(0, 0, color.RGBA{10, 10, 200, 255})
	if err := png.Encode(&buffer, picture); err != nil {
		f.Fatal(err)
	}
	return buffer.Bytes()
}

// tinyWebP returns a RIFF/WEBP container with a VP8 chunk of a short
// (not necessarily decodable) payload – enough to exercise the chunk walker.
func tinyWebP() []byte {
	payload := []byte{0x30, 0x01, 0x00, 0x9d, 0x01, 0x2a, 0x01, 0x00, 0x01, 0x00}
	var buffer bytes.Buffer
	buffer.WriteString("RIFF")
	buffer.Write([]byte{byte(4 + 8 + len(payload)), 0, 0, 0})
	buffer.WriteString("WEBP")
	buffer.WriteString("VP8 ")
	buffer.Write([]byte{byte(len(payload)), 0, 0, 0})
	buffer.Write(payload)
	return buffer.Bytes()
}

// addSeedCorpus adds the generated seeds and every JPEG/PNG/WebP file from
// test/e2e/testdata. Missing files are skipped, so the test also runs in a
// checkout without these fixtures.
func addSeedCorpus(f *testing.F) {
	f.Helper()
	f.Add(tinyJPEG(f), "image/jpeg")
	f.Add(tinyPNG(f), "image/png")
	f.Add(tinyWebP(), "image/webp")
	f.Add([]byte{}, "image/jpeg")
	f.Add([]byte("\xff\xd8\xff"), "image/jpeg")
	f.Add([]byte("\x89PNG\r\n\x1a\n"), "image/png")
	f.Add([]byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;"), "image/gif")

	fixtureFiles, _ := filepath.Glob(filepath.Join("..", "..", "test", "e2e", "testdata", "*"))
	for _, fixtureFile := range fixtureFiles {
		var contentType string
		switch filepath.Ext(fixtureFile) {
		case ".jpg", ".jpeg":
			contentType = "image/jpeg"
		case ".png":
			contentType = "image/png"
		case ".webp":
			contentType = "image/webp"
		default:
			continue // text and other fixtures have no image metadata
		}
		data, err := os.ReadFile(fixtureFile)
		if err != nil {
			continue // fixture missing – the generated seeds still run
		}
		f.Add(data, contentType)
	}
}

// FuzzStripMetadata feeds arbitrary bytes into stripMetadata and, when it
// returns data, into exifOrientation on the result. Only panics fail.
// The seed's content type is tried as well, so unknown types must not panic either.
func FuzzStripMetadata(f *testing.F) {
	addSeedCorpus(f)
	f.Fuzz(func(t *testing.T, data []byte, contentTypeSeed string) {
		for _, contentType := range fuzzContentTypes {
			stripped, err := stripMetadata(data, contentType)
			if err != nil {
				continue // rejecting broken input is correct
			}
			exifOrientation(stripped, contentType)
		}
		if stripped, err := stripMetadata(data, contentTypeSeed); err == nil {
			exifOrientation(stripped, contentTypeSeed)
		}
	})
}

// FuzzExifOrientation feeds arbitrary bytes into exifOrientation for the
// supported image types (and the seed's content type).
func FuzzExifOrientation(f *testing.F) {
	addSeedCorpus(f)
	f.Fuzz(func(t *testing.T, data []byte, contentTypeSeed string) {
		for _, contentType := range fuzzContentTypes {
			exifOrientation(data, contentType)
		}
		exifOrientation(data, contentTypeSeed)
	})
}
