//nolint:exhaustruct,testpackage // drives the internal view stack
package grafanatui

import (
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// Bubble Tea answers a key with a message, so keys that arrive together all
// reach the view that is open when the first one is handled.
func TestKeysTypedTogether(t *testing.T) {
	t.Parallel()

	tests := []struct {
		keys []string
		want []string // the open views
	}{
		{keys: []string{keyEnter, "v"}, want: []string{"list", "grid", "panel"}},
		{keys: []string{keyEnter, "t"}, want: []string{"list", "grid", "panel"}},
		{keys: []string{keyEnter, keyEnter}, want: []string{"list", "grid", "panel"}},
		{keys: []string{"v", keyEnter}, want: []string{"list", "grid", "variables"}},
		{keys: []string{keyEnter, keyEsc}, want: []string{"list", "grid"}},
		{keys: []string{keyEsc, keyEnter}, want: []string{"list"}},
	}
	for _, test := range tests {
		t.Run(fmt.Sprint(test.keys), func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				defer time.Sleep(2 * testRefreshInterval)
				driver := newAppDriver(t, Options{})
				driver.together(test.keys...)
				if got := openViews(driver.app); fmt.Sprint(got) != fmt.Sprint(test.want) {
					t.Errorf("open views = %v, want %v", got, test.want)
				}

				// What is open must close before it has loaded, and the grid must still refresh.
				for len(driver.app.views) > 2 {
					driver.together(keyEsc)
				}
				driver.pump(time.Second)
				if len(driver.app.views) < 2 {
					return
				}
				driver.results = 0
				driver.pump(3 * testRefreshInterval)
				if driver.results < 2 {
					t.Errorf("grid was queried %d times in 3 intervals after closing", driver.results)
				}
			})
		})
	}
}

// Both keys are for the picker. The second one must not act on the view below,
// here a grid that is loaded only when the panel above it closes.
func TestKeysTypedTogetherInPicker(t *testing.T) {
	t.Parallel()

	for picker, key := range map[string]string{"v": keyEsc, "t": keyEnter} {
		t.Run(picker, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				defer time.Sleep(2 * testRefreshInterval)
				driver := newAppDriver(t, Options{InitialPanelID: 1})
				driver.key(picker)
				driver.together(key, key)
				driver.pump(time.Second)
				if got := openViews(driver.app); fmt.Sprint(got) != "[list grid panel]" {
					t.Errorf("open views = %v, want the panel", got)
				}
			})
		})
	}
}

// together hands every key to the app before any of their messages, and leaves
// the answers to later requests waiting.
func (d *appDriver) together(keys ...string) {
	commands := make([]tea.Cmd, 0, len(keys))
	for _, name := range keys {
		_, command := d.app.Update(keyMessage(name))
		commands = append(commands, command)
	}
	for _, command := range commands {
		_, next := d.app.Update(command())
		runCommands(next, d.messages)
	}
}

func openViews(app *App) []string {
	names := make([]string, 0, len(app.views))
	for _, open := range app.views {
		switch open.(type) {
		case *dashboardListView:
			names = append(names, "list")
		case *dashboardView:
			names = append(names, "grid")
		case *panelView:
			names = append(names, "panel")
		case *variablePickerView:
			names = append(names, "variables")
		case *timeRangePickerView:
			names = append(names, "time")
		}
	}

	return names
}
