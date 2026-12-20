package main

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestParseOrder(t *testing.T) {
	data := []byte(`<order>
		<details><quantity>3</quantity><foil>true</foil></details>
		<fronts>
			<card><id>first</id><slots>0,1</slots></card>
			<card><id> "second" </id><slots>[2]</slots></card>
		</fronts>
		<cardback>back</cardback>
	</order>`)
	order, err := parseOrder(data)
	if err != nil {
		t.Fatal(err)
	}
	if order.Quantity != 3 || !order.Foil || order.Stock != "(S30) Standard Smooth" {
		t.Errorf("unexpected order: %+v", order)
	}
	if !slices.Equal(order.Fronts, []string{"first", "first", "second"}) {
		t.Errorf("unexpected fronts: %v", order.Fronts)
	}
	if !slices.Equal(order.Backs, []string{"back", "back", "back"}) {
		t.Errorf("cardback should fill every back slot: %v", order.Backs)
	}
}

func TestParseOrderRejectsBadSlots(t *testing.T) {
	for _, body := range []string{
		`<fronts><card><id>a</id><slots>0</slots></card></fronts><cardback>b</cardback>`,     // slot 1 empty
		`<fronts><card><id>a</id><slots>0,1,2</slots></card></fronts><cardback>b</cardback>`, // slot 2 too big
		`<fronts><card><id>a</id><slots>0,1</slots></card></fronts>`,                         // no backs
	} {
		if _, err := parseOrder([]byte("<order><details><quantity>2</quantity></details>" + body + "</order>")); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
}

func TestJSEscape(t *testing.T) {
	got := jsEscape("a b+c/{\"é◇😀")
	want := "a%20b+c/%7B%22%E9%u25C7%uD83D%uDE00"
	if got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestFormFields(t *testing.T) {
	fields := formFields(`<input type="hidden" name="a" value="{&quot;x&quot;:1}" /><input type="submit" name="b">
		<input type="checkbox" name="c"><input name="d">`)
	if fields.Get("a") != `{"x":1}` || fields.Has("b") || fields.Has("c") || !fields.Has("d") {
		t.Errorf("unexpected fields: %v", fields)
	}
}

func TestPrepareImageDownscales(t *testing.T) {
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, image.NewRGBA(image.Rect(0, 0, 3264, 4440))); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "big.png")
	if err := os.WriteFile(path, buffer.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	data, mimeType, err := prepareImage(cardImage{path: path})
	if err != nil {
		t.Fatal(err)
	}
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || mimeType != "image/png" || config.Width != 2176 || config.Height != 2960 {
		t.Errorf("got %dx%d %s %v", config.Width, config.Height, mimeType, err)
	}
}

func TestUnsendableCookiesAreSkipped(t *testing.T) {
	client := newClient(`g_state={"i_l":0}; ASP.NET_SessionId=abc`, t.Logf)
	base, _ := url.Parse(site)
	cookies := client.follow.Jar.Cookies(base)
	if len(cookies) != 1 || client.sessionID() != "abc" {
		t.Errorf("unexpected cookies: %v", cookies)
	}
}

func TestProxyLabelPosition(t *testing.T) {
	for _, size := range []struct{ width, height, x, y int }{
		{745, 1040, 20, 990},  // trimmed card
		{816, 1110, 56, 1025}, // with bleed
	} {
		card := image.NewRGBA(image.Rect(0, 0, size.width, size.height))
		draw.Draw(card, card.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
		if err := addProxyLabel(card, "1997"); err != nil {
			t.Fatal(err)
		}
		if r, _, _, _ := card.At(size.x, size.y).RGBA(); r != 0 {
			t.Errorf("%dx%d: no label at %d,%d", size.width, size.height, size.x, size.y)
		}
		if r, _, _, _ := card.At(size.width/2, size.y).RGBA(); r != 0xffff {
			t.Errorf("%dx%d: label is too wide", size.width, size.height)
		}
	}
}

func TestModernFramesAreLabelledAboveTheCredits(t *testing.T) {
	for frame, inside := range map[string]image.Point{alphaBetaFrame: {X: 40, Y: 922}, "1993": {X: 40, Y: 938}, "2003": {X: 64, Y: 937}, "2015": {X: 50, Y: 954}} {
		card := image.NewRGBA(image.Rect(0, 0, 745, 1040))
		draw.Draw(card, card.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
		if err := addProxyLabel(card, frame); err != nil {
			t.Fatal(err)
		}
		if r, _, _, _ := card.At(inside.X, inside.Y).RGBA(); r != 0 {
			t.Errorf("%s: no label above the credit lines", frame)
		}
		if r, _, _, _ := card.At(inside.X, 975).RGBA(); r != 0xffff {
			t.Errorf("%s: label overlaps the credit lines", frame)
		}
	}
}
