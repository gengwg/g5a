//nolint:exhaustruct,testpackage // internal view stack with empty dashboard fixtures
package grafanatui

import (
	"errors"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/gengwg/g5a/grafana"
)

// A time range picked while a panel is zoomed belongs to the dashboard, so the
// grid must show it after Esc instead of the range it had before zooming.
func TestZoomedPanelTimeRangeAppliesToDashboardOnReturn(t *testing.T) {
	t.Parallel()

	sixHours := grafana.TimeRange{From: timeSixHours, To: "now"}
	dayRange := grafana.TimeRange{From: "now-24h", To: "now"}

	dashboard := newDashboardView(nil, "fixture")
	dashboard.dashboard = &grafana.Dashboard{}
	dashboard.timeRange = sixHours

	panel := newPanelView(nil, "fixture")
	panel.dashboard = &grafana.Dashboard{}
	panel.preserveTimeRange = true
	panel.timeRange = sixHours
	picker := newTimeRangePickerView(sixHours)

	app := &App{views: []view{dashboard, panel, picker}}
	_, _ = app.Update(popAndSetTimeRangeMsg{timeRange: dayRange})
	_, _ = app.Update(popViewMsg{})

	if len(app.views) != 1 || app.views[0] != dashboard {
		t.Fatalf("expected the dashboard to be the only view, got %d views", len(app.views))
	}
	if dashboard.timeRange != dayRange {
		t.Errorf("dashboard time range = %+v, want %+v", dashboard.timeRange, dayRange)
	}
}

func TestDrilldownDoesNotInheritStartupTime(t *testing.T) {
	t.Parallel()

	explicit := newDashboardView(nil, "explicit")
	explicit.preserveTimeRange = true
	explicit.timeRange = grafana.TimeRange{From: testLast24Hours, To: "now"}
	tests := []struct {
		name          string
		destination   view
		wantFrom      string
		wantPreserved bool
	}{
		{name: "dashboard explicit", destination: explicit, wantFrom: testLast24Hours, wantPreserved: true},
		{name: "dashboard defaults", destination: newDashboardView(nil, "implicit"), wantFrom: defaultTimeFrom},
		{name: "panel defaults", destination: newPanelView(nil, "panel"), wantFrom: defaultTimeFrom},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			app := &App{
				timeRange:    grafana.TimeRange{From: "1700000000000", To: "1700003600000"},
				timeRangeSet: true,
			}
			app.Update(pushDrilldownViewMsg{v: test.destination})
			if len(app.views) == 0 || app.views[len(app.views)-1] != test.destination {
				t.Fatal("drill-down destination was not pushed")
			}
			gotRange, gotPreserved := destinationTimeRange(test.destination)
			if gotRange.From != test.wantFrom || gotRange.To != "now" || gotPreserved != test.wantPreserved {
				t.Fatalf("destination time = %#v, preserve=%v; want from=%q to=now, preserve=%v",
					gotRange, gotPreserved, test.wantFrom, test.wantPreserved)
			}
		})
	}
}

func destinationTimeRange(destination view) (grafana.TimeRange, bool) {
	switch typed := destination.(type) {
	case *dashboardView:
		return typed.timeRange, typed.preserveTimeRange
	case *panelView:
		return typed.timeRange, typed.preserveTimeRange
	default:
		return grafana.TimeRange{}, false
	}
}

func TestAppDashboardRefreshHiddenByPanelOnlyRefreshesPanel(t *testing.T) {
	t.Parallel()

	app, dashboard, panel := newRefreshTestStack()
	dashboardCanceled := false
	panelCanceled := false
	dashboard.cancel = func() { dashboardCanceled = true }
	panel.cancel = func() { panelCanceled = true }

	_, command := app.handleDashboardRefresh(refreshTick(dashboard))
	if command == nil {
		t.Fatal("refresh returned no command")
	}
	if dashboard.generation != 2 || dashboardCanceled || dashboard.loading["grid"] {
		t.Error("hidden dashboard started a refresh")
	}
	if panel.generation != 5 || !panelCanceled || !panel.loading {
		t.Error("visible panel did not start a refresh")
	}
}

func TestAppRedirectedRefreshExecutesOnlyPanelQuery(t *testing.T) {
	t.Parallel()

	client, queries := newDependentVariableClient(t)
	dashboard := newDashboardView(client, "fixture")
	dashboard.dashboard = dependentVariableDashboard(t)
	dashboard.instances = []grafana.PanelInstance{{
		Key: "grid", Panel: dashboard.dashboard.Panels[0],
	}}
	dashboard.generation = 2
	dashboard.refresh = 0
	panel := newPanelView(client, "fixture")
	panel.dashboard = dependentVariableDashboard(t)
	panel.panels = grafana.FlattenPanels(panel.dashboard.Panels)
	panel.variableValues = map[string]string{"env": "prod", "instance": "prod-a"}
	panel.variableOptions = map[string][]string{
		"env": {"prod", "dev"}, "instance": {"prod-a", "prod-b"},
	}
	panel.variablesReady = true
	panel.loading = false
	app := &App{views: []view{dashboard, panel}}

	_, command := app.handleDashboardRefresh(refreshTick(dashboard))
	for _, message := range executeImmediateCommands(command) {
		panel.Update(message)
	}
	if got := queries.forRef("A"); len(got) != 1 || got[0] != `up{instance="prod-a"}` {
		t.Errorf("panel queries = %v, want one visible-panel query", got)
	}
	if dashboard.generation != 2 || dashboard.loading["grid"] {
		t.Error("redirected command queried the hidden grid")
	}
}

