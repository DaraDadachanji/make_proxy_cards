package main

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/image/draw"
)

const (
	maxCards         = 612
	maxDPI           = 800
	cardHeightInches = 1110.0 / 300
)

// Order holds one card ID (a local path or Google Drive ID) per slot for each face.
type Order struct {
	Quantity      int
	Stock         string
	Foil          bool
	Fronts, Backs []string
}

type xmlCard struct {
	ID    string `xml:"id"`
	Slots string `xml:"slots"`
}

type xmlOrder struct {
	Quantity int       `xml:"details>quantity"`
	Stock    string    `xml:"details>stock"`
	Foil     string    `xml:"details>foil"`
	Fronts   []xmlCard `xml:"fronts>card"`
	Backs    []xmlCard `xml:"backs>card"`
	Cardback string    `xml:"cardback"`
}

func cleanID(id string) string { return strings.Trim(id, " \"\n\r\t") }

func fillSlots(face, fill string, cards []xmlCard, quantity int) ([]string, error) {
	slots := make([]string, quantity)
	for i := range slots {
		slots[i] = fill
	}
	for _, card := range cards {
		for _, field := range strings.Split(strings.Trim(card.Slots, "[] \n\r\t"), ",") {
			if strings.TrimSpace(field) == "" {
				continue
			}
			slot, err := strconv.Atoi(strings.TrimSpace(field))
			if err != nil || slot < 0 || slot >= quantity {
				return nil, fmt.Errorf("slot %q in %s is outside the order's quantity of %d", field, face, quantity)
			}
			slots[slot] = cleanID(card.ID)
		}
	}
	var empty []int
	for i, id := range slots {
		if id == "" {
			empty = append(empty, i)
		}
	}
	if empty != nil {
		return nil, fmt.Errorf("no image for %s slots %v", face, empty)
	}
	return slots, nil
}

func parseOrder(data []byte) (Order, error) {
	var x xmlOrder
	if err := xml.Unmarshal(data, &x); err != nil {
		return Order{}, err
	}
	if x.Quantity < 1 || x.Quantity > maxCards {
		return Order{}, fmt.Errorf("quantity must be between 1 and %d, not %d", maxCards, x.Quantity)
	}
	order := Order{Quantity: x.Quantity, Stock: x.Stock, Foil: strings.EqualFold(strings.TrimSpace(x.Foil), "true")}
	if strings.TrimSpace(order.Stock) == "" {
		order.Stock = "(S30) Standard Smooth"
	}
	var err error
	if order.Fronts, err = fillSlots("fronts", "", x.Fronts, x.Quantity); err != nil {
		return Order{}, err
	}
	order.Backs, err = fillSlots("backs", cleanID(x.Cardback), x.Backs, x.Quantity)
	return order, err
}

var driveID = regexp.MustCompile(`^[\w-]{20,}$`)

// fetchImage returns a local path for a card ID, downloading Google Drive images into cache.
func fetchImage(id, cache string) (string, error) {
	if info, err := os.Stat(id); err == nil && info.Mode().IsRegular() {
		return id, nil
	}
	if !driveID.MatchString(id) {
		return "", fmt.Errorf("not a local file or a Google Drive ID: %q", id)
	}
	for _, ext := range []string{".png", ".jpg"} {
		if path := filepath.Join(cache, id+ext); fileExists(path) {
			return path, nil
		}
	}
	client := http.Client{Timeout: requestTimeout}
	response, err := client.Get("https://drive.usercontent.google.com/download?export=download&confirm=t&id=" + id)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	kind, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if response.StatusCode != http.StatusOK || !strings.HasPrefix(kind, "image/") {
		return "", fmt.Errorf("could not download Google Drive image %s (HTTP %d)", id, response.StatusCode)
	}
	data, err := io.ReadAll(response.Body)
	if err != nil {
		return "", err
	}
	ext := ".png"
	if kind == "image/jpeg" {
		ext = ".jpg"
	}
	if err := os.MkdirAll(cache, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(cache, id+ext)
	if err := os.WriteFile(path+".partial", data, 0o644); err != nil {
		return "", err
	}
	return path, os.Rename(path+".partial", path)
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// cardImage is what goes on one side of a card.
type cardImage struct {
	path  string
	label bool   // add the PROXY box
	frame string // Scryfall frame name, if known
}

// prepareImage reads an image, then adds a bleed margin if it lacks one, downscales it if it is above
// maxDPI, and labels it if asked. It returns the contents and MIME type.
func prepareImage(card cardImage) ([]byte, string, error) {
	data, err := os.ReadFile(card.path)
	if err != nil {
		return nil, "", err
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w (only PNG and JPEG are supported)", card.path, err)
	}
	maxHeight := int(math.Round(maxDPI * cardHeightInches))
	trimmed := isTrimmed(image.Rect(0, 0, config.Width, config.Height))
	if config.Height <= maxHeight*101/100 && !trimmed && !card.label {
		return data, "image/" + format, nil // unchanged, so no quality is lost to re-encoding
	}
	source, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", card.path, err)
	}
	if trimmed {
		source = addBleed(source)
	}
	width, height := source.Bounds().Dx(), source.Bounds().Dy()
	if height > maxHeight*101/100 {
		width, height = int(math.Round(float64(width)*float64(maxHeight)/float64(height))), maxHeight
	}
	result := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.CatmullRom.Scale(result, result.Bounds(), source, source.Bounds(), draw.Src, nil)
	if card.frame == alphaBetaFrame {
		fillFrameCorners(result)
	}
	if card.label {
		if err := addProxyLabel(result, card.frame); err != nil {
			return nil, "", err
		}
	}
	var buffer bytes.Buffer
	if format == "jpeg" {
		err = jpeg.Encode(&buffer, result, &jpeg.Options{Quality: 95})
	} else {
		err = png.Encode(&buffer, result)
	}
	return buffer.Bytes(), "image/" + format, err
}
