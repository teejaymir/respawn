// Lossless removal of metadata (EXIF, XMP, IPTC, comments, trailing data) and
// reading of the EXIF orientation. The image data itself remains unchanged –
// only the blocks needed to display it are kept.

package media

import (
	"bytes"
	"encoding/binary"
	"errors"
)

// errInvalidStructure: file does not match the expected structure (then it is re-encoded).
var errInvalidStructure = errors.New("invalid image structure")

// ---------- JPEG ----------

// walkJPEG calls visit for each segment before the image data and returns the
// rest from the SOS marker (image data), which is taken over unchanged.
func walkJPEG(data []byte, visit func(marker byte, segment, payload []byte)) ([]byte, error) {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return nil, errInvalidStructure
	}
	position := 2
	for {
		if position+2 > len(data) || data[position] != 0xFF {
			return nil, errInvalidStructure
		}
		for position+2 < len(data) && data[position+1] == 0xFF { // fill bytes
			position++
		}
		marker := data[position+1]
		switch {
		case marker == 0xDA: // Start of Scan: image data from here on
			return data[position:], nil
		case marker == 0x01 || marker >= 0xD0 && marker <= 0xD8: // markers without length
			visit(marker, data[position:position+2], nil)
			position += 2
			continue
		}
		if position+4 > len(data) {
			return nil, errInvalidStructure
		}
		segmentEnd := position + 2 + int(binary.BigEndian.Uint16(data[position+2:]))
		if segmentEnd < position+4 || segmentEnd > len(data) {
			return nil, errInvalidStructure
		}
		visit(marker, data[position:segmentEnd], data[position+4:segmentEnd])
		position = segmentEnd
	}
}

// keepJPEGSegment: only what is needed for correct display is kept.
func keepJPEGSegment(marker byte, payload []byte) bool {
	switch {
	case marker == 0xE0: // JFIF
		return true
	case marker == 0xE2: // only the color profile, otherwise e.g. FlashPix
		return bytes.HasPrefix(payload, []byte("ICC_PROFILE\x00"))
	case marker == 0xEE: // Adobe: color space information (CMYK)
		return true
	case marker >= 0xE1 && marker <= 0xEF: // EXIF, XMP, IPTC, manufacturer data …
		return false
	case marker == 0xFE: // comment
		return false
	}
	return true // quantization, Huffman tables, frame header …
}

// stripJPEG copies all required segments and the image data and omits metadata.
func stripJPEG(data []byte) ([]byte, error) {
	result := make([]byte, 0, len(data))
	result = append(result, 0xFF, 0xD8)
	imageData, err := walkJPEG(data, func(marker byte, segment, payload []byte) {
		if marker != 0xD8 && keepJPEGSegment(marker, payload) {
			result = append(result, segment...)
		}
	})
	if err != nil {
		return nil, err
	}
	return appendJPEGScans(result, imageData)
}

