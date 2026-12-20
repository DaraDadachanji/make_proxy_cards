package main

import (
	"image"
	"image/color"
	"math"
	"slices"

	"golang.org/x/image/draw"
)

// isTrimmed reports whether an image shows just the 63x88mm card (0.716) rather than
// having a bleed margin around it (about 0.735).
func isTrimmed(bounds image.Rectangle) bool {
	return float64(bounds.Dx())/float64(bounds.Dy()) <= 0.725
}

// addBleed surrounds a trimmed card with a margin of its border colour, which also fills the
// transparent rounded corners. Cards without a plain border will show a seam.
func addBleed(source image.Image) *image.RGBA {
	width, height := source.Bounds().Dx(), source.Bounds().Dy()
	card := image.NewNRGBA(image.Rect(0, 0, width, height))
	draw.Draw(card, card.Bounds(), source, source.Bounds().Min, draw.Src)

	// distances below are in pixels of a 745 wide card
	scaled := func(pixels float64) int { return max(1, int(math.Round(pixels*float64(width)/745))) }
	border := borderColour(card, scaled(3), scaled(60))
	// shrink the opaque area a little to drop the light fringe that scans have around the corners
	erodeAlpha(card, scaled(2))

	bleed := int(math.Round(float64(width) * 36 / 744))
	result := image.NewRGBA(image.Rect(0, 0, width+2*bleed, height+2*bleed))
	draw.Draw(result, result.Bounds(), image.NewUniform(border), image.Point{}, draw.Src)
	draw.Draw(result, card.Bounds().Add(image.Pt(bleed, bleed)), card, image.Point{}, draw.Over)
	return result
}

// borderColour is the median colour just inside the four edges, away from the corners.
func borderColour(card *image.NRGBA, depth, corner int) color.NRGBA {
	width, height := card.Bounds().Dx(), card.Bounds().Dy()
	var channels [3][]uint8
	sample := func(x, y int) {
		c := card.NRGBAAt(x, y)
		for i, v := range []uint8{c.R, c.G, c.B} {
			channels[i] = append(channels[i], v)
		}
	}
	for x := corner; x < width-corner; x++ {
		sample(x, depth)
		sample(x, height-1-depth)
	}
	for y := corner; y < height-corner; y++ {
		sample(depth, y)
		sample(width-1-depth, y)
	}
	median := func(values []uint8) uint8 {
		if len(values) == 0 {
			return 0
		}
		slices.Sort(values)
		return values[len(values)/2]
	}
	return color.NRGBA{median(channels[0]), median(channels[1]), median(channels[2]), 255}
}

// erodeAlpha gives each pixel the lowest alpha found within radius of it, horizontally then vertically.
func erodeAlpha(card *image.NRGBA, radius int) {
	width, height := card.Bounds().Dx(), card.Bounds().Dy()
	for _, pass := range []struct{ lines, length, lineStep, step int }{
		{height, width, card.Stride, 4},
		{width, height, 4, card.Stride},
	} {
		before := make([]uint8, pass.length)
		for line := range pass.lines {
			start := line*pass.lineStep + 3
			for i := range before {
				before[i] = card.Pix[start+i*pass.step]
			}
			for i := range before {
				card.Pix[start+i*pass.step] = slices.Min(before[max(0, i-radius):min(len(before), i+radius+1)])
			}
		}
	}
}

// fillFrameCorners paints border colour over the pale specks that Alpha and Beta scans have where
// the coloured frame meets the black border. It expects a card with its bleed margin.
func fillFrameCorners(card *image.RGBA) {
	x0, y0, width, height := cardArea(card.Bounds())
	// positions and size are in pixels of a 745x1040 card
	const left, top, right, bottom, size = 23.0, 31.0, 722.0, 1009.0, 10.0
	sx, sy := width/cardWidth, height/cardHeight
	border := card.RGBAAt(0, 0)
	for y := range card.Bounds().Dy() {
		for x := range card.Bounds().Dx() {
			px, py := (float64(x)+0.5-x0)/sx, (float64(y)+0.5-y0)/sy
			fromSide, fromEnd := min(px-left, right-px), min(py-top, bottom-py)
			if fromSide >= 0 && fromEnd >= 0 && fromSide+fromEnd < size {
				card.SetRGBA(x, y, border)
			}
		}
	}
}
