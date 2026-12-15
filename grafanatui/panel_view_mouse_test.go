//nolint:exhaustruct,testpackage // mouse navigation needs the concrete panel state
package grafanatui

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/gengwg/g5a/grafana"
)

func panelMouseFixture(t *testing.T) *panelView {
	t.Helper()
	client, err := grafana.NewClient("https://grafana.example.com")
	if err != nil {
		t.Fatal(err)
	}
	view := newPanelView(client, "overview")
	view.dashboard = &grafana.Dashboard{Title: "Overview fixture", Panels: clusterLinkPanels()}
	view.panels = []grafana.Panel{{ID: 42, Type: timeSeriesPanelType, Title: "Request rate"}}
	view.data = numericResult(2)
	view.variablesReady = true
	view.loading = false
	return view
}

func TestPanelMouseOpensDisplayedSourceURL(t *testing.T) {
	t.Parallel()

	view := panelMouseFixture(t)
	var opened string
	view.openURL = func(rawURL string) error {
		opened = rawURL
		return nil
	}
	view.variableValues = map[string]string{labelCluster: "alpha", "datasource": "prom-1"}
	view.timeRange = grafana.TimeRange{From: "now-6h", To: "now"}
	view.View(100, 30)
	_, command := view.Update(leftClick(10, chromeHeaderHeight+1))
	if command == nil {
		t.Fatal("clicking the source URL should start the browser opener")
	}
	if message := command(); message != nil {
		t.Fatalf("browser opener returned %#v", message)
	}
	want := "https://grafana.example.com/d/overview?viewPanel=42&from=now-6h&to=now" +
		"&var-cluster=alpha&var-datasource=prom-1"
	if opened != want {
		t.Fatalf("opened %q, want %q", opened, want)
	}
}

func TestPanelNarrowTitleKeepsClickRowsStable(t *testing.T) {
	t.Parallel()

	view := panelMouseFixture(t)
	view.panels[0].Title = "Regional request rate with a long descriptive title that cannot fit in one row"
	view.variableValues = map[string]string{labelCluster: "alpha"}
	output := view.View(60, 30)
	lines := strings.Split(output, "\n")
	if len(lines) < 2 || !strings.Contains(lines[1], "/d/overview?viewPanel=42") {
		t.Fatalf("source URL is not on the row below a single-line title:\n%s", output)
	}
	if strings.Contains(output, view.panels[0].Title) {
		t.Fatalf("long title wrapped instead of truncating:\n%s", output)
	}

	_, command := view.Update(leftClick(8, chromeHeaderHeight+2))
	if command == nil {
		t.Fatal("clicking the drill-down row below a narrow title should follow the link")
	}
	message, ok := command().(pushDrilldownViewMsg)
	if !ok {
		t.Fatal("narrow-title drill-down did not push a view")
	}
	if target, ok := message.v.(*dashboardView); !ok || target.uid != "cluster" {
		t.Fatalf("narrow-title destination = %#v", message.v)
	}
}

func TestPanelBrowserKeyAndFailure(t *testing.T) {
	t.Parallel()

	view := panelMouseFixture(t)
	view.openURL = func(string) error { return errors.New("launcher unavailable") }
	_, command := view.handleKeyMsg(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'o'}})
	if command == nil {
		t.Fatal("o should open the source panel in a browser")
	}
	message := command()
	if message == nil {
		t.Fatal("browser failure should be reported")
	}
	view.Update(message)
	if view.err == nil || view.err.Error() != "opening browser: launcher unavailable" {
		t.Fatalf("panel error = %v", view.err)
	}

	_, command = view.Update(tea.MouseMsg{
		X: 10, Y: chromeHeaderHeight + 1, Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft,
	})
	if command != nil {
		t.Fatal("release must not open the browser a second time")
	}
}

//nolint:cyclop // end-to-end assertions cover the complete destination context
func TestPanelDrilldownPreservesClusterAndTime(t *testing.T) {
	t.Parallel()

	view := panelMouseFixture(t)
	view.variableValues = map[string]string{labelCluster: "alpha", "datasource": "prom-1"}
	view.timeRange = grafana.TimeRange{From: "now-6h", To: "now"}
	view.data = labeledSeriesResult("alpha")
	output := view.View(100, 30)
	if !strings.Contains(output, "Links: ["+testClusterLinkTitle+"]") {
		t.Fatalf("zoomed panel lacks drill-down link:\n%s", output)
	}

	_, command := view.handleKeyMsg(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	if command == nil {
		t.Fatal("d should open the graph's dashboard-provided drill-down")
	}
	message, ok := command().(pushDrilldownViewMsg)
	if !ok {
		t.Fatal("drill-down did not use the existing view stack")
	}
	target, ok := message.v.(*dashboardView)
	if !ok || target.uid != "cluster" {
		t.Fatalf("drill-down target = %#v", message.v)
	}
	if len(target.initialVariables) != 1 || target.initialVariables[labelCluster] != "alpha" {
		t.Fatalf("target variables = %#v", target.initialVariables)
	}
	if !target.preserveTimeRange || target.timeRange.From != "now-6h" || target.timeRange.To != "now" {
		t.Fatalf("target time range = %#v", target.timeRange)
	}
}

func TestPanelMouseClicksDrilldownLink(t *testing.T) {
	t.Parallel()

	view := panelMouseFixture(t)
	view.variableValues = map[string]string{labelCluster: "alpha"}
	view.data = labeledSeriesResult("alpha")
	view.View(100, 30)
	_, command := view.Update(leftClick(len("Links: ["), chromeHeaderHeight+2))
	if command == nil {
		t.Fatal("clicking the rendered drill-down title should activate it")
	}
	message, ok := command().(pushDrilldownViewMsg)
	if !ok {
		t.Fatal("drill-down click did not push a view")
	}
	if target, ok := message.v.(*dashboardView); !ok || target.uid != "cluster" {
		t.Fatalf("drill-down target = %#v", message.v)
	}
}

func TestPanelLoadingClearsOldLinkAreas(t *testing.T) {
	t.Parallel()

	view := panelMouseFixture(t)
	view.linkAreas = []panelLinkArea{{start: 7, end: 20, index: 0}}
	view.dashboard = nil
	view.View(80, 20)
	if view.linkAreas != nil {
		t.Fatalf("stale link areas remain after unloading the dashboard: %#v", view.linkAreas)
	}
}