// appendJPEGScans copies the scans from the first SOS marker up to and
// including the end-of-image marker (EOI). Between the scans of progressive
// JPEGs the tables stay, APPn and comment segments are dropped. Everything
// after EOI is cut off: smartphones append further images there (MPF gain maps,
// depth maps with their own XMP) and vendors their trailers (e.g. Samsung "SEFT").
func appendJPEGScans(result, imageData []byte) ([]byte, error) {
	position := 0
	for {
		if position+2 > len(imageData) || imageData[position] != 0xFF {
			return nil, errInvalidStructure // no EOI: let the caller re-encode
		}
		marker := imageData[position+1]
		switch {
		case marker == 0xFF: // fill byte before a marker
			position++
			continue
		case marker == 0xD9: // End of Image: stop here, drop any trailer
			return append(result, 0xFF, 0xD9), nil
		case marker == 0x01 || marker >= 0xD0 && marker <= 0xD7: // markers without length
			result = append(result, imageData[position:position+2]...)
			position += 2
			continue
		}
		if position+4 > len(imageData) {
			return nil, errInvalidStructure
		}
		segmentEnd := position + 2 + int(binary.BigEndian.Uint16(imageData[position+2:]))
		if segmentEnd < position+4 || segmentEnd > len(imageData) {
			return nil, errInvalidStructure
		}
		if marker == 0xDA || keepJPEGSegment(marker, imageData[position+4:segmentEnd]) {
			result = append(result, imageData[position:segmentEnd]...)
		}
		position = segmentEnd
		if marker != 0xDA {
			continue
		}
		// Entropy-coded data of the scan: runs until the next real marker.
		// 0xFF00 (stuffed byte), restart markers 0xFFD0–D7 and fill bytes 0xFFFF
		// belong to the data.
		scanStart := position
		for position+1 < len(imageData) {
			if imageData[position] == 0xFF {
				next := imageData[position+1]
				if next != 0x00 && next != 0xFF && (next < 0xD0 || next > 0xD7) {
					break
				}
			}
			position++
		}
		result = append(result, imageData[scanStart:position]...)
	}
}

// jpegExifBlock returns the EXIF block (APP1) of a JPEG to read the orientation.
func jpegExifBlock(data []byte) []byte {
	var exifBlock []byte
	_, _ = walkJPEG(data, func(marker byte, _, payload []byte) {
		if exifBlock == nil && marker == 0xE1 && bytes.HasPrefix(payload, []byte("Exif\x00\x00")) {
			exifBlock = payload
		}
	})
	return exifBlock
}

// ---------- GIF ----------

// stripGIF walks the blocks of a GIF file and keeps only what is needed for the
// image and the animation: header, color tables, image descriptors with their
// LZW data, Graphic Control and Plain Text extensions and the loop extensions
// NETSCAPE2.0/ANIMEXTS1.0. Comment extensions, other application extensions
// (XMP is stored as "XMP DataXMP") and anything after the trailer are dropped.
// The image data is copied byte for byte.
func stripGIF(data []byte) ([]byte, error) {
	if len(data) < 13 || !bytes.HasPrefix(data, []byte("GIF87a")) && !bytes.HasPrefix(data, []byte("GIF89a")) {
		return nil, errInvalidStructure
	}
	// 1. Header (6 bytes), logical screen descriptor (7 bytes), global color table
	position := 13 + gifColorTableBytes(data[10])
	if position > len(data) {
		return nil, errInvalidStructure
	}
	result := append(make([]byte, 0, len(data)), data[:position]...)

	// 2. Blocks until the trailer
	for {
		if position >= len(data) {
			// The stream ends cleanly after a block without trailer: close it.
			return append(result, 0x3B), nil
		}
		switch data[position] {
		case 0x3B: // trailer: everything after it is dropped
			return append(result, 0x3B), nil
		case 0x2C: // image descriptor (10 bytes), local color table, LZW code size, data
			if position+10 > len(data) {
				return nil, errInvalidStructure
			}
			blockStart := position
			dataStart := position + 10 + gifColorTableBytes(data[position+9]) + 1
			blockEnd, err := skipGIFSubBlocks(data, dataStart)
			if err != nil {
				return nil, err
			}
			result = append(result, data[blockStart:blockEnd]...)
			position = blockEnd
		case 0x21: // extension: label, then sub-blocks
			if position+2 > len(data) {
				return nil, errInvalidStructure
			}
			blockEnd, err := skipGIFSubBlocks(data, position+2)
			if err != nil {
				return nil, err
			}
			if keepGIFExtension(data[position+1], data[position+2:blockEnd]) {
				result = append(result, data[position:blockEnd]...)
			}
			position = blockEnd
		default:
			return nil, errInvalidStructure
		}
	}
}

// gifColorTableBytes returns the size of the color table announced in a packed
// field (bit 7 = table present, bits 0–2 = size exponent).
func gifColorTableBytes(packedField byte) int {
	if packedField&0x80 == 0 {
		return 0
	}
	return 3 << ((packedField & 0x07) + 1)
}