func TestAppRefreshRejectsReplacedTimer(t *testing.T) {
	t.Parallel()

	app, dashboard, panel := newRefreshTestStack()
	_, _ = app.handleDashboardRefresh(dashboardRefreshMsg{view: dashboard, timer: dashboard.timer - 1})
	if dashboard.generation != 2 || panel.generation != 4 || panel.loading {
		t.Error("stale refresh changed dashboard or panel state")
	}
}

func TestAppRefreshReachesPanelBelowOverlay(t *testing.T) {
	t.Parallel()

	app, dashboard, panel := newRefreshTestStack()
	app.views = append(app.views, newTimeRangePickerView(panel.timeRange))
	_, _ = app.handleDashboardRefresh(refreshTick(dashboard))
	if dashboard.generation != 2 || panel.generation != 5 {
		t.Error("refresh did not reach the panel below its overlay")
	}
	_, _ = app.Update(panelDataMsg{requestedBy: requestedBy{panel}, generation: 5, result: numericResult(42)})
	if panel.data == nil || panel.loading {
		t.Error("overlay discarded the panel result or left the panel loading")
	}
}

// A dropped result would leave the covered view loading, and it would then
// never refresh again.
func TestAppDeliversResultsToCoveredViews(t *testing.T) {
	t.Parallel()

	app, dashboard, panel := newRefreshTestStack()
	dashboard.loading["grid"] = true
	panel.loading = true
	drilldown := newDashboardView(nil, "other")
	drilldown.generation = dashboard.generation
	app.views = append(app.views, drilldown)

	_, _ = app.Update(dashboardPanelDataMsg{
		requestedBy: requestedBy{dashboard}, key: "grid", generation: dashboard.generation, result: numericResult(1),
	})
	_, _ = app.Update(panelErrorMsg{
		requestedBy: requestedBy{panel}, generation: panel.generation, err: errors.New("query failed"),
	})
	if dashboard.loading["grid"] || dashboard.results["grid"] == nil {
		t.Error("covered dashboard is still loading")
	}
	if panel.loading || panel.err == nil {
		t.Error("covered panel is still loading")
	}
	if len(drilldown.results) != 0 {
		t.Error("drill-down received another dashboard's result")
	}
}

// Both views count their variable requests from 1, so only the requester tells
// their answers apart.
func TestAppKeepsVariablesAndDashboardsWithTheirView(t *testing.T) {
	t.Parallel()

	app, dashboard, _ := newRefreshTestStack()
	drilldown := newDashboardView(nil, "other")
	app.views = append(app.views, drilldown)
	dashboard.variableGeneration, drilldown.variableGeneration = 1, 1

	_, _ = app.Update(variablesResolvedMsg{
		requestedBy: requestedBy{dashboard}, generation: 1, defaults: map[string]string{"env": "prod"},
	})
	if dashboard.variableValues["env"] != "prod" || drilldown.variableValues != nil {
		t.Errorf("variables reached the wrong view: covered=%v drill-down=%v",
			dashboard.variableValues, drilldown.variableValues)
	}

	closed := newDashboardView(nil, "closed")
	_, command := app.Update(dashboardLoadedMsg{
		requestedBy: requestedBy{closed}, dashboard: &grafana.Dashboard{Title: "Closed"},
	})
	if command != nil || closed.dashboard != nil || drilldown.dashboard != nil {
		t.Error("a closed view's dashboard was loaded")
	}
}

func TestAppVariablesResolveBelowOverlay(t *testing.T) {
	t.Parallel()

	app, _, panel := newRefreshTestStack()
	app.views = append(app.views, newTimeRangePickerView(panel.timeRange))
	panel.variablesReady = false
	_, command := app.Update(variablesResolvedMsg{
		requestedBy: requestedBy{panel},
		generation:  panel.variableGeneration,
		options:     map[string][]string{},
		defaults:    map[string]string{},
	})
	if command == nil || !panel.variablesReady || panel.generation != 5 {
		t.Error("overlay discarded variable resolution for the panel")
	}
}

func TestAppPanelRefreshWaitsForVariables(t *testing.T) {
	t.Parallel()

	app, dashboard, panel := newRefreshTestStack()
	panel.variablesReady = false
	panel.variableResolutionPending = true
	_, _ = app.handleDashboardRefresh(refreshTick(dashboard))
	if panel.generation != 4 {
		t.Error("panel queried while variables were resolving")
	}
	panel.variablesReady = true
	panel.variableResolutionPending = false
	_, _ = app.handleDashboardRefresh(refreshTick(dashboard))
	if panel.generation != 5 {
		t.Error("panel did not refresh after variables resolved")
	}
}

