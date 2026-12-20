# mpc-client

Fills MakePlayingCards projects from card lists, Moxfield decks or an MPC Autofill order XML, without a browser.

## Building

Install [Go](https://go.dev/dl/) at the version in `go/go.mod` or later. No C compiler is needed, and the first
build downloads two Go libraries. Build on the machine you will run it on: in `go/`, run `go build .`, which makes
`mpc-client`, or `mpc-client.exe` on Windows. On Windows run it as `.\mpc-client.exe`, and put a command on one
line: the `\` line breaks below are for macOS and Linux shells.

## Usage

```sh
cd go && go build . && go test ./...
./mpc-client -save "My deck" order.xml
```

Flags go before the order file.

### Card lists

```sh
./mpc-client -cardback back.png -save "My deck" cards.txt
```

One card per line, as an English name and set code, with an optional count and collector number:

```
Brainstorm (MMQ)
4 Bonecrusher Giant (ELD 115)
```

Without a collector number you get the set's lowest one, normally the regular version. Images come from
[Scryfall](https://scryfall.com/docs/api) and are cached in `cards/scryfall/`. Double-faced cards use their own back.
`-stock` (default `S30`) and `-foil` set the card stock. `-images DIR` writes the images to a folder and uploads nothing.

Each card face gets a bleed margin in its border colour and a PROXY box placed for its frame
(turn the box off with `-proxy-label=false`). Borderless, full-art, showcase and extended-art cards are not
designed for; the client warns about them.

### From Moxfield

```sh
./mpc-client -moxfield https://moxfield.com/decks/DECK_ID deck.txt
```

Writes the deck's commanders, companion, mainboard and sideboard to a card list, with the printing chosen on
Moxfield. Tokens and the maybeboard are left out. Edit the file if you like, then order it as above.
Moxfield's deck API is undocumented and may stop working.

### Pooled orders

```sh
./mpc-client -cardback back.png -save pool \
    alice.txt https://moxfield.com/decks/DECK_ID bob.txt
```

Give any number of card lists and Moxfield links; a card list may also have a Moxfield link on its own line.
Cards are filled in the order given, up to 612 per project, and the rest go into further projects, saved as
`pool_1`, `pool_2` and so on. A deck can be split across two projects; the client prints whose cards are in each.
All projects share the card back, stock and foil. If one fails, `-from N` carries on from project N with the same
inputs.

## Signing in and limits

```sh
./mpc-client -login
```

opens a browser window; sign in there and it closes itself. The session is saved in
your user configuration folder (`~/.config/mpc-client/session` on Linux,
`~/Library/Application Support/mpc-client/session` on macOS, `%AppData%\mpc-client\session` on Windows), and `-save` uses it. When it expires, sign in again; delete
the file to sign out on this computer. The client never sees your password. It uses your default browser if that is
Chrome, Chromium, Edge, Brave or Vivaldi, and otherwise looks for Chrome or Edge (or name one with `-browser`).
Under WSL that means your Windows browser.

Alternatively, pass `-cookie-file` a file holding the `Cookie` request header copied from a signed-in browser's
developer tools. Either file gives access to your account, so keep it private.

Without `-save` the project is built but only exists in the client's own anonymous session.

Order images can be local paths or Google Drive IDs (downloaded from Drive's public link into `cards/`).
Every slot needs an image. Nothing is added to the cart.

See `API.md` for the recorded requests.
