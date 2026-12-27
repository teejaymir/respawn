// Image processing: check, remove metadata, rotate, downscale, encode.

package media

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/draw"
	_ "image/gif" // register decoder
	"image/jpeg"
	"image/png"
	"io"
	"net/http"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // register decoder

	"respawn/internal/messages"
	"respawn/web"
)

const (
	FaviconSize   = 512        // edge length of the favicon (tab, home screen and the icon of the installed app)
	WebSize       = 1920       // longest side of the web view
	ThumbnailSize = 480        // longest side of the thumbnail
	maxPixels     = 60_000_000 // protection against "decompression bombs" (tiny file, huge image)
	maxSideLength = 65_535     // longest side in pixels: scaling needs memory per row, so a narrow strip costs gigabytes
)

// Errors with a message for the user (see web.Renderer.Fail).
var (
	errUnsupportedType = &web.UserError{Status: http.StatusUnsupportedMediaType, Message: messages.Text("media.type_unsupported")}
	errUnreadable      = &web.UserError{Status: http.StatusUnprocessableEntity, Message: messages.Text("media.image_unreadable")}
	errTooManyPixels   = &web.UserError{Status: http.StatusUnprocessableEntity, Message: messages.Text("media.too_many_pixels")}
)

// encodedImage is a finished encoded variant of an image.
type encodedImage struct {
	Data          []byte
	ContentType   string
	Width, Height int
}

// processedImage is a processed image: all three variants without metadata.
type processedImage struct {
	Original  encodedImage
	Web       encodedImage
	Thumbnail encodedImage
	SHA256    string // checksum of the original
}

// decodeUpload checks type and size of an uploaded image and decodes it.
// The dimensions are read from the file header before decoding, so that a
// huge image is not even loaded into memory; a JPEG may only have maxJPEGScans scans.
func decodeUpload(data []byte) (decoded image.Image, contentType string, config image.Config, err error) {
	contentType = http.DetectContentType(data)
	if !allowedContentTypes[contentType] {
		return nil, "", config, errUnsupportedType
	}
	// Both readings get the same bytes: a broken JPEG can show one size in the raw file and another without
	// its metadata, and the check would not apply to what the decoder allocates memory for
	newSource := func() io.Reader {
		if contentType == "image/jpeg" {
			return newJPEGSource(data)
		}
		return bytes.NewReader(data)
	}
	config, _, err = image.DecodeConfig(newSource())
	if err != nil {
		return nil, "", config, errUnreadable
	}
	if config.Width <= 0 || config.Height <= 0 || config.Width > maxSideLength || config.Height > maxSideLength ||
		config.Width*config.Height > maxPixels {
		return nil, "", config, errTooManyPixels
	}
	decoded, _, err = image.Decode(newSource())
	if err != nil {
		return nil, "", config, errUnreadable
	}
	return decoded, contentType, config, nil
}

// processUpload checks an uploaded image and creates original, web view and
// thumbnail – all without EXIF/XMP/IPTC. The original is cleaned up losslessly;
// only if EXIF says it must be rotated is it re-encoded.
func processUpload(data []byte) (processedImage, error) {
	decoded, contentType, config, err := decodeUpload(data)
	if err != nil {
		return processedImage{}, err
	}

	// Screenshots & graphics (PNG/GIF) or images with transparency → PNG, photos → JPEG
	encodeAsPNG := contentType == "image/png" || contentType == "image/gif" || !isOpaque(decoded)

	var result processedImage
	orientation := exifOrientation(data, contentType)
	if orientation > 1 {
		decoded = applyOrientation(toNRGBA(decoded), orientation)
		if result.Original, err = encodeImage(decoded, encodeAsPNG, originalEncoding); err != nil {
			return processedImage{}, err
		}
	} else {
		stripped, err := stripMetadata(data, contentType)
		if err != nil {
			// Unusual structure: re-encode to be safe instead of risking metadata
			if stripped, contentType, err = encodeToBytes(decoded, encodeAsPNG, originalEncoding); err != nil {
				return processedImage{}, err
			}
		}
		result.Original = encodedImage{Data: stripped, ContentType: contentType, Width: config.Width, Height: config.Height}
	}

	if contentType == "image/gif" {
		result.Web = result.Original // keep the animation (metadata already stripped)
	} else if result.Web, err = encodeImage(scaleDownToFit(decoded, WebSize), encodeAsPNG, webEncoding); err != nil {
		return processedImage{}, err
	}
	if result.Thumbnail, err = encodeImage(scaleDownToFit(decoded, ThumbnailSize), encodeAsPNG, thumbnailEncoding); err != nil {
		return processedImage{}, err
	}

	result.SHA256 = sha256Hex(result.Original.Data)
	return result, nil
}

// processFavicon turns an image into a favicon: correctly rotated, centered,
// cropped to a square, scaled to FaviconSize and encoded as PNG
// (keeps transparency, contains no metadata).
func processFavicon(data []byte) (encodedImage, error) {
	decoded, contentType, _, err := decodeUpload(data)
	if err != nil {
		return encodedImage{}, err
	}

	source := toNRGBA(decoded)
	if orientation := exifOrientation(data, contentType); orientation > 1 {
		source = applyOrientation(source, orientation)
	}
	return encodeImage(cropToSquareAndScale(source, FaviconSize), true, iconEncoding)
}

