package main

// Choosing a browser for -login. It has to be built on Chromium, which the client can read cookies from;
// Firefox and Safari can't be used. Under WSL, the user's browser is the Windows one.

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

var underWSL = func() bool {
	release, err := os.ReadFile("/proc/sys/kernel/osrelease")
	return err == nil && strings.Contains(strings.ToLower(string(release)), "microsoft")
}()

// windowsTool finds a program in Windows from either Windows or WSL, where PATH may not include it.
func windowsTool(name, folder string) string {
	if path, err := exec.LookPath(name); err == nil {
		return path
	}
	return filepath.Join("/mnt/c/Windows/System32", folder, name)
}

func output(name string, args ...string) string {
	data, _ := exec.Command(name, args...).Output()
	return strings.TrimSpace(string(data))
}

// Linux: the desktop entry of the default browser, to the names of its program.
func linuxPrograms(desktop string) []string {
	for _, known := range []struct {
		entry    string
		programs []string
	}{
		{"google-chrome", []string{"google-chrome", "google-chrome-stable"}},
		{"chromium", []string{"chromium", "chromium-browser"}},
		{"microsoft-edge", []string{"microsoft-edge", "microsoft-edge-stable"}},
		{"brave", []string{"brave-browser", "brave"}},
		{"vivaldi", []string{"vivaldi", "vivaldi-stable"}},
	} {
		if strings.Contains(desktop, known.entry) {
			return known.programs
		}
	}
	return nil
}

var macApps = map[string]string{
	"com.google.chrome": "Google Chrome", "org.chromium.chromium": "Chromium", "com.microsoft.edgemac": "Microsoft Edge",
	"com.brave.browser": "Brave Browser", "com.vivaldi.vivaldi": "Vivaldi",
}

// macApp names the default browser's app from the LaunchServices preferences in JSON.
func macApp(preferences []byte) string {
	var x struct {
		Handlers []struct {
			Scheme string `json:"LSHandlerURLScheme"`
			Bundle string `json:"LSHandlerRoleAll"`
		} `json:"LSHandlers"`
	}
	if json.Unmarshal(preferences, &x) != nil {
		return ""
	}
	for _, h := range x.Handlers {
		if h.Scheme == "https" {
			return macApps[strings.ToLower(h.Bundle)]
		}
	}
	return "" // Safari, which records nothing until changed
}

var (
	chromiumProgID = regexp.MustCompile(`^(ChromeB?D?S?HTML|ChromiumHTM|MSEdge[A-Za-z]*HTM|BraveHTML|VivaldiHTM)`)
	regValue       = regexp.MustCompile(`REG_(?:EXPAND_)?SZ\s+(.+)`)
	exeInCommand   = regexp.MustCompile(`(?i)^"?([A-Z]:\\[^"]+?\.exe)`)
)

// windowsDefault returns the Windows path of the default browser, if it will do.
func windowsDefault(query func(key string, value ...string) string) string {
	value := func(out string) string {
		if m := regValue.FindStringSubmatch(out); m != nil {
			return strings.TrimSpace(m[1])
		}
		return ""
	}
	id := value(query(`HKCU\Software\Microsoft\Windows\Shell\Associations\UrlAssociations\https\UserChoice`, "/v", "ProgId"))
	if !chromiumProgID.MatchString(id) {
		return ""
	}
	if m := exeInCommand.FindStringSubmatch(value(query(`HKCR\`+id+`\shell\open\command`, "/ve"))); m != nil {
		return m[1]
	}
	return ""
}

// defaultBrowser returns the program of the user's default browser, or "" if it is missing or unsuitable.
func defaultBrowser() string {
	switch {
	case runtime.GOOS == "windows" || underWSL:
		path := windowsDefault(func(key string, value ...string) string {
			return output(windowsTool("reg.exe", ""), append([]string{"query", key}, value...)...)
		})
		if path != "" && underWSL {
			path = output("wslpath", "-u", path)
		}
		if path != "" && fileExists(path) {
			return path
		}
	case runtime.GOOS == "darwin":
		home, _ := os.UserHomeDir()
		app := macApp([]byte(output("plutil", "-convert", "json", "-o", "-",
			filepath.Join(home, "Library/Preferences/com.apple.LaunchServices/com.apple.launchservices.secure.plist"))))
		for _, root := range []string{"/Applications", filepath.Join(home, "Applications")} {
			if path := filepath.Join(root, app+".app", "Contents", "MacOS", app); app != "" && fileExists(path) {
				return path
			}
		}
	default:
		for _, name := range linuxPrograms(output("xdg-settings", "get", "default-web-browser")) {
			if path, err := exec.LookPath(name); err == nil {
				return path
			}
		}
	}
	return ""
}

// browserPlaces lists where browsers that can do this are usually installed, apart from the PATH.
func browserPlaces(system string) []string {
	var places []string
	switch system {
	case "darwin":
		home, _ := os.UserHomeDir()
		for _, root := range []string{"/Applications", filepath.Join(home, "Applications")} {
			for _, app := range []string{"Google Chrome", "Chromium", "Microsoft Edge", "Brave Browser"} {
				places = append(places, filepath.Join(root, app+".app", "Contents", "MacOS", app))
			}
		}
	case "windows", "wsl":
		programs := []string{"Google/Chrome/Application/chrome.exe", "Microsoft/Edge/Application/msedge.exe"}
		roots := []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("LocalAppData")}
		if system == "wsl" {
			roots = []string{"/mnt/c/Program Files", "/mnt/c/Program Files (x86)"}
		}
		for _, program := range programs {
			for _, root := range slices.DeleteFunc(slices.Clone(roots), func(r string) bool { return r == "" }) {
				places = append(places, filepath.Join(root, program))
			}
		}
	}
	return places
}

// findBrowser prefers the user's default browser, then any other suitable one.
func findBrowser(log func(string, ...any)) (string, error) {
	if path := defaultBrowser(); path != "" {
		return path, nil
	}
	found := func(path string) (string, error) {
		log("Your default browser can't be used for this, so using %s", path)
		return path, nil
	}
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "microsoft-edge"} {
		if path, err := exec.LookPath(name); err == nil {
			return found(path)
		}
	}
	system := runtime.GOOS
	if underWSL {
		system = "wsl"
	}
	for _, path := range browserPlaces(system) {
		if fileExists(path) {
			return found(path)
		}
	}
	// one that Selenium downloaded
	if home, err := os.UserHomeDir(); err == nil {
		downloaded, _ := filepath.Glob(filepath.Join(home, ".cache/selenium/chrome/*/*/chrome"))
		if len(downloaded) > 0 {
			return found(downloaded[len(downloaded)-1])
		}
	}
	return "", errors.New("no Chrome, Chromium, Edge or Brave found; install one, or name it with -browser")
}
