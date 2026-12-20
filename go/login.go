package main

// Signing in: the site's login form has a reCAPTCHA, so a person signs in, in a real browser window,
// and the client keeps the resulting cookies. It never sees the password.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const loginPage = site + "/login.aspx"

// extraBrowserArgs lets the tests run the browser hidden.
var extraBrowserArgs []string

// sessionPath is where -login keeps the session.
func sessionPath() (string, error) {
	dir, err := os.UserConfigDir()
	return filepath.Join(dir, "mpc-client", "session"), err
}

// saveSession writes the cookies so that only this user can read them.
func saveSession(path, cookie string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	// a new file gets these permissions even if an old session file had looser ones
	file, err := os.CreateTemp(filepath.Dir(path), "session-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.WriteString(cookie + "\n")
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

// removeProfile retries because Windows won't delete files that the closing browser still has open.
func removeProfile(dir string, log func(string, ...any)) {
	var err error
	for range 50 {
		if err = os.RemoveAll(dir); err == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	log("warning: could not delete the temporary browser profile, which holds your session: %s", dir)
}

type browserCookie struct {
	Name, Value, Domain string
}

// cookieHeader joins the site's cookies into the form of a Cookie header.
func cookieHeader(cookies []browserCookie) string {
	var pairs []string
	for _, c := range cookies {
		domain := strings.TrimPrefix(c.Domain, ".")
		if (domain == "makeplayingcards.com" || domain == "www.makeplayingcards.com") && sendable(c.Value) {
			pairs = append(pairs, c.Name+"="+c.Value)
		}
	}
	slices.Sort(pairs)
	return strings.Join(pairs, "; ")
}

// browserLogin opens url in a browser with an empty, temporary profile, and waits until signedIn accepts
// the site's cookies.
func browserLogin(ctx context.Context, browser, url string, signedIn func(cookie string) (bool, error), log func(string, ...any)) (string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// a Windows browser run from WSL needs its profile in Windows, and its messages relayed
	relay := underWSL && strings.HasSuffix(strings.ToLower(browser), ".exe")
	// not /tmp, which some packaged browsers can't use
	base, err := os.UserCacheDir()
	if relay {
		temp := output(windowsTool("powershell.exe", "WindowsPowerShell/v1.0"), "-NoProfile", "-Command", "[IO.Path]::GetTempPath()")
		if base = output("wslpath", "-u", temp); temp == "" || base == "" {
			err = errors.New("could not find the Windows temporary folder")
		}
	}
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(base, 0o700); err != nil {
		return "", err
	}
	profile, err := os.MkdirTemp(base, "mpc-client-login-*")
	if err != nil {
		return "", err
	}
	defer removeProfile(profile, log)

	profileArgument := profile
	if relay {
		profileArgument = output("wslpath", "-w", profile)
	}
	var stderr bytes.Buffer
	args := append([]string{"--user-data-dir=" + profileArgument, "--no-first-run", "--no-default-browser-check",
		"--remote-debugging-port=0", "--remote-allow-origins=http://localhost"}, extraBrowserArgs...)
	command := exec.CommandContext(ctx, browser, append(args, url)...)
	command.Stderr = &stderr
	command.WaitDelay = 5 * time.Second
	if err := command.Start(); err != nil {
		return "", err
	}
	exited := make(chan struct{})
	go func() { command.Wait(); close(exited) }()
	defer func() { cancel(); <-exited }()

	closed := func(connected bool) error {
		if ctx.Err() != nil {
			return errors.New("gave up waiting for you to sign in")
		}
		if connected {
			return errors.New("the browser was closed before you had signed in")
		}
		lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
		return fmt.Errorf("the browser did not start: %s", lines[len(lines)-1])
	}

	// the browser writes the port and path of its control socket here
	var port, path string
	for deadline := time.Now().Add(30 * time.Second); ; {
		data, _ := os.ReadFile(filepath.Join(profile, "DevToolsActivePort"))
		var complete bool
		if port, path, complete = strings.Cut(strings.TrimSpace(string(data)), "\n"); complete {
			break
		}
		if time.Now().After(deadline) {
			return "", errors.New("the browser did not open its control port")
		}
		select {
		case <-exited:
			return "", closed(false)
		case <-time.After(100 * time.Millisecond):
		}
	}
	browserControl, err := dialBrowser(port, strings.TrimSpace(path), relay)
	if err != nil {
		return "", fmt.Errorf("could not control the browser: %w", err)
	}
	defer browserControl.close()
	// ask the browser to quit, so that all its processes let go of the profile
	defer func() {
		var ignored struct{}
		browserControl.call([]byte(`{"id":0,"method":"Browser.close"}`), &ignored)
		select {
		case <-exited:
		case <-time.After(5 * time.Second):
		}
	}()

	checked, checkedAt := "", time.Time{}
	for id := 1; ; id++ {
		var response struct {
			ID     int
			Result struct{ Cookies []browserCookie }
		}
		request, _ := json.Marshal(map[string]any{"id": id, "method": "Storage.getCookies"})
		if err := browserControl.call(request, &response); err != nil || response.ID != id {
			return "", closed(true)
		}
		// ask the site when its cookies change, and now and then in case signing in didn't change them
		cookie := cookieHeader(response.Result.Cookies)
		if cookie != "" && (cookie != checked || time.Since(checkedAt) > 10*time.Second) {
			ok, err := signedIn(cookie)
			if err != nil {
				return "", err
			}
			if ok {
				return cookie, nil
			}
			checked, checkedAt = cookie, time.Now()
		}
		select {
		case <-exited:
			return "", closed(true)
		case <-ctx.Done():
			return "", closed(true)
		case <-time.After(3 * time.Second):
		}
	}
}

// login has the user sign in and saves the session.
func login(ctx context.Context, browser string, log func(string, ...any)) error {
	path, err := sessionPath()
	if err != nil {
		return err
	}
	if browser == "" {
		if browser, err = findBrowser(log); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	log("Sign in to MakePlayingCards in the browser window that opens. It closes itself once you are in.")
	cookie, err := browserLogin(ctx, browser, loginPage, func(cookie string) (bool, error) {
		return newClient(cookie, log).isLoggedIn()
	}, log)
	if err != nil {
		return err
	}
	if err := saveSession(path, cookie); err != nil {
		return err
	}
	log("Signed in. The session is saved in %s - it gives access to your account, so keep it private.", path)
	return nil
}