// skipGIFSubBlocks returns the position after a chain of sub-blocks (each one
// length byte plus data) that ends with an empty block.
func skipGIFSubBlocks(data []byte, position int) (int, error) {
	for {
		if position >= len(data) {
			return 0, errInvalidStructure
		}
		blockSize := int(data[position])
		position += 1 + blockSize
		if blockSize == 0 {
			return position, nil
		}
	}
}

// keepGIFExtension: only extensions that affect the display stay. subBlocks
// starts with the first sub-block (for application extensions the 11-byte
// identifier with its length byte).
func keepGIFExtension(label byte, subBlocks []byte) bool {
	switch label {
	case 0xF9, 0x01: // Graphic Control (frame delay, transparency), Plain Text
		return true
	case 0xFF: // application: only the loop counters of animations
		return bytes.HasPrefix(subBlocks, []byte("\x0bNETSCAPE2.0")) || bytes.HasPrefix(subBlocks, []byte("\x0bANIMEXTS1.0"))
	}
	return false // comments (0xFE) and unknown extensions
}

// ---------- PNG ----------

var pngSignature = []byte("\x89PNG\r\n\x1a\n")

// walkPNG calls visit for each chunk of a PNG file (length, type, data, checksum).
func walkPNG(data []byte, visit func(chunkType string, chunk, payload []byte)) error {
	if !bytes.HasPrefix(data, pngSignature) {
		return errInvalidStructure
	}
	for position := len(pngSignature); position < len(data); {
		if position+12 > len(data) {
			return errInvalidStructure
		}
		payloadLength := int(binary.BigEndian.Uint32(data[position:]))
		chunkEnd := position + 12 + payloadLength
		if payloadLength < 0 || chunkEnd > len(data) {
			return errInvalidStructure
		}
		visit(string(data[position+4:position+8]), data[position:chunkEnd], data[position+8:position+8+payloadLength])
		position = chunkEnd
	}
	return nil
}

// pngDisplayChunks are the chunks the display needs: image, transparency, color information, background and
// animation. Everything else is dropped, also chunks nobody knows: they may carry anything, for example proofs
// of origin (caBX) or the notes of an editor.
var pngDisplayChunks = map[string]bool{
	"IHDR": true, "PLTE": true, "IDAT": true, "IEND": true, "tRNS": true,
	"gAMA": true, "cHRM": true, "sRGB": true, "iCCP": true, "sBIT": true, "cICP": true, "mDCV": true, "cLLI": true,
	"bKGD": true,
	"acTL": true, "fcTL": true, "fdAT": true,
}

// stripPNG keeps only the chunks the display needs; they remain byte-exact.
func stripPNG(data []byte) ([]byte, error) {
	result := append(make([]byte, 0, len(data)), pngSignature...)
	err := walkPNG(data, func(chunkType string, chunk, _ []byte) {
		if pngDisplayChunks[chunkType] {
			result = append(result, chunk...)
		}
	})
	return result, err
}

// pngChunkPayload returns the content of the first chunk of a type (e.g. eXIf).
func pngChunkPayload(data []byte, wantedType string) []byte {
	var found []byte
	_ = walkPNG(data, func(chunkType string, _, payload []byte) {
		if found == nil && chunkType == wantedType {
			found = payload
		}
	})
	return found
}

// ---------- WebP ----------

// walkWebP calls visit for each chunk of a WebP file (RIFF container).
func walkWebP(data []byte, visit func(fourCC string, chunk, payload []byte)) error {
	if len(data) < 12 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return errInvalidStructure
	}
	for position := 12; position < len(data); {
		if position+8 > len(data) {
			return errInvalidStructure
		}
		payloadLength := int(binary.LittleEndian.Uint32(data[position+4:]))
		chunkEnd := position + 8 + payloadLength + payloadLength%2 // chunks are padded to even length
		if payloadLength < 0 || position+8+payloadLength > len(data) {
			return errInvalidStructure
		}
		chunkEnd = min(chunkEnd, len(data))
		visit(string(data[position:position+4]), data[position:chunkEnd], data[position+8:position+8+payloadLength])
		position = chunkEnd
	}
	return nil
}

