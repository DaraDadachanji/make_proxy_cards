package main

// Moxfield has no documented public API; this reads the same deck data its website does, and could
// stop working at any time.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
)

var moxfieldAPI = "https://api2.moxfield.com"

var deckPath = regexp.MustCompile(`^/decks/([A-Za-z0-9_-]+)(?:/.*)?$`)

// deckBoards are the parts of a deck that are printed, in order. Others, such as the maybeboard, are not.
var deckBoards = []struct{ key, title string }{
	{"commanders", "Commanders"}, {"companions", "Companion"}, {"signatureSpells", "Signature spells"},
	{"mainboard", "Mainboard"}, {"sideboard", "Sideboard"},
}

type moxfieldDeck struct {
	Name   string `json:"name"`
	Boards map[string]struct {
		Cards map[string]struct {
			Quantity int  `json:"quantity"`
			IsAlter  bool `json:"isAlter"`
			Card     struct {
				Name   string `json:"name"`
				Set    string `json:"set"`
				Number string `json:"cn"`
				Lang   string `json:"lang"`
			} `json:"card"`
		} `json:"cards"`
	} `json:"boards"`
}

func deckID(link string) (string, error) {
	parsed, err := url.Parse(link)
	if err == nil && (parsed.Host == "moxfield.com" || parsed.Host == "www.moxfield.com") {
		if m := deckPath.FindStringSubmatch(parsed.Path); m != nil {
			return m[1], nil
		}
	}
	return "", fmt.Errorf("%q is not a link like https://moxfield.com/decks/...", link)
}

func fetchDeck(link string) (moxfieldDeck, error) {
	var deck moxfieldDeck
	id, err := deckID(link)
	if err != nil {
		return deck, err
	}
	request, err := http.NewRequest(http.MethodGet, moxfieldAPI+"/v3/decks/all/"+id, nil)
	if err != nil {
		return deck, err
	}
	request.Header.Set("User-Agent", "mpc-client/0.1")
	request.Header.Set("Accept", "application/json")
	client := http.Client{Timeout: requestTimeout}
	response, err := client.Do(request)
	if err != nil {
		return deck, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return deck, fmt.Errorf("Moxfield returned HTTP %d - check that the deck is not private", response.StatusCode)
	}
	data, err := io.ReadAll(response.Body)
	if err != nil {
		return deck, err
	}
	if err := json.Unmarshal(data, &deck); err != nil {
		return deck, fmt.Errorf("unreadable deck data: %w", err)
	}
	return deck, nil
}

// cardList formats a deck as a card list, and returns the number of cards in it.
func (deck moxfieldDeck) cardList(link string, log func(string, ...any)) (string, int) {
	var out strings.Builder
	clean := func(s string) string { return strings.Join(strings.Fields(s), " ") } // keep to one line
	fmt.Fprintf(&out, "# %s\n# %s\n", clean(deck.Name), clean(link))
	total := 0
	for _, board := range deckBoards {
		var lines []string
		for _, item := range deck.Boards[board.key].Cards {
			card := item.Card
			name := clean(card.Name)
			total += item.Quantity
			lines = append(lines, fmt.Sprintf("%d %s (%s %s)", item.Quantity, name, strings.ToUpper(card.Set), card.Number))
			if card.Lang != "" && card.Lang != "en" {
				log("warning: %s is %q on Moxfield, but will be printed in English", name, card.Lang)
			}
			if item.IsAlter {
				log("warning: %s is altered art on Moxfield, but will be printed as the standard card", name)
			}
		}
		if len(lines) == 0 {
			continue
		}
		// by name, ignoring the count
		slices.SortFunc(lines, func(a, b string) int {
			_, x, _ := strings.Cut(a, " ")
			_, y, _ := strings.Cut(b, " ")
			return strings.Compare(x, y)
		})
		fmt.Fprintf(&out, "\n# %s\n%s\n", board.title, strings.Join(lines, "\n"))
	}
	return out.String(), total
}

// writeDeckList saves a Moxfield deck as a card list, without overwriting an existing file.
func writeDeckList(link, path string, log func(string, ...any)) error {
	deck, err := fetchDeck(link)
	if err != nil {
		return err
	}
	list, total := deck.cardList(link, log)
	if _, err := parseCardList([]byte(list)); err != nil {
		return fmt.Errorf("the deck can't be turned into an order: %w", err)
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := file.WriteString(list); err != nil {
		file.Close()
		return err
	}
	log("wrote %d cards to %s", total, path)
	return file.Close()
}
