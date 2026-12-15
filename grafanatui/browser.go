package grafanatui

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os/exec"
	"runtime"
	"time"
)

var (
	errUnsafeBrowserURL     = errors.New("unsafe browser URL")
	errUnsupportedBrowserOS = errors.New("unsupported operating system")
)

const (
	linuxPlatform   = "linux"
	windowsPlatform = "windows"
)

func openInBrowser(rawURL string) error {
	name, args, err := browserCommand(runtime.GOOS, rawURL)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	command := exec.CommandContext(ctx, name, args...)
	if err := command.Start(); err != nil {
		cancel()
		return fmt.Errorf("starting browser launcher: %w", err)
	}
	go func() {
		defer cancel()
		if err := command.Wait(); err != nil {
			slog.Warn("browser launcher failed", "error", err)
		}
	}()

	return nil
}

func browserCommand(goos, rawURL string) (string, []string, error) {
	parsed, err := url.ParseRequestURI(rawURL)
	if err != nil || parsed.Host == "" || parsed.User != nil ||
		(parsed.Scheme != "https" && parsed.Scheme != "http") {
		return "", nil, errUnsafeBrowserURL
	}

	switch goos {
	case linuxPlatform:
		return "xdg-open", []string{rawURL}, nil
	case "darwin":
		return "open", []string{rawURL}, nil
	case windowsPlatform:
		return "rundll32", []string{"url.dll,FileProtocolHandler", rawURL}, nil
	default:
		return "", nil, fmt.Errorf("%w: %s", errUnsupportedBrowserOS, goos)
	}
}
