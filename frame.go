package main

import (
	"image"
	"image/draw"
)

func framePixels(img image.Image) ([]byte, int, int) {
	if img == nil {
		return nil, 0, 0
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 1 || h < 1 {
		return nil, 0, 0
	}
	frame := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(frame, frame.Bounds(), img, b.Min, draw.Src)
	for i := 0; i < len(frame.Pix); i += 4 {
		frame.Pix[i], frame.Pix[i+2] = frame.Pix[i+2], frame.Pix[i]
		frame.Pix[i+3] = 0
	}
	return frame.Pix, w, h
}

func fitFrame(w, h, iw, ih int) (int, int) {
	if int64(w)*int64(ih) <= int64(h)*int64(iw) {
		return w, max(1, int(int64(w)*int64(ih)/int64(iw)))
	}
	return max(1, int(int64(h)*int64(iw)/int64(ih))), h
}
