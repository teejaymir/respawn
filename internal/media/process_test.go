package media

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"
)

// secretMarker stands in for sensitive EXIF content (e.g. GPS position).
const secretMarker = "GPS-SECRET-48.137N-11.575E"

// tiffWithOrientation builds a minimal EXIF/TIFF block with orientation
// and a text entry that contains the marker.
func tiffWithOrientation(orientation uint16) []byte {
	var buffer bytes.Buffer
	buffer.WriteString("II*\x00")
	binary.Write(&buffer, binary.LittleEndian, uint32(8)) // first directory at offset 8
	binary.Write(&buffer, binary.LittleEndian, uint16(2)) // 2 entries
	// Orientation (0x0112), SHORT, 1 value
	binary.Write(&buffer, binary.LittleEndian, []uint16{0x0112, 3})
	binary.Write(&buffer, binary.LittleEndian, uint32(1))
	binary.Write(&buffer, binary.LittleEndian, []uint16{orientation, 0})
	// ImageDescription (0x010E), ASCII, points to the marker
	binary.Write(&buffer, binary.LittleEndian, []uint16{0x010E, 2})
	binary.Write(&buffer, binary.LittleEndian, uint32(len(secretMarker)+1))
	binary.Write(&buffer, binary.LittleEndian, uint32(8+2+2*12+4))
	binary.Write(&buffer, binary.LittleEndian, uint32(0)) // no further directory
	buffer.WriteString(secretMarker + "\x00")
	return buffer.Bytes()
}

// jpegSegment builds a JPEG segment (marker + length + content).
func jpegSegment(marker byte, payload []byte) []byte {
	segment := []byte{0xFF, marker, 0, 0}
	binary.BigEndian.PutUint16(segment[2:], uint16(len(payload)+2))
	return append(segment, payload...)
}

// testJPEG: left half red, right half blue – plus EXIF, XMP and comment.
func testJPEG(t *testing.T, width, height int, orientation uint16) []byte {
	t.Helper()
	picture := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			pixelColor := color.RGBA{220, 20, 20, 255}
			if x >= width/2 {
				pixelColor = color.RGBA{20, 20, 220, 255}
			}
			picture.Set(x, y, pixelColor)
		}
	}
	var buffer bytes.Buffer
	if err := jpeg.Encode(&buffer, picture, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	encoded := buffer.Bytes()
	var result []byte
	result = append(result, encoded[:2]...) // SOI
	result = append(result, jpegSegment(0xE1, append([]byte("Exif\x00\x00"), tiffWithOrientation(orientation)...))...)
	result = append(result, jpegSegment(0xE1, []byte("http://ns.adobe.com/xap/1.0/\x00<x:xmpmeta>"+secretMarker+"</x:xmpmeta>"))...)
	result = append(result, jpegSegment(0xFE, []byte("Kommentar "+secretMarker))...)
	return append(result, encoded[2:]...)
}

// assertWithoutMetadata checks that no trace of the metadata remains.
func assertWithoutMetadata(t *testing.T, name string, data []byte) {
	t.Helper()
	for _, trace := range []string{secretMarker, "Exif\x00\x00", "xmpmeta"} {
		if bytes.Contains(data, []byte(trace)) {
			t.Errorf("%s still contains %q", name, trace)
		}
	}
}

// decodeImage decodes an image or aborts the test.
func decodeImage(t *testing.T, data []byte) image.Image {
	t.Helper()
	decoded, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return decoded
}

func TestJPEGWithoutRotationIsStrippedLosslessly(t *testing.T) {
	source := testJPEG(t, 400, 300, 1)
	processed, err := processUpload(source)
	if err != nil {
		t.Fatal(err)
	}
	for name, variant := range map[string]encodedImage{"Original": processed.Original, "Web": processed.Web, "Thumbnail": processed.Thumbnail} {
		assertWithoutMetadata(t, name, variant.Data)
	}
	// Image data from SOS on must be byte-identical (no re-encoding).
	startOfScan := bytes.Index(source, []byte{0xFF, 0xDA})
	if !bytes.HasSuffix(processed.Original.Data, source[startOfScan:]) {
		t.Error("original was re-encoded instead of stripped losslessly")
	}
	if processed.Original.ContentType != "image/jpeg" || processed.Original.Width != 400 || processed.Original.Height != 300 {
		t.Errorf("original: %s %dx%d", processed.Original.ContentType, processed.Original.Width, processed.Original.Height)
	}
	if exifOrientation(source, "image/jpeg") != 1 {
		t.Error("orientation not detected")
	}
}

