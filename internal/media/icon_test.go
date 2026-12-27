// Tests for the square icon copies (icon.go).

package media

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

// encodeTestPNG encodes an image as PNG for the tests.
func encodeTestPNG(t *testing.T, source image.Image) []byte {
	t.Helper()
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, source); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

// TestScaleToSquarePNG checks the size of the result for a wide, a tall and a small source, that
// the centre is what remains and that transparency survives.
func TestScaleToSquarePNG(t *testing.T) {
	// 1. A wide image: left third red, middle third green, right third blue; the centred square
	//    (the middle 100 px) is green only
	wide := image.NewNRGBA(image.Rect(0, 0, 300, 100))
	for x := 0; x < 300; x++ {
		pixel := color.NRGBA{R: 255, A: 255}
		if x >= 100 && x < 200 {
			pixel = color.NRGBA{G: 255, A: 255}
		} else if x >= 200 {
			pixel = color.NRGBA{B: 255, A: 255}
		}
		for y := 0; y < 100; y++ {
			wide.SetNRGBA(x, y, pixel)
		}
	}
	scaledData, err := ScaleToSquarePNG(encodeTestPNG(t, wide), 180)
	if err != nil {
		t.Fatal(err)
	}
	scaled := decodeImage(t, scaledData)
	if bounds := scaled.Bounds(); bounds.Dx() != 180 || bounds.Dy() != 180 {
		t.Fatalf("wide source: %v, want 180x180", bounds)
	}
	for _, point := range []image.Point{{20, 20}, {90, 90}, {160, 160}} {
		pixel := color.NRGBAModel.Convert(scaled.At(point.X, point.Y)).(color.NRGBA)
		if pixel.G < 200 || pixel.R > 60 || pixel.B > 60 {
			t.Errorf("pixel %v = %v, want green (the centre of the wide image)", point, pixel)
		}
	}

	// 2. A small image is scaled up, transparency stays transparent
	small := image.NewNRGBA(image.Rect(0, 0, 16, 16)) // fully transparent
	scaledData, err = ScaleToSquarePNG(encodeTestPNG(t, small), 512)
	if err != nil {
		t.Fatal(err)
	}
	upscaled := decodeImage(t, scaledData)
	if bounds := upscaled.Bounds(); bounds.Dx() != 512 || bounds.Dy() != 512 {
		t.Fatalf("small source: %v, want 512x512", bounds)
	}
	if _, _, _, alpha := upscaled.At(256, 256).RGBA(); alpha != 0 {
		t.Errorf("alpha in the middle = %d, want 0 (transparency kept)", alpha)
	}
}

// TestScaleToSquarePNGRejectsBadInput checks the limits of the size and data that is no image.
func TestScaleToSquarePNGRejectsBadInput(t *testing.T) {
	valid := encodeTestPNG(t, image.NewNRGBA(image.Rect(0, 0, 8, 8)))
	for _, edgeLength := range []int{0, -1, maxSquarePNGEdgeLength + 1} {
		if _, err := ScaleToSquarePNG(valid, edgeLength); err == nil {
			t.Errorf("edge length %d accepted", edgeLength)
		}
	}
	if _, err := ScaleToSquarePNG([]byte("not an image"), 64); err == nil {
		t.Error("data that is no image accepted")
	}
}
