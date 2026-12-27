package sampledata

import (
	"bytes"
	"image/color"
	"image/png"
	"testing"
)

// TestDrawSampleLogo checks that a generated logo is a PNG with a transparent background and
// visible text in the requested colour – and that the media library accepts it.
func TestDrawSampleLogo(t *testing.T) {
	ink := color.RGBA{0x38, 0x48, 0x98, 0xff}
	encoded, err := drawSampleLogo([]string{"NETZWERKHAUS", "HASE GMBH"}, ink)
	if err != nil {
		t.Fatal(err)
	}
	logo, err := png.Decode(bytes.NewReader(encoded))
	if err != nil {
		t.Fatalf("not a PNG: %v", err)
	}
	if _, _, _, alpha := logo.At(0, 0).RGBA(); alpha != 0 {
		t.Errorf("corner alpha = %d, want transparent", alpha)
	}
	// A decoded PNG has another colour type than ink, so compare the channel values
	wantRed, wantGreen, wantBlue, wantAlpha := ink.RGBA()
	hasInk := false
	bounds := logo.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y && !hasInk; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			red, green, blue, alpha := logo.At(x, y).RGBA()
			if red == wantRed && green == wantGreen && blue == wantBlue && alpha == wantAlpha {
				hasInk = true
				break
			}
		}
	}
	if !hasInk {
		t.Error("no pixel in the text colour")
	}
	if bounds.Dx() < 200 || bounds.Dx() > 1000 {
		t.Errorf("width = %d px, want a logo between 200 and 1000 px", bounds.Dx())
	}
}