func TestJPEGRotatedByExifIsTurnedUpright(t *testing.T) {
	// Camera stores landscape (400x200), EXIF says: rotate 90° clockwise.
	source := testJPEG(t, 400, 200, 6)
	if orientation := exifOrientation(source, "image/jpeg"); orientation != 6 {
		t.Fatalf("orientation = %d, want 6", orientation)
	}
	processed, err := processUpload(source)
	if err != nil {
		t.Fatal(err)
	}
	assertWithoutMetadata(t, "Original", processed.Original.Data)
	if processed.Original.Width != 200 || processed.Original.Height != 400 {
		t.Fatalf("original not rotated: %dx%d", processed.Original.Width, processed.Original.Height)
	}
	// Left was red → after rotation clockwise top red, bottom blue.
	decoded := decodeImage(t, processed.Original.Data)
	top := color.RGBAModel.Convert(decoded.At(100, 20)).(color.RGBA)
	bottom := color.RGBAModel.Convert(decoded.At(100, 380)).(color.RGBA)
	if top.R < 150 || top.B > 100 || bottom.B < 150 || bottom.R > 100 {
		t.Errorf("rotated wrongly: top %v, bottom %v", top, bottom)
	}
}

func TestVariantSizes(t *testing.T) {
	processed, err := processUpload(testJPEG(t, 3000, 1500, 1))
	if err != nil {
		t.Fatal(err)
	}
	checkSize := func(name string, variant encodedImage, wantWidth, wantHeight int) {
		bounds := decodeImage(t, variant.Data).Bounds()
		if bounds.Dx() != wantWidth || bounds.Dy() != wantHeight || variant.Width != wantWidth || variant.Height != wantHeight {
			t.Errorf("%s: %dx%d (reported %dx%d), want %dx%d", name, bounds.Dx(), bounds.Dy(), variant.Width, variant.Height, wantWidth, wantHeight)
		}
	}
	checkSize("Original", processed.Original, 3000, 1500)
	checkSize("Web", processed.Web, 1920, 960)
	checkSize("Thumbnail", processed.Thumbnail, 480, 240)
	if processed.Web.ContentType != "image/jpeg" || processed.Thumbnail.ContentType != "image/jpeg" {
		t.Errorf("photos should stay JPEG: %s / %s", processed.Web.ContentType, processed.Thumbnail.ContentType)
	}

	// Portrait: longest side counts; small images are not enlarged.
	if width, height := fitWithin(1000, 4000, WebSize); width != 480 || height != 1920 {
		t.Errorf("portrait: %dx%d", width, height)
	}
	if width, height := fitWithin(300, 200, WebSize); width != 300 || height != 200 {
		t.Errorf("small image enlarged: %dx%d", width, height)
	}
}

// pngChunk builds a PNG chunk with correct checksum.
func pngChunk(chunkType string, payload []byte) []byte {
	chunk := make([]byte, 8, 12+len(payload))
	binary.BigEndian.PutUint32(chunk, uint32(len(payload)))
	copy(chunk[4:], chunkType)
	chunk = append(chunk, payload...)
	return binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(append([]byte(chunkType), payload...)))
}

func TestPNGMetadataChunksRemoved(t *testing.T) {
	picture := image.NewNRGBA(image.Rect(0, 0, 64, 32))
	for index := range picture.Pix {
		picture.Pix[index] = 200
	}
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, picture); err != nil {
		t.Fatal(err)
	}
	clean := buffer.Bytes()
	// Insert metadata directly after IHDR (8 signature + 25 IHDR)
	source := append([]byte{}, clean[:33]...)
	source = append(source, pngChunk("eXIf", tiffWithOrientation(1))...)
	source = append(source, pngChunk("tEXt", []byte("Comment\x00"+secretMarker))...)
	source = append(source, pngChunk("iTXt", []byte("XML:com.adobe.xmp\x00\x00\x00\x00\x00<x:xmpmeta>"+secretMarker))...)
	source = append(source, clean[33:]...)

	processed, err := processUpload(source)
	if err != nil {
		t.Fatal(err)
	}
	for name, variant := range map[string]encodedImage{"Original": processed.Original, "Web": processed.Web, "Thumbnail": processed.Thumbnail} {
		assertWithoutMetadata(t, name, variant.Data)
		if variant.ContentType != "image/png" {
			t.Errorf("%s: %s, want PNG", name, variant.ContentType)
		}
	}
	if !bytes.Equal(processed.Original.Data, clean) {
		t.Error("PNG original should match the clean PNG after stripping")
	}
}

