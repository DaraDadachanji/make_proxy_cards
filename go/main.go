// Command mpc-client creates MakePlayingCards projects from card lists, Moxfield decks or an MPC Autofill order XML.
// It never adds anything to the cart or places an order.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func run() error {
	cookieFile := flag.String("cookie-file", "", "file holding the Cookie header from a signed-in browser, instead of the session from -login")
	name := flag.String("save", "", "save to your account under this name; pooled or split orders become name_1, name_2...")
	proxyLabel := flag.Bool("proxy-label", true, "add a PROXY box to every card face that comes from the order")
	cardback := flag.String("cardback", "", "card lists: image for the card backs, as a file path or Google Drive ID")
	stock := flag.String("stock", "S30", "card lists: card stock code")
	foil := flag.Bool("foil", false, "card lists: print in foil")
	from := flag.Int("from", 1, "start at this project number, to carry on after a failure")
	imagesDir := flag.String("images", "", "write the images to this folder for checking, and upload nothing")
	moxfield := flag.String("moxfield", "", "write this Moxfield deck link to the order file as a card list, and upload nothing")
	signIn := flag.Bool("login", false, "open a browser for you to sign in, and keep the session for -save")
	browser := flag.String("browser", "", "-login: the Chrome or Chromium program to use")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "usage: mpc-client [flags] cards.txt|moxfield-link ...\n       mpc-client [flags] order.xml\n       mpc-client -login")
		flag.PrintDefaults()
	}
	flag.Parse()
	inputs := flag.Args()
	log := func(format string, args ...any) { fmt.Printf(format+"\n", args...) }
	if *signIn {
		if len(inputs) != 0 {
			return errors.New("run -login on its own, then order")
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		return login(ctx, *browser, log)
	}
	// flags after the inputs would otherwise be taken for more inputs
	if len(inputs) == 0 || slices.ContainsFunc(inputs, func(s string) bool { return strings.HasPrefix(s, "-") }) {
		flag.Usage()
		return errors.New("give the card lists or Moxfield links, after any flags")
	}
	if *moxfield != "" {
		if len(inputs) != 1 {
			return errors.New("-moxfield writes one file")
		}
		return writeDeckList(*moxfield, inputs[0], log)
	}
	if *name != "" && *cookieFile == "" {
		path, err := sessionPath()
		if err != nil {
			return err
		}
		if !fileExists(path) {
			return errors.New("-save needs you to be signed in: run mpc-client -login first")
		}
		*cookieFile = path
	}

	cache := "cards"
	if i := slices.IndexFunc(inputs, func(s string) bool { return !isLink(s) }); i >= 0 {
		cache = filepath.Join(filepath.Dir(inputs[i]), "cards")
	}
	// fetch everything before creating a project, so a bad card fails early
	var projects []project
	pooled := false
	isXML := func(s string) bool { return strings.EqualFold(filepath.Ext(s), ".xml") }
	if slices.ContainsFunc(inputs, isXML) {
		if len(inputs) != 1 {
			return errors.New("XML orders can't be combined")
		}
		var err error
		flag.Visit(func(f *flag.Flag) {
			if f.Name == "cardback" || f.Name == "stock" || f.Name == "foil" {
				err = fmt.Errorf("-%s is for card lists; an XML order sets it itself", f.Name)
			}
		})
		if err != nil {
			return err
		}
		data, err := os.ReadFile(inputs[0])
		if err != nil {
			return err
		}
		order, err := parseOrder(data)
		if err != nil {
			return err
		}
		*stock, *foil = order.Stock, order.Foil
		fronts, backs, err := resolveOrder(order, cache, *proxyLabel)
		if err != nil {
			return err
		}
		projects = addToProjects(nil, inputs[0], fronts, backs, maxCards)
	} else {
		var sections []section
		for _, input := range inputs {
			more, err := readInput(input, log)
			if err != nil {
				return err
			}
			sections = append(sections, more...)
		}
		back := ""
		if *cardback != "" {
			var err error
			if back, err = fetchImage(*cardback, cache); err != nil {
				return err
			}
		}
		source := newScryfall(filepath.Join(cache, "scryfall"))
		for _, s := range sections {
			fronts, backs, err := resolveCardList(s.entries, source, back, *proxyLabel, log)
			if err != nil {
				return fmt.Errorf("%s: %w", s.source, err)
			}
			projects = addToProjects(projects, s.source, fronts, backs, maxCards)
		}
		pooled = len(sections) > 1
		*stock = "(" + strings.ToUpper(strings.Trim(*stock, "() ")) + ")"
	}

	names := projectNames(*name, len(projects), pooled)
	if utf8.RuneCountInString(names[len(names)-1]) > 32 && *name != "" {
		return errors.New("project names, including any number, are limited to 32 characters")
	}
	if *from < 1 || *from > len(projects) {
		return fmt.Errorf("-from must be between 1 and %d", len(projects))
	}
	for i, p := range projects {
		title := fmt.Sprintf("project %d", i+1)
		if *name != "" {
			title = names[i]
		}
		log("\n%s: %d cards", title, len(p.fronts))
		for _, s := range p.shares {
			log("  %d from %s", s.count, s.source)
		}
	}
	if *imagesDir != "" {
		var sides [][]cardImage
		for _, p := range projects {
			sides = append(sides, p.fronts, p.backs)
		}
		return writeImages(*imagesDir, sides...)
	}

	var cookie []byte
	if *cookieFile != "" {
		var err error
		if cookie, err = os.ReadFile(*cookieFile); err != nil {
			return err
		}
	}
	session := func() *Client { return newClient(strings.TrimSpace(string(cookie)), log) }
	if *name != "" {
		signedIn, err := session().isLoggedIn()
		if err != nil {
			return err
		}
		if !signedIn {
			return errors.New("not signed in: the session has expired or the cookie is wrong - run mpc-client -login")
		}
	}

	for i := *from - 1; i < len(projects); i++ {
		log("\nProject %d of %d", i+1, len(projects))
		if err := build(session(), *stock, *foil, projects[i], *name != "", names[i]); err != nil {
			if i > 0 {
				err = fmt.Errorf("project %d: %w\nRun again with -from %d to carry on without repeating the earlier ones", i+1, err, i+1)
			}
			return err
		}
	}
	return nil
}

