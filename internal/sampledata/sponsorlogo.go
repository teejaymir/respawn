// Generated logos for the sample sponsors: a wordmark in a pixel font on a transparent
// background, like many real logos (dark on transparent – so the light logo tile of the sponsor
// sidebar has something to do).

package sampledata

import (
	"bytes"
	"image"
	"image/color"
	"image/png"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

const (
	// sampleLogoScale enlarges the 7×13 pixel font; nearest neighbour keeps it crisp-edged.
	sampleLogoScale = 4
	// sampleLogoPadding is the empty margin around the text, in pixels of the small image.
	sampleLogoPadding = 4
	// sampleLogoLineHeight is the distance between two text lines, in pixels of the small image.
	sampleLogoLineHeight = 16
)

// drawSampleLogo draws the lines of text centred, in the colour ink on a transparent background,
// and returns the image as PNG. The pixel font (basicfont) has only ASCII characters.
func drawSampleLogo(lines []string, ink color.RGBA) ([]byte, error) {
	face := basicfont.Face7x13

	// 1. Size the small image by the widest line
	widestLine := 0
	for _, line := range lines {
		if width := font.MeasureString(face, line).Ceil(); width > widestLine {
			widestLine = width
		}
	}
	small := image.NewRGBA(image.Rect(0, 0, widestLine+2*sampleLogoPadding, len(lines)*sampleLogoLineHeight+2*sampleLogoPadding))

	// 2. Write every line centred; Dot is the baseline of the text
	drawer := &font.Drawer{Dst: small, Src: image.NewUniform(ink), Face: face}
	for lineIndex, line := range lines {
		lineWidth := font.MeasureString(face, line).Ceil()
		drawer.Dot = fixed.P(
			(small.Bounds().Dx()-lineWidth)/2,
			sampleLogoPadding+lineIndex*sampleLogoLineHeight+face.Ascent,
		)
		drawer.DrawString(line)
	}

	// 3. Enlarge and encode
	large := image.NewRGBA(image.Rect(0, 0, small.Bounds().Dx()*sampleLogoScale, small.Bounds().Dy()*sampleLogoScale))
	xdraw.NearestNeighbor.Scale(large, large.Bounds(), small, small.Bounds(), xdraw.Over, nil)
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, large); err != nil {
		return nil, err
	}
	return encoded.Bytes(), nil
}
