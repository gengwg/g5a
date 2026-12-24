//nolint:exhaustruct,testpackage // drives the internal view stack with partial fixtures
package grafanatui

import (
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/gengwg/g5a/grafana"
)

const testRefreshInterval = 10 * time.Second

// Every open dashboard keeps exactly one refresh timer, whatever the user does,
// and only the visible one queries.
// A second timer that is accepted reschedules itself forever.
func TestOneRefreshTimerPerDashboard(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		options    Options
		act        func(driver *appDriver)
		dashboards int
	}{
		{name: "idle", act: func(*appDriver) {}, dashboards: 1},
		{
			name: "drill-down", dashboards: 2,
			act: func(driver *appDriver) { driver.push(newDashboardView(driver.app.client, "b")) },
		},
		{
			name: "drill-down to the same dashboard", dashboards: 2,
			act: func(driver *appDriver) { driver.push(newDashboardView(driver.app.client, "a")) },
		},
		{
			name: "drill-down and back", dashboards: 1,
			act: func(driver *appDriver) {
				for range 3 {
					driver.push(newDashboardView(driver.app.client, "b"))
					driver.key("esc")
				}
			},
		},
		{
			name: "zoom, drill-down and zoom", dashboards: 2,
			act: func(driver *appDriver) {
				driver.key("enter")
				driver.push(newDashboardView(driver.app.client, "a"))
				driver.push(newPanelView(driver.app.client, "a"))
			},
		},
		{
			name: "manual refresh", dashboards: 1,
			act: func(driver *appDriver) {
				for range 5 {
					driver.key("r")
				}
			},
		},
		{
			name: "variable and time changes", dashboards: 1,
			act: func(driver *appDriver) {
				for index := range 3 {
					driver.send(setVariablesMsg{values: map[string]string{"env": strconv.Itoa(index)}})
					driver.send(setTimeRangeMsg{timeRange: grafana.TimeRange{From: fmt.Sprintf("now-%dh", index+2), To: "now"}})
				}
			},
		},
		{
			name: "time change while zoomed", dashboards: 1,
			act: func(driver *appDriver) {
				driver.key("enter")
				driver.send(setTimeRangeMsg{timeRange: grafana.TimeRange{From: "now-3h", To: "now"}})
				driver.key("esc")
			},
		},
		{
			name: "zoom before a time change resolves", dashboards: 1,
			act: func(driver *appDriver) {
				_, resolve := driver.app.Update(setTimeRangeMsg{timeRange: grafana.TimeRange{From: "now-3h", To: "now"}})
				driver.key("enter")
				runCommands(resolve, driver.messages)
				driver.pump(time.Second)
				driver.key("esc")
			},
		},
		{
			name: "direct panel link and a second panel", dashboards: 1, options: Options{InitialPanelID: 1},
			act: func(driver *appDriver) { driver.push(newPanelView(driver.app.client, "a")) },
		},
		{
			name: "direct panel link and back", dashboards: 1, options: Options{InitialPanelID: 1},
			act: func(driver *appDriver) { driver.key("esc") },
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				// The clock stops when the test returns; let pending timers fire first.
				defer time.Sleep(2 * testRefreshInterval)
				driver := newAppDriver(t, test.options)
				test.act(driver)
				driver.pump(testRefreshInterval) // Timers replaced above fire once more.
				for interval := range 4 {
					driver.results = 0
					if ticks := driver.pump(testRefreshInterval); ticks != test.dashboards {
						t.Fatalf("interval %d: %d refresh ticks, want one for each of %d dashboards",
							interval+1, ticks, test.dashboards)
					}
					if driver.results != 1 {
						t.Fatalf("interval %d: the visible panel was queried %d times, want once",
							interval+1, driver.results)
					}
				}
			})
		})
	}
}

