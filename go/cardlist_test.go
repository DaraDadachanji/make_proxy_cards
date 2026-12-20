package main

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseCardList(t *testing.T) {
	entries, err := parseCardList([]byte("# deck\nBrainstorm (MMQ)\r\n\n4x Bonecrusher Giant (ELD 115)\n2 Fire // Ice (apc)\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := []entry{{1, "Brainstorm", "mmq", ""}, {4, "Bonecrusher Giant", "eld", "115"}, {2, "Fire // Ice", "apc", ""}}
	if len(entries) != len(want) {
		t.Fatalf("got %+v", entries)
	}
	for i := range want {
		if entries[i] != want[i] {
			t.Errorf("got %+v, want %+v", entries[i], want[i])
		}
	}
	for _, bad := range []string{"", "Brainstorm", "Brainstorm MMQ", "0 Brainstorm (MMQ)", "613 Brainstorm (MMQ)"} {
		if _, err := parseCardList([]byte(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestResolveCardListGivesDoubleSidedCardsTheirOwnBack(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") == "" || r.Header.Get("Accept") == "" {
			t.Error("Scryfall requires User-Agent and Accept headers")
		}
		switch {
		case r.URL.Path == "/cards/search" && strings.Contains(r.URL.Query().Get("q"), "Delver"):
			w.Write([]byte(`{"data":[{"name":"Delver of Secrets // Insectile Aberration","set":"isd","collector_number":"51",
				"frame":"2003","card_faces":[{"name":"Delver of Secrets","image_uris":{"png":"` + server.URL + `/a.png"}},
				{"name":"Insectile Aberration","image_uris":{"png":"` + server.URL + `/b.png"}}]}]}`))
		case r.URL.Path == "/cards/mmq/61":
			w.Write([]byte(`{"name":"Brainstorm","set":"mmq","collector_number":"61","frame":"1997",
				"image_uris":{"png":"` + server.URL + `/c.png"}}`))
		case strings.HasSuffix(r.URL.Path, ".png"):
			w.Write([]byte("image"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	source := newScryfall(t.TempDir())
	source.api = server.URL

	fronts, backs, err := resolveCardList([]entry{{1, "Delver of Secrets", "isd", ""}, {2, "brainstorm", "mmq", "61"}},
		source, "back.png", true, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	if len(fronts) != 3 || fronts[0].frame != "2003" || fronts[2].frame != "1997" || !fronts[1].label {
		t.Errorf("unexpected fronts: %+v", fronts)
	}
	if !backs[0].label || backs[0].path == fronts[0].path || backs[1] != (cardImage{path: "back.png"}) {
		t.Errorf("unexpected backs: %+v", backs)
	}
	for _, e := range []entry{{1, "Counterspell", "mmq", "61"}, {1, "Nonesuch", "mmq", ""}} {
		if _, _, err := resolveCardList([]entry{e}, source, "back.png", true, t.Logf); err == nil {
			t.Errorf("accepted %+v", e)
		}
	}
}

func TestAddBleedFillsMarginAndCorners(t *testing.T) {
	border := color.RGBA{20, 30, 40, 255}
	card := image.NewRGBA(image.Rect(0, 0, 745, 1040))
	draw.Draw(card, card.Bounds(), image.NewUniform(border), image.Point{}, draw.Src)
	draw.Draw(card, image.Rect(0, 0, 25, 25), image.Transparent, image.Point{}, draw.Src)
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, card); err != nil {
		t.Fatal(err)
	}
	source, err := png.Decode(&buffer)
	if err != nil {
		t.Fatal(err)
	}
	result := addBleed(source)
	if result.Bounds().Dx() != 817 || result.Bounds().Dy() != 1112 || isTrimmed(result.Bounds()) {
		t.Fatalf("unexpected size %v", result.Bounds())
	}
	for _, p := range []image.Point{{0, 0}, {40, 40}, {400, 600}, {816, 1111}} {
		if result.RGBAAt(p.X, p.Y) != border {
			t.Errorf("%v is %v", p, result.RGBAAt(p.X, p.Y))
		}
	}
}

func TestFillFrameCornersOnlyTouchesTheCorners(t *testing.T) {
	card := image.NewRGBA(image.Rect(0, 0, 817, 1112))
	draw.Draw(card, card.Bounds(), image.White, image.Point{}, draw.Src)
	card.SetRGBA(0, 0, color.RGBA{0, 0, 0, 255})
	fillFrameCorners(card)
	for _, p := range []image.Point{{61, 69}, {756, 69}, {61, 1042}, {756, 1042}} {
		if card.RGBAAt(p.X, p.Y) != (color.RGBA{0, 0, 0, 255}) {
			t.Errorf("corner %v was not filled", p)
		}
	}
	for _, p := range []image.Point{{72, 80}, {400, 69}, {61, 500}, {40, 40}} {
		if card.RGBAAt(p.X, p.Y) != (color.RGBA{255, 255, 255, 255}) {
			t.Errorf("%v should be untouched", p)
		}
	}
}
