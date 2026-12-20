package main

import (
	_ "embed"
	"image"
	"image/color"
	"math"

	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

const (
	labelText = "PROXY"

	// Print images carry a bleed margin around the card: 36px on each side of 816x1110.
	bleedX, bleedY = 36.0 / 816, 36.0 / 1110
)

// Positions are in pixels of a trimmed 745x1040 card.
const cardWidth, cardHeight, labelPad = 745.0, 1040.0, 6.0

type labelSpot struct{ left, top, height, fontSize float64 }

var (
	// where "The List" symbol sits, in the bottom left corner
	cornerSpot = labelSpot{left: 18, top: 983, height: 20, fontSize: 17}
	// above the artist line, which on these cards starts at the left edge
	above1993Spot = labelSpot{left: 38, top: 936, height: 20, fontSize: 17}
	// Alpha and Beta print the artist line higher than later 1993 frame sets
	aboveAlphaSpot = labelSpot{left: 38, top: 920, height: 20, fontSize: 17}
	// future frames: the box rests on the bottom border
	futureSpot = labelSpot{left: 18, top: 985, height: 20, fontSize: 17}
	// above the artist and set lines, for frames that print those in that corner
	above2003Spot = labelSpot{left: 62, top: 935, height: 20, fontSize: 17}
	above2015Spot = labelSpot{left: 48, top: 952, height: 20, fontSize: 17}
)

// alphaBetaFrame stands in for Scryfall's "1993" on Alpha and Beta cards.
const alphaBetaFrame = "1993-alpha-beta"

// spotFor picks a position from a Scryfall frame name: 1993, 1997, 2003, 2015 or future.
func spotFor(frame string) labelSpot {
	switch frame {
	case alphaBetaFrame:
		return aboveAlphaSpot
	case "1993":
		return above1993Spot
	case "2003":
		return above2003Spot
	case "2015":
		return above2015Spot
	case "future":
		return futureSpot
	}
	return cornerSpot
}

// Montserrat (SIL Open Font License, see fonts/OFL.txt) resembles the set code type on 2015 frames.
//
//go:embed fonts/Montserrat-SemiBold.ttf
var labelFontData []byte

var labelFont, _ = opentype.Parse(labelFontData) // embedded font, known to parse

// cardArea returns the part of an image that remains after the bleed, if any, is trimmed off.
func cardArea(bounds image.Rectangle) (x, y, width, height float64) {
	x, y = float64(bounds.Min.X), float64(bounds.Min.Y)
	width, height = float64(bounds.Dx()), float64(bounds.Dy())
	if !isTrimmed(bounds) {
		x, y = x+width*bleedX, y+height*bleedY
		width, height = width*(1-2*bleedX), height*(1-2*bleedY)
	}
	return
}

// addProxyLabel draws a black box reading PROXY near the card's bottom left corner.
func addProxyLabel(img draw.Image, frame string) error {
	return drawLabel(img, spotFor(frame))
}

func drawLabel(img draw.Image, spot labelSpot) error {
	x, y, width, height := cardArea(img.Bounds())
	scaleX, scaleY := width/cardWidth, height/cardHeight

	face, err := opentype.NewFace(labelFont, &opentype.FaceOptions{Size: spot.fontSize * scaleY, DPI: 72})
	if err != nil {
		return err
	}
	defer face.Close()
	textWidth := font.MeasureString(face, labelText)

	left, top := int(math.Round(x+spot.left*scaleX)), int(math.Round(y+spot.top*scaleY))
	pad := int(math.Round(labelPad * scaleX))
	box := image.Rect(left, top, left+textWidth.Ceil()+2*pad, top+int(math.Round(spot.height*scaleY)))
	draw.Draw(img, box, image.NewUniform(color.Black), image.Point{}, draw.Src)

	// centre the capitals vertically
	capHeight := face.Metrics().CapHeight
	baseline := fixed.I(box.Min.Y) + (fixed.I(box.Dy())+capHeight)/2
	drawer := font.Drawer{
		Dst:  img,
		Src:  image.NewUniform(color.White),
		Face: face,
		Dot:  fixed.Point26_6{X: fixed.I(box.Min.X + pad), Y: baseline},
	}
	drawer.DrawString(labelText)
	return nil
}
