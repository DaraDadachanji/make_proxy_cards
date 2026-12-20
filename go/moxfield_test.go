package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteDeckList(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v3/decks/all/ab-C_1" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"name":"Test\nDeck","boards":{
			"sideboard":{"cards":{"c":{"quantity":1,"card":{"name":"Dismember","set":"nph","cn":"57"}}}},
			"mainboard":{"cards":{"a":{"quantity":4,"card":{"name":"Ponder","set":"tsr","cn":"315"}},
				"b":{"quantity":2,"card":{"name":"Island","set":"fra","cn":"283"}}}},
			"maybeboard":{"cards":{"d":{"quantity":1,"card":{"name":"Opt","set":"inv","cn":"64"}}}}}}`))
	}))
	defer server.Close()
	defer func(api string) { moxfieldAPI = api }(moxfieldAPI)
	moxfieldAPI = server.URL

	path := filepath.Join(t.TempDir(), "deck.txt")
	link := "https://moxfield.com/decks/ab-C_1"
	if err := writeDeckList(link, path, t.Logf); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := "# Test Deck\n# " + link + "\n\n# Mainboard\n2 Island (FRA 283)\n4 Ponder (TSR 315)\n\n# Sideboard\n1 Dismember (NPH 57)\n"
	if string(got) != want {
		t.Errorf("got:\n%s", got)
	}
	if writeDeckList(link, path, t.Logf) == nil {
		t.Error("overwrote an existing file")
	}
	for _, bad := range []string{"https://example.com/decks/ab", "https://moxfield.com/users/ab", "ab-C_1"} {
		if _, err := deckID(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