// webpChunk builds a chunk of a WebP file, padded to even length.
func webpChunk(fourCC string, payload []byte) []byte {
	chunk := []byte(fourCC)
	chunk = binary.LittleEndian.AppendUint32(chunk, uint32(len(payload)))
	chunk = append(chunk, payload...)
	if len(payload)%2 == 1 {
		chunk = append(chunk, 0)
	}
	return chunk
}

func TestWebPMetadataChunksRemoved(t *testing.T) {
	extendedHeader := make([]byte, 10)
	extendedHeader[0] = 0x08 | 0x04 // EXIF + XMP present
	body := []byte("WEBP")
	body = append(body, webpChunk("VP8X", extendedHeader)...)
	body = append(body, webpChunk("VP8 ", []byte("bilddaten"))...)
	body = append(body, webpChunk("EXIF", tiffWithOrientation(1))...)
	body = append(body, webpChunk("XMP ", []byte("<x:xmpmeta>"+secretMarker))...)
	source := append([]byte("RIFF\x00\x00\x00\x00"), body...)
	binary.LittleEndian.PutUint32(source[4:], uint32(len(body)))

	stripped, err := stripWebP(source)
	if err != nil {
		t.Fatal(err)
	}
	assertWithoutMetadata(t, "WebP", stripped)
	if bytes.Contains(stripped, []byte("EXIF")) || bytes.Contains(stripped, []byte("XMP ")) {
		t.Error("metadata chunks still present")
	}
	if !bytes.Contains(stripped, []byte("bilddaten")) {
		t.Error("image data missing")
	}
	if flags := stripped[12+8]; flags&0x0C != 0 {
		t.Errorf("VP8X flags not cleaned: %08b", flags)
	}
	if size := binary.LittleEndian.Uint32(stripped[4:]); int(size) != len(stripped)-8 {
		t.Errorf("RIFF size %d, want %d", size, len(stripped)-8)
	}
}

func TestRejectsDecompressionBombAndNonImages(t *testing.T) {
	// PNG header that claims 20000x20000 pixels
	header := make([]byte, 13)
	binary.BigEndian.PutUint32(header[0:], 20000)
	binary.BigEndian.PutUint32(header[4:], 20000)
	header[8], header[9] = 8, 6
	bomb := append(append([]byte{}, pngSignature...), pngChunk("IHDR", header)...)
	bomb = append(bomb, pngChunk("IEND", nil)...)
	if _, err := processUpload(bomb); err != errTooManyPixels {
		t.Errorf("decompression bomb: err = %v", err)
	}

	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	if _, err := processUpload(svg); err != errUnsupportedType {
		t.Errorf("SVG: err = %v", err)
	}
}

// TestRejectsExtremelyNarrowImages: a strip has few pixels, but scaling it down needs memory for
// every row of the original.
func TestRejectsExtremelyNarrowImages(t *testing.T) {
	stripPNG := func(width, height int) []byte {
		return encodeTestPNG(t, image.NewGray(image.Rect(0, 0, width, height)))
	}
	for name, size := range map[string]image.Point{"tall": {X: 1, Y: maxSideLength + 1}, "wide": {X: maxSideLength + 1, Y: 1}} {
		if _, err := processUpload(stripPNG(size.X, size.Y)); err != errTooManyPixels {
			t.Errorf("%s strip: err = %v, want errTooManyPixels", name, err)
		}
		if _, err := processFavicon(stripPNG(size.X, size.Y)); err != errTooManyPixels {
			t.Errorf("%s strip as favicon: err = %v, want errTooManyPixels", name, err)
		}
	}
	processed, err := processUpload(stripPNG(maxSideLength, 2))
	if err != nil || processed.Original.Width != maxSideLength || processed.Web.Width != WebSize {
		t.Errorf("the longest allowed side: err = %v, original %d px, web view %d px", err, processed.Original.Width, processed.Web.Width)
	}
}

