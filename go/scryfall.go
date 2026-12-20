package main

// Card data and images come from Scryfall: https://scryfall.com/docs/api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

type imageURIs struct {
	PNG string `json:"png"`
}

type scryfallCard struct {
	Name         string     `json:"name"`
	Set          string     `json:"set"`
	Number       string     `json:"collector_number"`
	Frame        string     `json:"frame"`
	FrameEffects []string   `json:"frame_effects"`
	Border       string     `json:"border_color"`
	FullArt      bool       `json:"full_art"`
	Images       *imageURIs `json:"image_uris"`
	Faces        []struct {
		Name   string     `json:"name"`
		Images *imageURIs `json:"image_uris"`
	} `json:"card_faces"`
}

// imageURLs returns one URL, or two for a card printed on both sides.
func (c scryfallCard) imageURLs() ([]string, error) {
	if c.Images != nil {
		return []string{c.Images.PNG}, nil
	}
	var urls []string
	for _, face := range c.Faces {
		if face.Images != nil {
			urls = append(urls, face.Images.PNG)
		}
	}
	if len(urls) == 0 || len(urls) > 2 {
		return nil, fmt.Errorf("Scryfall has no usable image of %s", c.Name)
	}
	return urls, nil
}

func (c scryfallCard) isNamed(name string) bool {
	if strings.EqualFold(c.Name, name) {
		return true
	}
	for _, face := range c.Faces {
		if strings.EqualFold(face.Name, name) {
			return true
		}
	}
	return false
}

// unusualLayout reports cards whose design the label positions and bleed fill were not made for.
func (c scryfallCard) unusualLayout() bool {
	return c.Border == "borderless" || c.FullArt ||
		slices.Contains(c.FrameEffects, "showcase") || slices.Contains(c.FrameEffects, "extendedart")
}

type scryfall struct {
	api   string
	cache string
	last  time.Time
}

func newScryfall(cache string) *scryfall {
	return &scryfall{api: "https://api.scryfall.com", cache: cache}
}

var errNotFound = errors.New("not found")

func (s *scryfall) get(target, accept string) ([]byte, error) {
	request, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	// Scryfall requires both headers
	request.Header.Set("User-Agent", "mpc-client/0.1")
	request.Header.Set("Accept", accept)
	client := http.Client{Timeout: requestTimeout}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return nil, errNotFound
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Scryfall returned HTTP %d for %s", response.StatusCode, target)
	}
	return io.ReadAll(response.Body)
}

// getAPI keeps to Scryfall's strictest rate limit, two requests a second.
func (s *scryfall) getAPI(path string) ([]byte, error) {
	time.Sleep(time.Until(s.last.Add(550 * time.Millisecond)))
	defer func() { s.last = time.Now() }()
	return s.get(s.api+path, "application/json")
}

var unsafeInFileName = regexp.MustCompile(`[^a-z0-9]+`)

func safeName(s string) string {
	return strings.Trim(unsafeInFileName.ReplaceAllString(strings.ToLower(s), "-"), "-")
}

// find looks up the card a list entry names. Without a collector number, it picks the set's lowest one,
// which is normally the regular version.
func (s *scryfall) find(e entry) (scryfallCard, error) {
	key := e.set + "_" + safeName(e.name)
	if e.number != "" {
		key += "_" + url.PathEscape(strings.ToLower(e.number))
	}
	cached := filepath.Join(s.cache, key+".json")
	var card scryfallCard
	if data, err := os.ReadFile(cached); err == nil && json.Unmarshal(data, &card) == nil {
		return card, nil
	}

	describe := fmt.Sprintf("%s (%s)", e.name, strings.ToUpper(strings.TrimSpace(e.set+" "+e.number)))
	var data []byte
	var err error
	if e.number != "" {
		data, err = s.getAPI("/cards/" + e.set + "/" + url.PathEscape(e.number))
	} else {
		query := url.Values{
			"q":      {fmt.Sprintf(`!"%s" set:%s game:paper`, strings.ReplaceAll(e.name, `"`, ""), e.set)},
			"unique": {"prints"}, "order": {"set"}, "dir": {"asc"},
		}
		data, err = s.getAPI("/cards/search?" + query.Encode())
		if err == nil {
			var found struct{ Data []json.RawMessage }
			if err = json.Unmarshal(data, &found); err == nil {
				if len(found.Data) == 0 {
					err = errNotFound
				} else {
					data = found.Data[0]
				}
			}
		}
	}
	if errors.Is(err, errNotFound) {
		return card, fmt.Errorf("Scryfall has no card %s", describe)
	}
	if err != nil {
		return card, err
	}
	if err := json.Unmarshal(data, &card); err != nil {
		return card, fmt.Errorf("unreadable card data for %s: %w", describe, err)
	}
	if !card.isNamed(e.name) {
		return card, fmt.Errorf("%s is actually %q - check the collector number", describe, card.Name)
	}
	return card, s.store(cached, data)
}

// images downloads a card's faces and returns their paths.
func (s *scryfall) images(card scryfallCard) ([]string, error) {
	urls, err := card.imageURLs()
	if err != nil {
		return nil, err
	}
	var paths []string
	for i, target := range urls {
		path := filepath.Join(s.cache, fmt.Sprintf("%s_%s_%d.png", safeName(card.Set), url.PathEscape(card.Number), i))
		if !fileExists(path) {
			parsed, err := url.Parse(target)
			if err != nil || !strings.HasSuffix(parsed.Hostname(), ".scryfall.io") && !strings.HasPrefix(target, s.api) {
				return nil, fmt.Errorf("unexpected image address for %s: %q", card.Name, target)
			}
			data, err := s.get(target, "image/png")
			if err != nil {
				return nil, fmt.Errorf("downloading %s: %w", card.Name, err)
			}
			if err := s.store(path, data); err != nil {
				return nil, err
			}
		}
		paths = append(paths, path)
	}
	return paths, nil
}

func (s *scryfall) store(path string, data []byte) error {
	if err := os.MkdirAll(s.cache, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path+".partial", data, 0o644); err != nil {
		return err
	}
	return os.Rename(path+".partial", path)
}

// resolveCardList turns a card list into the images for each slot. Cards printed on both sides bring
// their own back; the rest get cardback.
func resolveCardList(entries []entry, source *scryfall, cardback string, label bool, log func(string, ...any)) (fronts, backs []cardImage, err error) {
	for _, e := range entries {
		card, err := source.find(e)
		if err != nil {
			return nil, nil, err
		}
		paths, err := source.images(card)
		if err != nil {
			return nil, nil, err
		}
		log("%dx %s (%s %s), %s frame", e.count, card.Name, strings.ToUpper(card.Set), card.Number, card.Frame)
		if card.unusualLayout() {
			log("  warning: the bleed and label were not designed for this card's layout - check it before ordering")
		}
		frame := card.Frame
		if frame == "1993" && (card.Set == "lea" || card.Set == "leb") {
			frame = alphaBetaFrame
		}
		front := cardImage{path: paths[0], frame: frame, label: label}
		back := cardImage{path: cardback}
		if len(paths) == 2 {
			back = cardImage{path: paths[1], frame: frame, label: label}
		} else if cardback == "" {
			return nil, nil, errors.New("give the image for the backs of the cards with -cardback")
		}
		for range e.count {
			fronts, backs = append(fronts, front), append(backs, back)
		}
	}
	return fronts, backs, nil
}
