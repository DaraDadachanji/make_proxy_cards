package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestCookieHeaderKeepsOnlyTheSites(t *testing.T) {
	got := cookieHeader([]browserCookie{
		{"b", "2", "www.makeplayingcards.com"},
		{"a", "1", ".makeplayingcards.com"},
		{"c", "3", ".google.com"},
		{"d", "4", "evilmakeplayingcards.com"},
		{"e", `{"x":1}`, ".makeplayingcards.com"},
	})
	if got != "a=1; b=2" {
		t.Errorf("got %q", got)
	}
}

func TestSaveSessionIsPrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mpc-client", "session")
	for _, cookie := range []string{"a=1", "a=2"} {
		if err := saveSession(path, cookie); err != nil {
			t.Fatal(err)
		}
		os.Chmod(path, 0o644) // the next save must tighten this again
	}
	if err := saveSession(path, "a=3"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	info, err := os.Stat(path)
	if err != nil || string(data) != "a=3\n" || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 { // Windows has no such bits
		t.Errorf("%q %v %v", data, info.Mode(), err)
	}
}

// Needs a real browser: set MPC_TEST_BROWSER to one, or to a script that runs one headless.
func TestBrowserLoginReadsCookies(t *testing.T) {
	browser := os.Getenv("MPC_TEST_BROWSER")
	if browser == "" {
		t.Skip("MPC_TEST_BROWSER is not set")
	}
	if os.Getenv("MPC_TEST_HEADLESS") != "" {
		extraBrowserArgs = []string{"--headless=new"}
		defer func() { extraBrowserArgs = nil }()
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	// any cookie from the login page will do: this checks the control of the browser, not signing in
	cookie, err := browserLogin(ctx, browser, loginPage, func(cookie string) (bool, error) {
		return cookie != "", nil
	}, t.Logf)
	if err != nil || cookie == "" {
		t.Fatalf("%q %v", cookie, err)
	}
}
