// Tests for the allow lists of PNG and WebP (exif.go): blocks nobody knows may carry anything – proofs of
// origin (C2PA), device data, notes of an editor – so only what the display needs stays.

package media

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"slices"
	"testing"
)

// pngChunkTypes lists the chunk types of a PNG file in their order.
func pngChunkTypes(t *testing.T, data []byte) []string {
	t.Helper()
	var chunkTypes []string
	if err := walkPNG(data, func(chunkType string, _, _ []byte) { chunkTypes = append(chunkTypes, chunkType) }); err != nil {
		t.Fatal(err)
	}
	return chunkTypes
}

func TestPNGKeepsOnlyKnownChunks(t *testing.T) {
	// 1. A picture with a transparent palette colour, as the encoder writes it: IHDR PLTE tRNS IDAT IEND
	picture := image.NewPaletted(image.Rect(0, 0, 8, 8), color.Palette{color.NRGBA{R: 220, A: 255}, color.NRGBA{}})
	picture.Pix[0] = 1
	encoded := encodeTestPNG(t, picture)
	const headerEnd = 8 + 25 // signature and IHDR
	imageEnd := len(encoded) - 12

	// 2. Colour, animation and foreign chunks around it
	frameControl := make([]byte, 26)
	binary.BigEndian.PutUint32(frameControl[4:], 8)  // width
	binary.BigEndian.PutUint32(frameControl[8:], 8)  // height
	binary.BigEndian.PutUint16(frameControl[20:], 1) // delay
	source := slices.Concat(encoded[:headerEnd],
		pngChunk("caBX", []byte("c2pa "+secretMarker)), pngChunk("prVt", []byte(secretMarker)), pngChunk("dSIG", []byte(secretMarker)),
		pngChunk("gAMA", []byte{0, 0, 0xB1, 0x8F}), pngChunk("sRGB", []byte{0}), pngChunk("pHYs", make([]byte, 9)),
		pngChunk("acTL", []byte{0, 0, 0, 2, 0, 0, 0, 0}), pngChunk("fcTL", frameControl),
		encoded[headerEnd:imageEnd],
		pngChunk("fcTL", frameControl), pngChunk("fdAT", append([]byte{0, 0, 0, 2}, pngChunkPayload(encoded, "IDAT")...)),
		pngChunk("vpAg", []byte(secretMarker)), encoded[imageEnd:])

	processed, err := processUpload(source)
	if err != nil {
		t.Fatal(err)
	}
	for name, variant := range map[string]encodedImage{"Original": processed.Original, "Web": processed.Web, "Thumbnail": processed.Thumbnail} {
		assertWithoutMetadata(t, name, variant.Data)
	}
	want := []string{"IHDR", "gAMA", "sRGB", "acTL", "fcTL", "PLTE", "tRNS", "IDAT", "fcTL", "fdAT", "IEND"}
	if got := pngChunkTypes(t, processed.Original.Data); !slices.Equal(got, want) {
		t.Errorf("chunks = %v, want %v", got, want)
	}

	// 3. The image data is untouched and the transparent pixel still transparent
	decoded, err := png.Decode(bytes.NewReader(processed.Original.Data))
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, transparentAlpha := decoded.At(0, 0).RGBA()
	_, _, _, opaqueAlpha := decoded.At(1, 0).RGBA()
	if transparentAlpha != 0 || opaqueAlpha != 0xFFFF {
		t.Errorf("alpha = %d and %d, want 0 and 65535", transparentAlpha, opaqueAlpha)
	}
}

func TestWebPKeepsOnlyKnownChunks(t *testing.T) {
	webpFile := func(chunks ...[]byte) []byte {
		body := append([]byte("WEBP"), slices.Concat(chunks...)...)
		return append(binary.LittleEndian.AppendUint32([]byte("RIFF"), uint32(len(body))), body...)
	}
	const alphaFlag, colorProfileFlag = 0x10, 0x20
	extendedHeader := webpChunk("VP8X", []byte{alphaFlag | colorProfileFlag, 0, 0, 0, 7, 0, 0, 7, 0, 0})
	colorProfile := webpChunk("ICCP", []byte("colour profile"))
	transparency := webpChunk("ALPH", []byte("transparency"))
	imageData := webpChunk("VP8 ", []byte("image data"))
	source := webpFile(extendedHeader, webpChunk("C2PA", []byte(secretMarker)), colorProfile, transparency, imageData,
		webpChunk("NOTE", []byte(secretMarker)))

	stripped, err := stripWebP(source)
	if err != nil {
		t.Fatal(err)
	}
	if want := webpFile(extendedHeader, colorProfile, transparency, imageData); !bytes.Equal(stripped, want) {
		t.Errorf("stripped = %q, want %q", stripped, want)
	}
	losslessFile := webpFile(webpChunk("VP8L", []byte("image data")))
	if stripped, err := stripWebP(losslessFile); err != nil || !bytes.Equal(stripped, losslessFile) {
		t.Errorf("lossless WebP: %q, err = %v, want it unchanged", stripped, err)
	}
}
