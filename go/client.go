package main

// The request sequence is documented in ../API.md.

import (
	"bytes"
	"crypto/sha1"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/textproto"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"golang.org/x/net/html"
)

const (
	site           = "https://www.makeplayingcards.com"
	fileSite       = "https://cd2.makeplayingcards.com"
	startPage      = "/design/custom-blank-card.html"
	packingNo      = "PB_043" // shrink wrap, the site's default
	processNo      = "PPR_0009"
	foilEffectNo   = "EF_055"
	userAgent      = "Mozilla/5.0 (X11; Linux x86_64) mpc-client"
	requestTimeout = 120 * time.Second
)

// Client is one browser-like session, holding at most one project.
type Client struct {
	follow, direct *http.Client // share cookies; direct does not follow redirects
	ssid           string
	attachNo       string
	bracket        int
	log            func(format string, args ...any)
}

func newClient(cookie string, log func(string, ...any)) *Client {
	jar, _ := cookiejar.New(nil) // never fails without options
	base, _ := url.Parse(site)
	var cookies []*http.Cookie
	for _, pair := range strings.Split(cookie, ";") {
		if name, value, ok := strings.Cut(strings.TrimSpace(pair), "="); ok && sendable(value) {
			cookies = append(cookies, &http.Cookie{Name: name, Value: value, Path: "/"})
		}
	}
	jar.SetCookies(base, cookies)
	return &Client{
		follow: &http.Client{Jar: jar, Timeout: requestTimeout},
		direct: &http.Client{Jar: jar, Timeout: requestTimeout, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
		log: log,
	}
}

// sendable reports whether net/http can send a cookie value unaltered. Browsers hold some it can't, such as
// Google's JSON-valued g_state, which the site doesn't need.
func sendable(value string) bool {
	return !strings.ContainsAny(strings.Trim(value, `"`), `"\`)
}

func (c *Client) sessionID() string {
	base, _ := url.Parse(site)
	for _, cookie := range c.follow.Jar.Cookies(base) {
		if cookie.Name == "ASP.NET_SessionId" {
			return cookie.Value
		}
	}
	return ""
}

type reply struct {
	body     string
	finalURL *url.URL
	location string
}

func (c *Client) request(method, target, contentType string, body []byte, expected int) (reply, error) {
	if strings.HasPrefix(target, "/") {
		target = site + target
	}
	request, err := http.NewRequest(method, target, bytes.NewReader(body))
	if err != nil {
		return reply{}, err
	}
	request.Header.Set("User-Agent", userAgent)
	request.Header.Set("Referer", site+"/") // the upload host refuses requests without it
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	client := c.direct
	if method == http.MethodGet {
		client = c.follow
	}
	response, err := client.Do(request)
	if err != nil {
		return reply{}, err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		return reply{}, err
	}
	if response.StatusCode != expected {
		return reply{}, fmt.Errorf("%s %s returned HTTP %d, expected %d", method, target, response.StatusCode, expected)
	}
	return reply{string(data), response.Request.URL, response.Header.Get("Location")}, nil
}

func (c *Client) get(target string) (string, error) {
	r, err := c.request(http.MethodGet, target, "", nil, http.StatusOK)
	return r.body, err
}

func (c *Client) postForm(target string, fields url.Values, expected int) (reply, error) {
	return c.request(http.MethodPost, target, "application/x-www-form-urlencoded", []byte(fields.Encode()), expected)
}

// formFields collects what a browser would submit from an ASP.NET page, before any JavaScript changes it.
func formFields(page string) url.Values {
	fields := url.Values{}
	tokens := html.NewTokenizer(strings.NewReader(page))
	for {
		switch tokens.Next() {
		case html.ErrorToken:
			return fields
		case html.StartTagToken, html.SelfClosingTagToken:
			token := tokens.Token()
			if token.Data != "input" {
				continue
			}
			attrs := map[string]string{}
			for _, a := range token.Attr {
				attrs[a.Key] = a.Val
			}
			_, checked := attrs["checked"]
			switch kind := strings.ToLower(attrs["type"]); {
			case attrs["name"] == "":
			case slices.Contains([]string{"submit", "button", "image", "file", "reset"}, kind):
			case (kind == "checkbox" || kind == "radio") && !checked:
			default:
				fields.Set(attrs["name"], attrs["value"])
			}
		}
	}
}

// postback submits an ASP.NET form, echoing back the server's fields. An empty page is fetched first.
func (c *Client) postback(target, page, event string, overrides map[string]string, expected int) (reply, error) {
	if page == "" {
		var err error
		if page, err = c.get(target); err != nil {
			return reply{}, err
		}
	}
	fields := formFields(page)
	if !fields.Has("__VIEWSTATE") {
		return reply{}, fmt.Errorf("no form found at %s - the session may have expired", target)
	}
	fields.Set("__EVENTTARGET", event)
	fields.Set("__EVENTARGUMENT", "")
	for name, value := range overrides {
		fields.Set(name, value)
	}
	return c.postForm(target, fields, expected)
}

func (c *Client) nextStep(target, page string) (string, error) {
	r, err := c.postback(target, page, "btn_next_step", nil, http.StatusFound)
	if err != nil {
		return "", err
	}
	return resolve(target, r.location)
}

func resolve(base, ref string) (string, error) {
	b, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	r, err := b.Parse(ref)
	if err != nil {
		return "", err
	}
	return r.String(), nil
}

// jsEscape matches JavaScript's escape(), which the site uses to build AJAX request bodies.
func jsEscape(s string) string {
	var out strings.Builder
	for _, u := range utf16.Encode([]rune(s)) {
		switch {
		case u > 255:
			fmt.Fprintf(&out, "%%u%04X", u)
		case u < 128 && (u >= 'a' && u <= 'z' || u >= 'A' && u <= 'Z' || u >= '0' && u <= '9' || strings.ContainsRune("@*_+-./", rune(u))):
			out.WriteByte(byte(u))
		default:
			fmt.Fprintf(&out, "%%%02X", u)
		}
	}
	return out.String()
}

type field struct{ name, value string }

var xmlValue = regexp.MustCompile(`(?s)<Value><!\[CDATA\[(.*?)\]\]></Value>`)

func (c *Client) ajax(page, body string) (string, error) {
	r, err := c.request(http.MethodPost, "/design/"+page+"?ssid="+c.ssid,
		"application/x-www-form-urlencoded", []byte(body), http.StatusOK)
	if err != nil {
		return "", err
	}
	match := xmlValue.FindStringSubmatch(r.body)
	if match == nil {
		return "", fmt.Errorf("unexpected response from %s: %.300s", page, r.body)
	}
	return match[1], nil
}

func ajaxBody(fields []field) string {
	pairs := make([]string, len(fields))
	for i, f := range fields {
		pairs[i] = f.name + "=" + jsEscape(f.value)
	}
	return strings.Join(pairs, "&")
}

func compact(value any) string {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		panic(err) // only strings and already-validated JSON are passed in
	}
	return strings.TrimSuffix(out.String(), "\n")
}

type option struct{ value, label string }

var optionPattern = regexp.MustCompile(`<option[^>]*?value="([^"]*)"[^>]*>([^<]*)</option>`)

func selectOptions(page, id string) ([]option, error) {
	block := regexp.MustCompile(`(?s)<select[^>]*id="` + id + `".*?</select>`).FindString(page)
	if block == "" {
		return nil, fmt.Errorf("dropdown %s is missing from the product page - has the site changed?", id)
	}
	var options []option
	for _, m := range optionPattern.FindAllStringSubmatch(block, -1) {
		options = append(options, option{m[1], m[2]})
	}
	return options, nil
}

var (
	itemIDPattern = regexp.MustCompile(`id="hidd_itemid"[^>]*value="(\w+)"`)
	ssidPattern   = regexp.MustCompile(`front_dynamic\.aspx\?ssid=(\w+)`)
)

// createProject creates a project and returns the URL of its front design page.
func (c *Client) createProject(quantity int, stock string, foil bool) (string, error) {
	page, err := c.get(startPage)
	if err != nil {
		return "", err
	}
	stocks, err := selectOptions(page, "dro_paper_type")
	if err != nil {
		return "", err
	}
	code, _, _ := strings.Cut(strings.TrimSpace(stock), " ")
	i := slices.IndexFunc(stocks, func(o option) bool { return strings.HasPrefix(o.label, code) })
	if i < 0 || code == "" {
		return "", fmt.Errorf("cardstock %q is not offered", stock)
	}
	c.attachNo = stocks[i].value
	brackets, err := selectOptions(page, "dro_choosesize")
	if err != nil {
		return "", err
	}
	c.bracket = 0
	for _, o := range brackets {
		if size, err := strconv.Atoi(o.value); err == nil && size >= quantity && (c.bracket == 0 || size < c.bracket) {
			c.bracket = size
		}
	}
	if c.bracket == 0 {
		return "", fmt.Errorf("%d cards does not fit any bracket", quantity)
	}
	item := itemIDPattern.FindStringSubmatch(page)
	if item == nil {
		return "", errors.New("product ID is missing from the product page - has the site changed?")
	}

	params := url.Values{
		"itemid": {item[1]}, "packid": {packingNo}, "attachno": {c.attachNo},
		"pcs": {strconv.Itoa(c.bracket)}, "qty": {"1"}, "processno": {processNo},
	}
	if foil {
		params.Set("producteffectno", foilEffectNo)
	}
	r, err := c.request(http.MethodGet, "/products/pro_item_process_flow.aspx?"+params.Encode(), "", nil, http.StatusOK)
	if err != nil {
		return "", err
	}
	match := ssidPattern.FindStringSubmatch(r.finalURL.String())
	if match == nil {
		return "", fmt.Errorf("project was not created - ended up at %s", r.finalURL)
	}
	c.ssid = match[1]
	return r.finalURL.String(), nil
}

type parameters struct {
	Base struct {
		PixelInfo, ProductCode, ProductDesign string
	}
	ChangeDesignCount struct{ Url string }
}

func pageParameters(page string) (parameters, error) {
	var p parameters
	if err := json.Unmarshal([]byte(formFields(page).Get("hdParameter")), &p); err != nil {
		return p, fmt.Errorf("design page has no usable hdParameter - the session may have expired: %w", err)
	}
	return p, nil
}

// setDesignCount sets how many cards there are and how many different designs this face has.
func (c *Client) setDesignCount(facePage string, quantity, designs int) error {
	page, err := c.get(facePage)
	if err != nil {
		return err
	}
	p, err := pageParameters(page)
	if err != nil {
		return err
	}
	target, err := resolve(facePage, p.ChangeDesignCount.Url)
	if err != nil {
		return err
	}
	front := strings.Contains(target, "mode_nf.aspx")
	target += fmt.Sprintf("&rm=%d", rand.IntN(1_000_000))
	overrides := map[string]string{
		"hidd_totalcount":   strconv.Itoa(quantity),
		"hidd_design_count": strconv.Itoa(designs),
		"hidd_mode":         "ImageText",
	}
	if front {
		overrides["hidd_material_no"] = c.attachNo
		overrides["hidd_packing_no"] = packingNo
		overrides["txt_card_number"] = strconv.Itoa(quantity)
		overrides["dro_total_count"] = strconv.Itoa(c.bracket)
	}
	_, err = c.postback(target, "", "btn_next_step", overrides, http.StatusOK)
	return err
}

type upload struct {
	id   string
	info json.RawMessage // passed back to the site unchanged
}

// upload sends an image (unless the site already has it) and registers it with the project.
func (c *Client) upload(filename string, data []byte, mimeType, face string) (upload, error) {
	sum := fmt.Sprintf("%X", sha1.Sum(data))
	r, err := c.postForm(fileSite+"/uploader/ck_product.ashx", url.Values{"co": {sum}}, http.StatusOK)
	if err != nil {
		return upload{}, err
	}
	info := strings.TrimSpace(r.body)
	if strings.HasPrefix(info, "<") {
		return upload{}, errors.New("the upload server refused the duplicate check")
	}
	if info == "" || info == "UpError" {
		if info, err = c.sendFile(filename, data, mimeType, face); err != nil {
			return upload{}, err
		}
	}
	var parsed struct{ ID string }
	if err := json.Unmarshal([]byte(info), &parsed); err != nil || parsed.ID == "" {
		return upload{}, fmt.Errorf("unexpected upload details for %s: %.200s", filename, info)
	}
	result := upload{parsed.ID, json.RawMessage(info)}
	_, err = c.postback("/design/dn_update_transition_data.aspx?ssid="+c.ssid, "", "btn_updateTransitionData",
		map[string]string{
			"hiddLayer":              face,
			"hidd_image_list":        compact([]json.RawMessage{result.info}),
			"hidd_allowRepeatUpload": "Y",
		}, http.StatusOK)
	return result, err
}

func (c *Client) sendFile(filename string, data []byte, mimeType, face string) (string, error) {
	serverTime, err := c.get("/api/common/getdatetime.ashx")
	if err != nil {
		return "", err
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="fileData"; filename="%s"`,
		strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\r", "", "\n", "").Replace(filename)))
	header.Set("Content-Type", mimeType)
	part, err := form.CreatePart(header)
	if err != nil {
		return "", err
	}
	part.Write(data) // writes to a bytes.Buffer cannot fail
	for _, f := range []field{
		{"un", ""}, {"layer", face}, {"st", strings.ReplaceAll(strings.TrimSpace(serverTime), "-", "/")},
		{"pt", "0"}, {"ip", ""},
	} {
		form.WriteField(f.name, f.value)
	}
	form.Close()
	r, err := c.request(http.MethodPost, "/uploader/up_product.aspx", form.FormDataContentType(), body.Bytes(), http.StatusOK)
	if err != nil {
		return "", err
	}
	info := formFields(r.body).Get("hidd_image_info")
	if info == "" {
		return "", fmt.Errorf("upload of %s was rejected", filename)
	}
	return info, nil
}

// place asks the server to fit an uploaded image to a slot, and returns the slot's crop info.
func (c *Client) place(image upload, slot int, face string, p parameters) (json.RawMessage, error) {
	var pixels struct{ ProductWidth, ProductHeight, Resolution json.Number }
	if err := json.Unmarshal([]byte(p.Base.PixelInfo), &pixels); err != nil {
		return nil, fmt.Errorf("unreadable PixelInfo: %w", err)
	}
	result, err := c.ajax("dn_product_analysis_photo.aspx", ajaxBody([]field{
		{"photoindex", strconv.Itoa(slot)},
		{"width", pixels.ProductWidth.String()},
		{"height", pixels.ProductHeight.String()},
		{"dpi", pixels.Resolution.String()},
		{"auto", "Y"},
		{"scale", "1"},
		{"source", compact(image.info)},
		{"filter", ""},
		{"productCode", p.Base.ProductCode},
		{"designCode", p.Base.ProductDesign},
		{"face", face},
		{"sortNo", "0"},
		{"applyMask", "N"},
		{"pix", "0"},
	}))
	if err != nil {
		return nil, err
	}
	var analysis struct{ CropInfo json.RawMessage }
	if err := json.Unmarshal([]byte(result), &analysis); err != nil || analysis.CropInfo == nil {
		return nil, fmt.Errorf("the site could not place an image in %s slot %d: %.200s", face, slot, result)
	}
	return analysis.CropInfo, nil
}

func (c *Client) keep(fields []field) error {
	result, err := c.ajax("dn_keep_transition_data.aspx", ajaxBody(fields))
	if err == nil && result != "SUCCESS" {
		err = fmt.Errorf("the site did not accept the design: %.200s", result)
	}
	return err
}

// fillFace uploads and places one image per design, advances past the face's design and text pages,
// and returns the URL of the following page.
func (c *Client) fillFace(target, face string, cards []cardImage) (string, error) {
	page, err := c.get(target)
	if err != nil {
		return "", err
	}
	p, err := pageParameters(page)
	if err != nil {
		return "", err
	}
	uploads := map[cardImage]upload{}
	seen := map[string]bool{}
	var images []json.RawMessage
	var crops [][]json.RawMessage
	for slot, card := range cards {
		filename := filepath.Base(card.path)
		image, done := uploads[card]
		if !done {
			c.log("  uploading %s", filename)
			data, mimeType, err := prepareImage(card)
			if err != nil {
				return "", err
			}
			if image, err = c.upload(filename, data, mimeType, face); err != nil {
				return "", err
			}
			uploads[card] = image
			if !seen[image.id] {
				seen[image.id] = true
				images = append(images, image.info)
			}
		}
		c.log("  %s %d/%d: %s", face, slot+1, len(cards), filename)
		crop, err := c.place(image, slot, face, p)
		if err != nil {
			return "", err
		}
		crops = append(crops, []json.RawMessage{crop})
	}

	designModePage, _, _ := strings.Cut(p.ChangeDesignCount.Url, "?")
	if err := c.keep([]field{
		{face + "CropInfo", compact(crops)},
		{face + "ImageList", compact(images)},
		{face + "DesignModePage", designModePage},
		{"expand", "null"},
		{"mapinfo", "[]"},
	}); err != nil {
		return "", err
	}
	textPage, err := c.nextStep(target, page)
	if err != nil {
		return "", err
	}
	// no text on any card: one empty entry per design, joined with U+25C7
	if err := c.keep([]field{{face + "TextInfo", strings.Repeat("\u25c7", len(cards)-1)}}); err != nil {
		return "", err
	}
	return c.nextStep(textPage, "")
}

// autofill fills a new project with one card per entry of fronts and backs,
// and returns the URL of the preview page.
func (c *Client) autofill(stock string, foil bool, fronts, backs []cardImage) (string, error) {
	quantity := len(fronts)
	if len(slices.Compact(slices.Clone(backs))) == 1 {
		backs = backs[:1] // the site's "same image on every card" mode
	}

	front, err := c.createProject(quantity, stock, foil)
	if err != nil {
		return "", err
	}
	c.log("Created project %s (up to %d cards)", c.ssid, c.bracket)
	if err := c.setDesignCount(front, quantity, quantity); err != nil {
		return "", err
	}
	back, err := c.fillFace(front, "front", fronts)
	if err != nil {
		return "", err
	}
	if err := c.setDesignCount(back, quantity, len(backs)); err != nil {
		return "", err
	}
	return c.fillFace(back, "back", backs)
}

func (c *Client) isLoggedIn() (bool, error) {
	page, err := c.get("/design/dn_temporary_designes.aspx")
	return strings.Contains(page, "logout.aspx"), err
}

func (c *Client) save(name string) error {
	result, err := c.ajax("dn_project_save.aspx", "&name="+jsEscape(strings.ReplaceAll(name, "+", "%2b")))
	if err == nil && result != "SUCCESS" {
		err = fmt.Errorf("the project was not saved (is the login cookie still valid?): %.200s", result)
	}
	return err
}
