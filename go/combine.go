package main

// Pooled orders: several card lists and Moxfield decks, filled into as few projects as possible.

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// section is the cards that came from one card list or deck.
type section struct {
	source  string
	entries []entry
}

func isLink(s string) bool {
	return strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://")
}

var lastDeckFetch time.Time

func readDeck(link string, log func(string, ...any)) (section, error) {
	time.Sleep(time.Until(lastDeckFetch.Add(time.Second)))
	defer func() { lastDeckFetch = time.Now() }()
	deck, err := fetchDeck(link)
	if err != nil {
		return section{}, fmt.Errorf("%s: %w", link, err)
	}
	list, _ := deck.cardList(link, log)
	entries, err := parseCardList([]byte(list))
	if err != nil {
		return section{}, fmt.Errorf("%s: %w", link, err)
	}
	return section{fmt.Sprintf("%s (%s)", deck.Name, link), entries}, nil
}

// readInput reads a Moxfield link, or a card list file, in which a line may also be a Moxfield link.
// The cards stay in the order written.
func readInput(input string, log func(string, ...any)) ([]section, error) {
	if isLink(input) {
		deck, err := readDeck(input, log)
		return []section{deck}, err
	}
	data, err := os.ReadFile(input)
	if err != nil {
		return nil, err
	}
	var sections []section
	lines := strings.Split(strings.TrimPrefix(string(data), "\ufeff"), "\n")
	pending := make([]string, len(lines)) // blank except for unparsed cards, to keep line numbers
	waiting := false
	flush := func() error {
		if !waiting {
			return nil
		}
		entries, err := parseCardList([]byte(strings.Join(pending, "\n")))
		if err != nil {
			return fmt.Errorf("%s: %w", input, err)
		}
		sections = append(sections, section{input, entries})
		clear(pending)
		waiting = false
		return nil
	}
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch {
		case isLink(trimmed):
			if err := flush(); err != nil {
				return nil, err
			}
			deck, err := readDeck(trimmed, log)
			if err != nil {
				return nil, err
			}
			sections = append(sections, deck)
		case trimmed != "" && !strings.HasPrefix(trimmed, "#"):
			pending[i], waiting = trimmed, true
		}
	}
	if err := flush(); err != nil {
		return nil, err
	}
	if len(sections) == 0 {
		return nil, errors.New(input + " has no cards")
	}
	return sections, nil
}

type share struct {
	source string
	count  int
}

// project is one order's worth of cards, and where they came from.
type project struct {
	fronts, backs []cardImage
	shares        []share
}

// add appends one source's cards, starting further projects as each fills up.
func addToProjects(projects []project, source string, fronts, backs []cardImage, size int) []project {
	for len(fronts) > 0 {
		if len(projects) == 0 || len(projects[len(projects)-1].fronts) == size {
			projects = append(projects, project{})
		}
		p := &projects[len(projects)-1]
		n := min(size-len(p.fronts), len(fronts))
		p.fronts = append(p.fronts, fronts[:n]...)
		p.backs = append(p.backs, backs[:n]...)
		p.shares = append(p.shares, share{source, n})
		fronts, backs = fronts[n:], backs[n:]
	}
	return projects
}

// projectNames numbers the names of a pooled order: name_1, name_2 and so on.
func projectNames(name string, count int, pooled bool) []string {
	names := make([]string, count)
	for i := range names {
		names[i] = name
		if pooled || count > 1 {
			names[i] = fmt.Sprintf("%s_%d", name, i+1)
		}
	}
	return names
}