// webpDisplayChunks are the chunks the display needs besides the header VP8X: image, transparency and color
// profile. EXIF, XMP and unknown chunks are dropped. The chunks of an animation are missing because the
// decoder refuses animated files anyway.
var webpDisplayChunks = map[string]bool{"VP8 ": true, "VP8L": true, "ALPH": true, "ICCP": true}

// stripWebP keeps only the chunks the display needs, clears the flags of the dropped metadata in the
// VP8X header and corrects the total size in the RIFF header.
func stripWebP(data []byte) ([]byte, error) {
	result := append(make([]byte, 0, len(data)), data[:min(12, len(data))]...)
	err := walkWebP(data, func(fourCC string, chunk, _ []byte) {
		switch {
		case fourCC == "VP8X":
			chunkStart := len(result)
			result = append(result, chunk...)
			if len(chunk) > 8 {
				result[chunkStart+8] &^= 0x08 | 0x04 // clear flags "EXIF present" and "XMP present"
			}
		case webpDisplayChunks[fourCC]:
			result = append(result, chunk...)
		}
	})
	if err != nil {
		return nil, err
	}
	binary.LittleEndian.PutUint32(result[4:], uint32(len(result)-8))
	return result, nil
}

// webpChunkPayload returns the content of the first chunk of a type (e.g. EXIF).
func webpChunkPayload(data []byte, wantedFourCC string) []byte {
	var found []byte
	_ = walkWebP(data, func(fourCC string, _, payload []byte) {
		if found == nil && fourCC == wantedFourCC {
			found = payload
		}
	})
	return found
}

// ---------- Orientation ----------

// exifOrientation returns the EXIF orientation value (1–8, 1 = unchanged).
func exifOrientation(data []byte, contentType string) int {
	var tiffData []byte
	switch contentType {
	case "image/jpeg":
		tiffData = jpegExifBlock(data)
	case "image/png":
		tiffData = pngChunkPayload(data, "eXIf")
	case "image/webp":
		tiffData = webpChunkPayload(data, "EXIF")
	}
	return tiffOrientation(bytes.TrimPrefix(tiffData, []byte("Exif\x00\x00")))
}

// tiffOrientation looks up tag 0x0112 (Orientation) in the first directory (IFD)
// of a TIFF block, as EXIF uses it.
func tiffOrientation(tiffData []byte) int {
	if len(tiffData) < 8 {
		return 1
	}
	var byteOrder binary.ByteOrder
	switch string(tiffData[:2]) {
	case "II":
		byteOrder = binary.LittleEndian
	case "MM":
		byteOrder = binary.BigEndian
	default:
		return 1
	}
	if byteOrder.Uint16(tiffData[2:]) != 42 { // identifier of every TIFF file
		return 1
	}
	firstDirectoryOffset := int(byteOrder.Uint32(tiffData[4:]))
	if firstDirectoryOffset < 8 || firstDirectoryOffset+2 > len(tiffData) {
		return 1
	}
	entryCount := int(byteOrder.Uint16(tiffData[firstDirectoryOffset:]))
	for entryIndex := range entryCount {
		entryOffset := firstDirectoryOffset + 2 + entryIndex*12
		if entryOffset+12 > len(tiffData) {
			break
		}
		if byteOrder.Uint16(tiffData[entryOffset:]) == 0x0112 {
			if orientation := int(byteOrder.Uint16(tiffData[entryOffset+8:])); orientation >= 1 && orientation <= 8 {
				return orientation
			}
			return 1
		}
	}
	return 1
}
