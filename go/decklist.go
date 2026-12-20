package main

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// entry is one line of a card list, such as "4 Bonecrusher Giant (ELD 115)".
type entry struct {
	count             int
	name, set, number string // number is empty unless a particular version was asked for
}

var entryPattern = regexp.MustCompile(`^(?:(\d+)[xX]?\s+)?(.+?)\s*\(\s*([A-Za-z0-9]{2,6})(?:\s+([^\s()]+))?\s*\)$`)

// parseCardList reads one card per line. Blank lines and lines starting with # are ignored.
func parseCardList(data []byte) ([]entry, error) {
	var entries []entry
	total := 0
	for i, line := range strings.Split(strings.TrimPrefix(string(data), "\ufeff"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		m := entryPattern.FindStringSubmatch(line)
		if m == nil {
			return nil, fmt.Errorf("line %d: %q is not like \"Brainstorm (MMQ)\" or \"4 Bonecrusher Giant (ELD 115)\"", i+1, line)
		}
		count := 1
		if m[1] != "" {
			var err error
			if count, err = strconv.Atoi(m[1]); err != nil || count < 1 || count > maxCards {
				return nil, fmt.Errorf("line %d: the count must be between 1 and %d", i+1, maxCards)
			}
		}
		total += count
		entries = append(entries, entry{count, m[2], strings.ToLower(m[3]), m[4]})
	}
	if total < 1 {
		return nil, errors.New("there are no cards in the list")
	}
	return entries, nil
}
