//nolint:exhaustruct,testpackage // refresh state is internal and needs only partial fixtures
package grafanatui

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/gengwg/g5a/grafana"
)

// A query slower than the refresh interval must be left to finish, while the
// other panels keep refreshing.
func TestDashboardAutoRefreshLeavesRunningQueries(t *testing.T) {
	t.Parallel()

	client, slowQueries, fastQueries, release := newSlowPanelClient(t)
	view := newSlowPanelDashboard(t, client)
	messages := make(chan tea.Msg, 16)

	runCommands(view.startRefresh(), messages)
	view.Update(receiveMessage(t, messages))
	if view.results["fast"] == nil || !view.loading["slow"] {
		t.Fatal("fixture did not leave only the slow panel loading")
	}

	for range 3 {
		_, command := view.Update(refreshTick(view))
		runCommands(command, messages)
		view.Update(receiveMessage(t, messages))
	}
	if got := fastQueries.Load(); got != 4 {
		t.Errorf("fast panel queried %d times, want 4", got)
	}

	release()
	view.Update(receiveMessage(t, messages))
	if got := slowQueries.Load(); got != 1 {
		t.Errorf("slow panel queried %d times, want 1", got)
	}
	if view.results["slow"] == nil || view.errors["slow"] != nil || view.loading["slow"] {
		t.Errorf("slow result was lost: error=%v loading=%v", view.errors["slow"], view.loading["slow"])
	}
}

func TestDashboardManualRefreshRestartsRunningQueries(t *testing.T) {
	t.Parallel()

	client, slowQueries, _, release := newSlowPanelClient(t)
	view := newSlowPanelDashboard(t, client)
	messages := make(chan tea.Msg, 16)
	runCommands(view.startRefresh(), messages)
	waitForQueries(t, slowQueries, 1)

	_, command := view.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
	runCommands(command, messages)
	waitForQueries(t, slowQueries, 2)

	release()
	for view.loading["slow"] {
		view.Update(receiveMessage(t, messages))
	}
	if view.results["slow"] == nil || view.errors["slow"] != nil {
		t.Errorf("restarted query was lost: error=%v", view.errors["slow"])
	}
}

func TestPanelAutoRefreshLeavesRunningQuery(t *testing.T) {
	t.Parallel()

	_, _, panel := newRefreshTestStack()
	canceled := false
	panel.cancel = func() { canceled = true }
	panel.loading = true
	if command := panel.autoRefresh(); command != nil || canceled || panel.generation != 4 {
		t.Error("auto-refresh restarted a running panel query")
	}
}

func TestPanelRefreshKeepsShowingData(t *testing.T) {
	t.Parallel()

	_, _, panel := newRefreshTestStack()
	panel.data = numericResult(42)
	panel.autoRefresh()
	output := panel.renderContent(80, 10)
	if !strings.Contains(output, "42") || strings.Contains(output, "Loading panel data") {
		t.Errorf("refresh hid the current data:\n%s", output)
	}

	panel.handlePanelResult(panelErrorMsg{generation: panel.generation, err: errors.New("query failed")})
	if output := panel.renderContent(80, 10); !strings.Contains(output, "query failed") {
		t.Errorf("failed refresh is not visible:\n%s", output)
	}
	panel.autoRefresh()
	panel.handlePanelResult(panelDataMsg{generation: panel.generation, result: numericResult(43)})
	if output := panel.renderContent(80, 10); !strings.Contains(output, "43") {
		t.Errorf("panel did not recover after a failed refresh:\n%s", output)
	}
}

func newSlowPanelClient(t *testing.T) (client *grafana.Client, slow, fast *atomic.Int32, release func()) {
	t.Helper()

	slow, fast = new(atomic.Int32), new(atomic.Int32)
	released := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/datasources" {
			_, _ = w.Write([]byte(`[{"uid":"prom1","name":"Prometheus","type":"prometheus"}]`))
			return
		}
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), `"expr":"slow"`) {
			slow.Add(1)
			select {
			case <-released:
			case <-r.Context().Done():
				return
			}
		} else {
			fast.Add(1)
		}
		_, _ = w.Write([]byte(`{"results":{"A":{"frames":[{
			"schema":{"refId":"A","fields":[{"name":"Value","type":"number"}]},"data":{"values":[[1]]}
		}]}}}`))
	}))
	t.Cleanup(server.Close)
	var once sync.Once
	release = func() { once.Do(func() { close(released) }) }
	t.Cleanup(release) // Runs first: Close waits for blocked handlers.
	client, err := grafana.NewClient(server.URL, grafana.WithHTTPClient(server.Client()))
	if err != nil {
		t.Fatal(err)
	}

	return client, slow, fast, release
}