func TestApplyOrientationAllCases(t *testing.T) {
	// 2x1 image: left color A, right color B
	source := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	colorA, colorB := color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 0, 255, 255}
	source.Set(0, 0, colorA)
	source.Set(1, 0, colorB)
	tests := []struct {
		orientation          int
		width, height        int
		atOrigin, atOtherEnd color.NRGBA
	}{
		{2, 2, 1, colorB, colorA}, {3, 2, 1, colorB, colorA}, {4, 2, 1, colorA, colorB},
		{5, 1, 2, colorA, colorB}, {6, 1, 2, colorA, colorB}, {7, 1, 2, colorB, colorA}, {8, 1, 2, colorB, colorA},
	}
	for _, test := range tests {
		oriented := applyOrientation(source, test.orientation)
		if oriented.Rect.Dx() != test.width || oriented.Rect.Dy() != test.height {
			t.Errorf("orientation %d: size %v", test.orientation, oriented.Rect)
			continue
		}
		otherEnd := image.Pt(1, 0)
		if test.height == 2 {
			otherEnd = image.Pt(0, 1)
		}
		if oriented.NRGBAAt(0, 0) != test.atOrigin || oriented.NRGBAAt(otherEnd.X, otherEnd.Y) != test.atOtherEnd {
			t.Errorf("orientation %d: wrong pixels", test.orientation)
		}
	}
}

func TestFaviconIsSquarePNGWithoutMetadata(t *testing.T) {
	// 400x200, left red / right blue, EXIF says rotate 90° → after the
	// rotation 200x400 (top red, bottom blue); centered crop 200x200 contains
	// both colors, top red and bottom blue.
	source := testJPEG(t, 400, 200, 6)
	favicon, err := processFavicon(source)
	if err != nil {
		t.Fatal(err)
	}
	assertWithoutMetadata(t, "Favicon", favicon.Data)
	if favicon.ContentType != "image/png" || favicon.Width != FaviconSize || favicon.Height != FaviconSize {
		t.Fatalf("favicon: %s %dx%d", favicon.ContentType, favicon.Width, favicon.Height)
	}
	decoded := decodeImage(t, favicon.Data)
	if bounds := decoded.Bounds(); bounds.Dx() != FaviconSize || bounds.Dy() != FaviconSize {
		t.Fatalf("decoded %v", bounds)
	}
	top := color.RGBAModel.Convert(decoded.At(FaviconSize/2, FaviconSize/20)).(color.RGBA)
	bottom := color.RGBAModel.Convert(decoded.At(FaviconSize/2, FaviconSize*15/16)).(color.RGBA)
	if top.R < 150 || bottom.B < 150 {
		t.Errorf("crop/rotation wrong: top %v, bottom %v", top, bottom)
	}

	// Small images are upscaled so that the favicon is always the same size.
	small, err := processFavicon(testJPEG(t, 40, 30, 1))
	if err != nil || small.Width != FaviconSize {
		t.Errorf("small image: %v, %d px", err, small.Width)
	}
}

func TestImageCountText(t *testing.T) {
	if ImageCountText(1) != "1 Bild" || ImageCountText(3) != "3 Bilder" {
		t.Errorf("ImageCountText: %q, %q", ImageCountText(1), ImageCountText(3))
	}
}

// ---------- Trailers and GIF metadata ----------

func TestJPEGDataAfterEndOfImageIsCutOff(t *testing.T) {
	source := testJPEG(t, 64, 48, 1)
	// A second image with its own XMP (like an MPF gain map) and a vendor trailer.
	trailer := append([]byte{0xFF, 0xD8}, jpegSegment(0xE1, []byte("http://ns.adobe.com/xap/1.0/\x00<x:xmpmeta>"+secretMarker+"</x:xmpmeta>"))...)
	trailer = append(trailer, []byte("SEFT "+secretMarker)...)
	withTrailer := append(append([]byte{}, source...), trailer...)

	stripped, err := stripJPEG(withTrailer)
	if err != nil {
		t.Fatal(err)
	}
	assertWithoutMetadata(t, "stripped", stripped)
	if !bytes.HasSuffix(stripped, []byte{0xFF, 0xD9}) {
		t.Error("stripped JPEG does not end with EOI")
	}
	startOfScan := bytes.Index(source, []byte{0xFF, 0xDA})
	if !bytes.HasSuffix(stripped, source[startOfScan:]) {
		t.Error("scan data was not copied byte for byte")
	}
	decodeImage(t, stripped)
}