func TestAppDashboardRefreshWorksAfterPanelReturn(t *testing.T) {
	t.Parallel()

	app, dashboard, panel := newRefreshTestStack()
	dashboardCanceled := false
	dashboard.cancel = func() { dashboardCanceled = true }
	_, _ = app.handleDashboardRefresh(refreshTick(dashboard))
	app.views = app.views[:1]
	_, _ = app.handleDashboardRefresh(refreshTick(dashboard))
	if dashboard.generation != 2 || dashboardCanceled || !dashboard.loading["grid"] {
		t.Error("visible dashboard did not resume automatic refresh")
	}
	if panel.generation != 5 {
		t.Error("hidden panel refreshed after returning to the grid")
	}
}

func TestAppPanelRefreshRetriesFailedVariables(t *testing.T) {
	t.Parallel()

	app, dashboard, panel := newRefreshTestStack()
	panel.variablesReady = false
	_, _ = app.handleDashboardRefresh(refreshTick(dashboard))
	if !panel.variableResolutionPending || panel.variableGeneration != 1 || !panel.loading {
		t.Fatal("refresh did not retry failed variable resolution")
	}
	_, _ = app.Update(variablesResolveErrorMsg{
		requestedBy: requestedBy{panel}, err: errors.New("resolution failed"), generation: panel.variableGeneration,
	})
	if panel.variableResolutionPending {
		t.Fatal("variable failure left resolution pending")
	}
	_, _ = app.handleDashboardRefresh(refreshTick(dashboard))
	if !panel.variableResolutionPending || panel.variableGeneration != 2 {
		t.Error("next refresh did not retry variable resolution")
	}
}

func TestDirectPanelDeepLinkStartsRefreshWithoutGridLoad(t *testing.T) {
	t.Parallel()

	app := NewApp(nil, Options{DashboardUID: "fixture", InitialPanelID: 1})
	dashboard := app.views[1].(*dashboardView)
	panel := app.views[2].(*panelView)
	_, _ = app.Update(dashboardLoadedMsg{requestedBy: requestedBy{app.views[2]}, dashboard: &grafana.Dashboard{
		Refresh: "5m",
		Panels:  []grafana.Panel{{ID: 1, Type: "stat"}},
	}})

	if dashboard.dashboard != nil || len(dashboard.loading) != 0 {
		t.Error("direct panel bootstrap loaded the hidden grid")
	}
	if dashboard.refresh != 5*time.Minute || dashboard.scheduleRefresh() == nil {
		t.Error("direct panel did not start its refresh scheduler")
	}
	if panel.dashboard == nil {
		t.Fatal("panel did not receive the dashboard")
	}

	_, command := app.handlePopView()
	if command == nil {
		t.Fatal("returning to the grid did not initialize it")
	}
	if dashboard.generation != 1 {
		t.Errorf("grid generation = %d, want direct panel timer invalidated", dashboard.generation)
	}
}

func TestDirectPanelDeepLinkRefreshOverrideDisablesTimer(t *testing.T) {
	t.Parallel()

	app := NewApp(nil, Options{
		DashboardUID: "fixture", InitialPanelID: 1, RefreshSet: true, Refresh: 0,
	})
	dashboard := app.views[1].(*dashboardView)
	_, _ = app.Update(dashboardLoadedMsg{requestedBy: requestedBy{app.views[2]}, dashboard: &grafana.Dashboard{
		Refresh: "5m",
		Panels:  []grafana.Panel{{ID: 1, Type: "stat"}},
	}})
	if dashboard.refresh != 0 || dashboard.scheduleRefresh() != nil {
		t.Error("CLI refresh override was not preserved")
	}
}

func newRefreshTestStack() (*App, *dashboardView, *panelView) {
	dashboard := newDashboardView(nil, "fixture")
	dashboard.dashboard = &grafana.Dashboard{}
	dashboard.instances = []grafana.PanelInstance{{
		Key: "grid", Panel: grafana.Panel{ID: 1, Type: "stat"},
	}}
	dashboard.generation = 2
	dashboard.refresh = time.Minute
	panel := newPanelView(nil, "fixture")
	panel.dashboard = &grafana.Dashboard{}
	panel.panels = []grafana.Panel{{ID: 1, Type: "stat"}}
	panel.variableValues = map[string]string{}
	panel.variablesReady = true
	panel.generation = 4
	panel.loading = false

	return &App{views: []view{dashboard, panel}}, dashboard, panel
}

func refreshTick(dashboard *dashboardView) dashboardRefreshMsg {
	return dashboardRefreshMsg{view: dashboard, timer: dashboard.timer}
}

func executeImmediateCommands(command tea.Cmd) []tea.Msg {
	if command == nil {
		return nil
	}
	message := command()
	batch, ok := message.(tea.BatchMsg)
	if !ok {
		return []tea.Msg{message}
	}
	messages := make([]tea.Msg, 0, len(batch))
	for _, child := range batch {
		messages = append(messages, executeImmediateCommands(child)...)
	}

	return messages
}