func newSlowPanelDashboard(t *testing.T, client *grafana.Client) *dashboardView {
	t.Helper()

	view := newDashboardView(client, "fixture")
	view.dashboard = &grafana.Dashboard{Title: "Refresh"}
	for _, name := range []string{"slow", "fast"} {
		view.instances = append(view.instances, refreshInstance(t, name))
	}

	return view
}

// refreshInstance is a panel whose key and query are both name.
func refreshInstance(t *testing.T, name string) grafana.PanelInstance {
	t.Helper()

	var target grafana.Target
	if err := target.UnmarshalJSON([]byte(`{"refId":"A","expr":"` + name + `"}`)); err != nil {
		t.Fatal(err)
	}

	return grafana.PanelInstance{Key: name, Panel: grafana.Panel{
		Type: "stat", Title: name,
		Datasource: &grafana.DatasourceRef{UID: "prom1", Type: "prometheus"},
		Targets:    []grafana.Target{target},
		GridPos:    grafana.GridPos{W: 12, H: 4},
	}}
}

// runCommands runs a command tree the way Bubble Tea does, one goroutine each.
func runCommands(command tea.Cmd, messages chan<- tea.Msg) {
	if command == nil {
		return
	}
	go func() {
		message := command()
		if batch, ok := message.(tea.BatchMsg); ok {
			for _, child := range batch {
				runCommands(child, messages)
			}
			return
		}
		messages <- message
	}()
}

func waitForQueries(t *testing.T, count *atomic.Int32, want int32) {
	t.Helper()

	deadline := time.Now().Add(5 * time.Second)
	for count.Load() < want {
		if time.Now().After(deadline) {
			t.Fatalf("server received %d queries, want %d", count.Load(), want)
		}
		time.Sleep(time.Millisecond)
	}
}

func receiveMessage(t *testing.T, messages <-chan tea.Msg) tea.Msg {
	t.Helper()

	select {
	case message := <-messages:
		return message
	case <-time.After(5 * time.Second):
		t.Fatal("no query result arrived")
		return nil
	}
}

// A query that does not answer must not keep healthy panels waiting until it
// times out.
func TestStuckQueriesReleaseTheirSlots(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		client, err := grafana.NewClient(
			"https://grafana.example.com", grafana.WithHTTPClient(&http.Client{Transport: stuckTransport{}}),
		)
		if err != nil {
			t.Fatal(err)
		}
		view := newDashboardView(client, "fixture")
		view.dashboard = &grafana.Dashboard{Title: "Stuck"}
		messages := make(chan tea.Msg, 64)
		for index := range 2 * dashboardQueryConcurrency {
			view.instances = append(view.instances, refreshInstance(t, fmt.Sprintf("stuck%d", index)))
		}
		runCommands(view.startRefresh(), messages)
		synctest.Wait() // The stuck queries now hold every slot.
		view.instances = append(view.instances, refreshInstance(t, "healthy"))
		runCommands(view.fetchIdlePanels(), messages)

		start := time.Now()
		for view.results["healthy"] == nil {
			view.Update(<-messages)
		}
		if waited := time.Since(start); waited >= panelQueryTimeout {
			t.Errorf("healthy panel waited %s for stuck queries", waited)
		}
		view.cancel()
	})
}

// stuckTransport never answers a query for a "stuck" expression.
type stuckTransport struct{}

func (stuckTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.Body != nil {
		body, _ := io.ReadAll(request.Body)
		if strings.Contains(string(body), `"expr":"stuck`) {
			<-request.Context().Done()
			return nil, request.Context().Err()
		}
	}

	return fakeDashboards{}.RoundTrip(request)
}