func TestJPEGSegmentsBetweenScansAreDropped(t *testing.T) {
	source := testJPEG(t, 32, 32, 1)
	endOfImage := len(source) - 2
	// Insert a comment and an APP1 block between the scan and EOI, as progressive
	// JPEGs may carry them between their scans.
	var modified []byte
	modified = append(modified, source[:endOfImage]...)
	modified = append(modified, jpegSegment(0xFE, []byte("between "+secretMarker))...)
	modified = append(modified, jpegSegment(0xE1, []byte("Exif\x00\x00"+secretMarker))...)
	modified = append(modified, 0xFF, 0xD9)

	stripped, err := stripJPEG(modified)
	if err != nil {
		t.Fatal(err)
	}
	assertWithoutMetadata(t, "stripped", stripped)
	decodeImage(t, stripped)
}

func TestJPEGWithoutEndOfImageIsRejected(t *testing.T) {
	source := testJPEG(t, 16, 16, 1)
	if _, err := stripJPEG(source[:len(source)-2]); err == nil {
		t.Error("JPEG without EOI was accepted")
	}
}

// gifExtension builds a GIF extension block with the given sub-blocks.
func gifExtension(label byte, subBlocks ...[]byte) []byte {
	block := []byte{0x21, label}
	for _, subBlock := range subBlocks {
		block = append(block, byte(len(subBlock)))
		block = append(block, subBlock...)
	}
	return append(block, 0x00)
}

// testAnimatedGIF returns a GIF with two frames (red, blue) and loop extension,
// plus a comment and an XMP block after the header and bytes after the trailer.
func testAnimatedGIF(t *testing.T) (clean, withMetadata []byte) {
	t.Helper()
	palette := color.Palette{color.RGBA{220, 20, 20, 255}, color.RGBA{20, 20, 220, 255}}
	animation := &gif.GIF{LoopCount: 0}
	for colorIndex := range 2 {
		frame := image.NewPaletted(image.Rect(0, 0, 8, 6), palette)
		for pixel := range frame.Pix {
			frame.Pix[pixel] = uint8(colorIndex)
		}
		animation.Image = append(animation.Image, frame)
		animation.Delay = append(animation.Delay, 10)
	}
	var buffer bytes.Buffer
	if err := gif.EncodeAll(&buffer, animation); err != nil {
		t.Fatal(err)
	}
	clean = buffer.Bytes()
	headerLength := 13 + gifColorTableBytes(clean[10])

	withMetadata = append(withMetadata, clean[:headerLength]...)
	withMetadata = append(withMetadata, gifExtension(0xFE, []byte("Kommentar "+secretMarker))...)
	withMetadata = append(withMetadata, gifExtension(0xFF, []byte("XMP DataXMP"), []byte("<x:xmpmeta>"+secretMarker+"</x:xmpmeta>"))...)
	withMetadata = append(withMetadata, clean[headerLength:]...)
	withMetadata = append(withMetadata, []byte("trailing "+secretMarker)...)
	return clean, withMetadata
}

func TestGIFMetadataBlocksRemoved(t *testing.T) {
	clean, withMetadata := testAnimatedGIF(t)
	stripped, err := stripGIF(withMetadata)
	if err != nil {
		t.Fatal(err)
	}
	assertWithoutMetadata(t, "stripped", stripped)
	if !bytes.Equal(stripped, clean) {
		t.Error("stripped GIF differs from the GIF without metadata (image data or loop block changed)")
	}
	decoded, err := gif.DecodeAll(bytes.NewReader(stripped))
	if err != nil {
		t.Fatal(err)
	}
	if len(decoded.Image) != 2 || decoded.LoopCount != 0 {
		t.Errorf("animation lost: %d frames, loop count %d", len(decoded.Image), decoded.LoopCount)
	}

	// Through the whole upload: original and web variant stay an animated GIF.
	processed, err := processUpload(withMetadata)
	if err != nil {
		t.Fatal(err)
	}
	for name, variant := range map[string]encodedImage{"Original": processed.Original, "Web": processed.Web, "Thumbnail": processed.Thumbnail} {
		assertWithoutMetadata(t, name, variant.Data)
	}
	if processed.Original.ContentType != "image/gif" || processed.Web.ContentType != "image/gif" {
		t.Errorf("content types: original %s, web %s", processed.Original.ContentType, processed.Web.ContentType)
	}
}

func TestBrokenGIFIsRejected(t *testing.T) {
	_, withMetadata := testAnimatedGIF(t)
	for name, broken := range map[string][]byte{
		"no signature":        []byte("GIF00a\x01\x00\x01\x00\x00\x00\x00;"),
		"truncated sub-block": withMetadata[:20],
		"unknown block":       append(append([]byte{}, withMetadata[:13+gifColorTableBytes(withMetadata[10])]...), 0x99),
	} {
		if _, err := stripGIF(broken); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