// A link can open one panel of a dashboard that is not open itself.
func TestLinkedPanelRefreshes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		act  func(driver *appDriver)
	}{
		{name: "visible", act: func(*appDriver) {}},
		{name: "below a picker", act: func(driver *appDriver) { driver.key("t") }},
		{name: "after a drill-down and back", act: func(driver *appDriver) {
			driver.push(newDashboardView(driver.app.client, "c"))
			driver.key(keyEsc)
		}},
		{name: "second panel of the same dashboard", act: func(driver *appDriver) {
			driver.push(newPanelView(driver.app.client, "b"))
		}},
		{name: "closed", act: func(driver *appDriver) { driver.key(keyEsc) }}, // Only the grid below.
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				defer time.Sleep(2 * testRefreshInterval)
				driver := newAppDriver(t, Options{})
				driver.push(newPanelView(driver.app.client, "b"))
				test.act(driver)
				driver.pump(testRefreshInterval)
				driver.results = 0
				driver.pump(4 * testRefreshInterval)
				if driver.results != 4 {
					t.Errorf("visible panel was queried %d times in 4 intervals", driver.results)
				}
			})
		})
	}
}

// appDriver runs an App the way Bubble Tea does, on a synctest clock.
type appDriver struct {
	app      *App
	messages chan tea.Msg
	results  int
}

func newAppDriver(t *testing.T, options Options) *appDriver {
	t.Helper()

	driver := &appDriver{messages: make(chan tea.Msg, 1<<16)}
	client, err := grafana.NewClient(
		"https://grafana.example.com", grafana.WithHTTPClient(&http.Client{Transport: fakeDashboards{}}),
	)
	if err != nil {
		t.Fatal(err)
	}
	options.DashboardUID, options.Refresh, options.RefreshSet = "a", testRefreshInterval, true
	driver.app = NewApp(client, options)
	runCommands(driver.app.Init(), driver.messages)
	driver.pump(time.Second)

	return driver
}

// pump handles messages for a while and returns how many refresh ticks arrived.
func (d *appDriver) pump(duration time.Duration) int {
	ticks := 0
	deadline := time.After(duration)
	for {
		select {
		case message := <-d.messages:
			switch message.(type) {
			case dashboardRefreshMsg:
				ticks++
			case dashboardPanelDataMsg, panelDataMsg:
				d.results++
			}
			_, command := d.app.Update(message)
			runCommands(command, d.messages)
		case <-deadline:
			return ticks
		}
	}
}

func (d *appDriver) send(message tea.Msg) {
	d.messages <- message
	d.pump(time.Second)
}

func (d *appDriver) push(next view) { d.send(pushDrilldownViewMsg{v: next}) }

func (d *appDriver) key(name string) { d.send(keyMessage(name)) }

func keyMessage(name string) tea.KeyMsg {
	switch name {
	case keyEsc:
		return tea.KeyMsg{Type: tea.KeyEsc}
	case keyEnter:
		return tea.KeyMsg{Type: tea.KeyEnter}
	default:
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(name)}
	}
}

// fakeDashboards serves one-panel dashboards without a network, which a
// synctest bubble cannot wait for.
type fakeDashboards struct{}

func (fakeDashboards) RoundTrip(request *http.Request) (*http.Response, error) {
	if err := request.Context().Err(); err != nil {
		return nil, err
	}
	body := `{"results":{"A":{"frames":[{
		"schema":{"refId":"A","fields":[{"name":"Value","type":"number"}]},"data":{"values":[[1]]}
	}]}}}`
	switch {
	case request.URL.Path == "/api/datasources":
		body = `[{"uid":"prom1","name":"Prometheus","type":"prometheus"}]`
	case strings.HasPrefix(request.URL.Path, "/api/dashboards/uid/"):
		body = `{"dashboard":{"title":"Fixture",
			"templating":{"list":[{"name":"env","type":"textbox","current":{"value":"prod"}}]},
			"panels":[{"id":1,"type":"stat","title":"Panel","gridPos":{"w":12,"h":4},
				"datasource":{"type":"prometheus","uid":"prom1"},"targets":[{"refId":"A","expr":"up"}]}]
		}}`
	}

	return &http.Response{
		StatusCode: http.StatusOK, Header: http.Header{}, Request: request,
		Body: io.NopCloser(strings.NewReader(body)),
	}, nil
}
