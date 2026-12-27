// Square PNG copies of a stored image in any size – the icons of the installed app (internal/webapp),
// which must exist in fixed sizes (180, 192, 512 px) whatever size the chosen favicon has.

package media

import (
	"bytes"
	"context"
	"errors"
	"image"
	"io"
)

// maxSquarePNGEdgeLength limits the size ScaleToSquarePNG creates; larger requests are a mistake of the caller.
const maxSquarePNGEdgeLength = 1024

// maxIconSourceBytes limits how much of a stored file SquarePNG reads. The files were checked and
// re-encoded at upload; the limit only keeps a damaged file from filling the memory.
const maxIconSourceBytes = 64 << 20

// SquarePNG returns the image with the given ID as a PNG of edgeLength × edgeLength pixels (see
// ScaleToSquarePNG). A favicon is read from its only file; any other image from its web view, which
// is the largest copy without the weight of the original. ErrNotFound if there is no such image.
func (library *Library) SquarePNG(ctx context.Context, id string, edgeLength int) ([]byte, error) {
	// 1. Find the file to read
	info, err := library.GetFileInfo(ctx, id)
	if err != nil {
		return nil, err
	}

	// 2. Read it (bounded) and scale
	file, err := library.OpenFile(info, info.StoredVariant(VariantWeb))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	imageData, err := io.ReadAll(io.LimitReader(file, maxIconSourceBytes))
	if err != nil {
		return nil, err
	}
	return ScaleToSquarePNG(imageData, edgeLength)
}

// ScaleToSquarePNG decodes an image (PNG, JPEG, GIF or WebP – the formats the library stores) and
// returns the centred square of it, scaled up or down to edgeLength × edgeLength pixels, as PNG;
// transparency is kept. Only for images the server stored itself (uploads are checked by
// ParseUploads and re-encoded), not for data from outside.
func ScaleToSquarePNG(imageData []byte, edgeLength int) ([]byte, error) {
	if edgeLength < 1 || edgeLength > maxSquarePNGEdgeLength {
		return nil, errors.New("square PNG: edge length out of range")
	}
	source, _, err := image.Decode(bytes.NewReader(imageData))
	if err != nil {
		return nil, err
	}
	encoded, err := encodeImage(cropToSquareAndScale(toNRGBA(source), edgeLength), true, iconEncoding)
	return encoded.Data, err
}
