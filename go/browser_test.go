package main

import (
	"strings"
	"testing"
)

func TestDefaultBrowserIsRecognised(t *testing.T) {
	registry := func(id, command string) func(string, ...string) string {
		return func(key string, _ ...string) string {
			if strings.HasPrefix(key, "HKCU") {
				return key + "\r\n    ProgId    REG_SZ    " + id
			}
			return key + "\r\n    (Default)    REG_SZ    " + command
		}
	}
	chrome := `C:\Program Files\Google\Chrome\Application\chrome.exe`
	if got := windowsDefault(registry("ChromeHTML", `"`+chrome+`" --single-argument %1`)); got != chrome {
		t.Errorf("got %q", got)
	}
	if got := windowsDefault(registry("FirefoxURL-308046B0AF4A39CB", `"C:\firefox.exe" -osint`)); got != "" {
		t.Errorf("Firefox can't be used, got %q", got)
	}
	if got := linuxPrograms("chromium_chromium.desktop"); len(got) == 0 || got[0] != "chromium" {
		t.Error(got)
	}
	if linuxPrograms("firefox.desktop") != nil {
		t.Error("Firefox can't be used")
	}
	mac := `{"LSHandlers":[{"LSHandlerURLScheme":"mailto","LSHandlerRoleAll":"com.apple.mail"},
		{"LSHandlerURLScheme":"https","LSHandlerRoleAll":"com.microsoft.edgemac"}]}`
	if got := macApp([]byte(mac)); got != "Microsoft Edge" {
		t.Error(got)
	}
	if macApp([]byte(`{"LSHandlers":[]}`)) != "" {
		t.Error("no handler means Safari")
	}
}