func build(client *Client, stock string, foil bool, p project, save bool, name string) error {
	preview, err := client.autofill(stock, foil, p.fronts, p.backs)
	if err != nil {
		return err
	}
	fmt.Println("\nDone. Preview page:", preview)
	if !save {
		fmt.Println("Not saved. The preview only opens in this client's session:")
		fmt.Println("  ASP.NET_SessionId=" + client.sessionID())
		return nil
	}
	if err := client.save(name); err != nil {
		return err
	}
	fmt.Printf("Saved as %q - find it under My Saved Projects.\n", name)
	return nil
}

func resolveOrder(order Order, cache string, label bool) (fronts, backs []cardImage, err error) {
	paths := map[string]string{}
	resolve := func(ids []string, label bool) ([]cardImage, error) {
		cards := make([]cardImage, len(ids))
		for i, id := range ids {
			if _, ok := paths[id]; !ok {
				if paths[id], err = fetchImage(id, cache); err != nil {
					return nil, err
				}
			}
			cards[i] = cardImage{path: paths[id], label: label}
		}
		return cards, nil
	}
	if fronts, err = resolve(order.Fronts, label); err != nil {
		return nil, nil, err
	}
	backs, err = resolve(order.Backs, false)
	return fronts, backs, err
}

// writeImages saves what would be uploaded, one file for each different image.
func writeImages(dir string, sides ...[]cardImage) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	done := map[cardImage]bool{}
	for _, side := range sides {
		for _, card := range side {
			if done[card] {
				continue
			}
			done[card] = true
			data, _, err := prepareImage(card)
			if err != nil {
				return err
			}
			path := filepath.Join(dir, filepath.Base(card.path))
			if err := os.WriteFile(path, data, 0o644); err != nil {
				return err
			}
			fmt.Println("wrote", path)
		}
	}
	return nil
}
