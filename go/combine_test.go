package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestProjectsFillInOrderAndSplit(t *testing.T) {
	cards := func(path string, n int) []cardImage {
		return slices.Repeat([]cardImage{{path: path}}, n)
	}
	var projects []project
	projects = addToProjects(projects, "a", cards("a", 500), cards("back", 500), maxCards)
	projects = addToProjects(projects, "b", cards("b", 800), cards("back", 800), maxCards)
	if len(projects) != 3 {
		t.Fatalf("got %d projects", len(projects))
	}
	for i, want := range []int{612, 612, 76} {
		if len(projects[i].fronts) != want || len(projects[i].backs) != want {
			t.Errorf("project %d has %d cards", i+1, len(projects[i].fronts))
		}
	}
	if !slices.Equal(projects[0].shares, []share{{"a", 500}, {"b", 112}}) {
		t.Errorf("shares: %+v", projects[0].shares)
	}
	if projects[0].fronts[499].path != "a" || projects[0].fronts[500].path != "b" {
		t.Error("cards are out of order")
	}
	if got := projectNames("pool", 2, false); !slices.Equal(got, []string{"pool_1", "pool_2"}) {
		t.Error(got)
	}
	if got := projectNames("pool", 1, true); !slices.Equal(got, []string{"pool_1"}) {
		t.Error(got)
	}
	if got := projectNames("deck", 1, false); !slices.Equal(got, []string{"deck"}) {
		t.Error(got)
	}
}

func TestReadInput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pool.txt")
	write := func(text string) {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("# friends\n400 Island (FRA)\n\n400 Forest (TRK)\n")
	sections, err := readInput(path, t.Logf)
	if err != nil || len(sections) != 1 || len(sections[0].entries) != 2 {
		t.Fatalf("%+v %v", sections, err)
	}
	write("# nothing\n")
	if _, err := readInput(path, t.Logf); err == nil {
		t.Error("accepted an empty list")
	}
	write("Island (FRA)\n\nnot a card\n")
	if _, err := readInput(path, t.Logf); err == nil || !strings.Contains(err.Error(), "line 3") {
		t.Errorf("unhelpful error: %v", err)
	}
}
