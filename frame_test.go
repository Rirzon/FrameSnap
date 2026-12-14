package main

import (
	"bytes"
	"image"
	"image/color"
	"testing"
)

func TestFramePixels(t *testing.T) {
	im := image.NewNRGBA(image.Rect(10, 20, 12, 21))
	im.SetNRGBA(10, 20, color.NRGBA{R: 255, G: 30, B: 60, A: 255})
	im.SetNRGBA(11, 20, color.NRGBA{R: 255, A: 0})
	p, w, h := framePixels(im)
	if w != 2 || h != 1 || !bytes.Equal(p, []byte{60, 30, 255, 0, 0, 0, 0, 0}) {
		t.Fatal(p, w, h)
	}
}
func TestFitFrame(t *testing.T) {
	for _, c := range [][6]int{{1920, 1080, 1920, 1080, 1920, 1080}, {2560, 1440, 2560, 1440, 2560, 1440}, {1920, 1080, 2560, 1440, 1920, 1080}, {1920, 1080, 1920, 1200, 1728, 1080}, {100, 100, 16, 9, 100, 56}, {1, 1, 1000, 1, 1, 1}} {
		w, h := fitFrame(c[0], c[1], c[2], c[3])
		if w != c[4] || h != c[5] {
			t.Fatal(c, w, h)
		}
	}
}