// cropToSquareAndScale cuts the centred square (edge = the shorter side) out of an image and
// scales it to edgeLength × edgeLength pixels; transparency is kept.
func cropToSquareAndScale(source *image.NRGBA, edgeLength int) *image.NRGBA {
	width, height := source.Rect.Dx(), source.Rect.Dy()
	side := min(width, height)
	left, top := source.Rect.Min.X+(width-side)/2, source.Rect.Min.Y+(height-side)/2
	square := source.SubImage(image.Rect(left, top, left+side, top+side))

	scaled := image.NewNRGBA(image.Rect(0, 0, edgeLength, edgeLength))
	xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), square, square.Bounds(), xdraw.Src, nil)
	return scaled
}

// stripMetadata removes metadata losslessly depending on the format (see exif.go).
func stripMetadata(data []byte, contentType string) ([]byte, error) {
	switch contentType {
	case "image/jpeg":
		return stripJPEG(data)
	case "image/png":
		return stripPNG(data)
	case "image/webp":
		return stripWebP(data)
	case "image/gif":
		return stripGIF(data)
	default:
		return nil, errInvalidStructure // unknown type: re-encode to be safe
	}
}

// encoding says how thoroughly an image is compressed, as PNG or as JPEG.
type encoding struct {
	pngLevel    png.CompressionLevel
	jpegQuality int
}

// The originals have up to maxPixels pixels, and the best compression of a PNG would keep a processing slot
// busy for more than a minute there. The other sizes are small, and every page view loads them.
var (
	originalEncoding  = encoding{png.DefaultCompression, 95}
	webEncoding       = encoding{png.BestCompression, 85}
	thumbnailEncoding = encoding{png.BestCompression, 80}
	iconEncoding      = encoding{pngLevel: png.BestCompression} // always PNG
)

// encodeImage encodes an image as JPEG (photos) or PNG (graphics, transparency).
func encodeImage(source image.Image, asPNG bool, options encoding) (encodedImage, error) {
	data, contentType, err := encodeToBytes(source, asPNG, options)
	bounds := source.Bounds()
	return encodedImage{Data: data, ContentType: contentType, Width: bounds.Dx(), Height: bounds.Dy()}, err
}

// encodeToBytes re-encodes – the Go encoders write no metadata whatsoever.
func encodeToBytes(source image.Image, asPNG bool, options encoding) ([]byte, string, error) {
	var buffer bytes.Buffer
	if asPNG {
		encoder := png.Encoder{CompressionLevel: options.pngLevel}
		err := encoder.Encode(&buffer, source)
		return buffer.Bytes(), "image/png", err
	}
	err := jpeg.Encode(&buffer, source, &jpeg.Options{Quality: options.jpegQuality})
	return buffer.Bytes(), "image/jpeg", err
}

// sha256Hex returns the SHA-256 checksum as hex text.
func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// isOpaque reports whether an image has no transparent pixels (then JPEG is possible).
func isOpaque(source image.Image) bool {
	opaqueChecker, canCheck := source.(interface{ Opaque() bool })
	return canCheck && opaqueChecker.Opaque()
}

// fitWithin calculates the dimensions if the longest side should be at most limit.
func fitWithin(width, height, limit int) (int, int) {
	if width <= limit && height <= limit {
		return width, height
	}
	if width >= height {
		return limit, max(1, height*limit/width)
	}
	return max(1, width*limit/height), limit
}

// scaleDownToFit scales down proportionally (never up) with a high-quality filter.
func scaleDownToFit(source image.Image, limit int) image.Image {
	bounds := source.Bounds()
	width, height := fitWithin(bounds.Dx(), bounds.Dy(), limit)
	if width == bounds.Dx() && height == bounds.Dy() {
		return source
	}
	scaled := image.NewNRGBA(image.Rect(0, 0, width, height))
	xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), source, bounds, xdraw.Src, nil)
	return scaled
}

// toNRGBA converts an image into a uniform pixel format so that
// applyOrientation can rotate directly in memory.
func toNRGBA(source image.Image) *image.NRGBA {
	bounds := source.Bounds()
	converted := image.NewNRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(converted, converted.Bounds(), source, bounds.Min, draw.Src)
	return converted
}

// applyOrientation rotates/mirrors the pixels according to the EXIF orientation (2–8),
// so that the image is also displayed the right way round without EXIF.
func applyOrientation(source *image.NRGBA, orientation int) *image.NRGBA {
	width, height := source.Rect.Dx(), source.Rect.Dy()
	targetWidth, targetHeight := width, height
	if orientation >= 5 { // 5–8 swap width and height
		targetWidth, targetHeight = height, width
	}
	target := image.NewNRGBA(image.Rect(0, 0, targetWidth, targetHeight))
	for y := range height {
		for x := range width {
			var targetX, targetY int
			switch orientation {
			case 2: // mirrored horizontally
				targetX, targetY = width-1-x, y
			case 3: // 180°
				targetX, targetY = width-1-x, height-1-y
			case 4: // mirrored vertically
				targetX, targetY = x, height-1-y
			case 5: // transposed
				targetX, targetY = y, x
			case 6: // 90° clockwise
				targetX, targetY = height-1-y, x
			case 7: // transverse
				targetX, targetY = height-1-y, width-1-x
			case 8: // 90° counterclockwise
				targetX, targetY = y, width-1-x
			default:
				return source
			}
			sourceOffset := y*source.Stride + x*4
			targetOffset := targetY*target.Stride + targetX*4
			copy(target.Pix[targetOffset:targetOffset+4], source.Pix[sourceOffset:sourceOffset+4])
		}
	}
	return target
}
