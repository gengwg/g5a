//nolint:testpackage // platform command selection is the behavior under test
package grafanatui

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestBrowserCommandUsesPlatformLauncher(t *testing.T) {
	t.Parallel()

	const panelURL = "https://grafana.example.com/d/overview?viewPanel=42"
	tests := []struct {
		name     string
		goos     string
		wantName string
		wantArgs []string
	}{
		{name: "linux", goos: linuxPlatform, wantName: "xdg-open", wantArgs: []string{panelURL}},
		{name: "mac", goos: "darwin", wantName: "open", wantArgs: []string{panelURL}},
		{
			name: "windows", goos: windowsPlatform, wantName: "rundll32",
			wantArgs: []string{"url.dll,FileProtocolHandler", panelURL},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			name, args, err := browserCommand(test.goos, panelURL)
			if err != nil {
				t.Fatal(err)
			}
			if name != test.wantName || !slices.Equal(args, test.wantArgs) {
				t.Fatalf("command = %q %q, want %q %q", name, args, test.wantName, test.wantArgs)
			}
		})
	}
}

func TestOpenInBrowserDoesNotCancelLauncher(t *testing.T) {
	dir := t.TempDir()
	capture := filepath.Join(dir, "capture.txt")
	launcher := filepath.Join(dir, "xdg-open")
	if err := os.WriteFile(launcher, []byte("#!/bin/sh\nprintf '%s\\n' \"$1\" > "+capture+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	if err := openInBrowser("https://grafana.example.com/d/overview?viewPanel=42"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		body, err := os.ReadFile(capture)
		if err == nil && len(body) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("browser launcher was canceled before writing its capture")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestBrowserCommandRejectsUnsafeURLs(t *testing.T) {
	t.Parallel()

	for _, rawURL := range []string{
		"file:///tmp/panel", "javascript:alert(1)", "https://user:secret@grafana.example.com/d/a",
	} {
		if _, _, err := browserCommand("linux", rawURL); err == nil {
			t.Errorf("browserCommand accepted %q", rawURL)
		}
	}
}
