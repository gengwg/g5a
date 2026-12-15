//nolint:exhaustruct,testpackage // mouse hit testing needs the concrete dashboard state
package grafanatui

import (
	"errors"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/gengwg/g5a/grafana"
)

func mouseDashboardFixture() *dashboardView {
	view := newDashboardView(nil, "overview")
	view.dashboard = &grafana.Dashboard{Title: "Overview fixture"}
	view.instances = []grafana.PanelInstance{
		{Key: "summary", Panel: grafana.Panel{ID: 1, Type: "stat", Title: "Summary", GridPos: grafana.GridPos{W: 24, H: 4}}},
		{
			Key: "graph",
			Panel: grafana.Panel{
				ID: 42, Type: timeSeriesPanelType, Title: "Request rate",
				GridPos: grafana.GridPos{Y: 4, W: 24, H: 8},
			},
		},
	}
	view.width = 80
	view.height = 5
	return view
}

func leftClick(x, y int) tea.MouseMsg {
	return tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft}
}

func TestDashboardMouseClickSelectsThenZooms(t *testing.T) {
	t.Parallel()

	view := mouseDashboardFixture()
	view.scroll = 2
	_, command := view.Update(leftClick(5, chromeHeaderHeight+4))
	if command != nil {
		t.Fatal("first click on another panel must select, not zoom")
	}
	if view.selected != 1 {
		t.Fatalf("selected = %d, want graph index 1 after header and scroll offsets", view.selected)
	}

	_, command = view.Update(tea.MouseMsg{
		X: 5, Y: chromeHeaderHeight + 4, Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft,
	})
	if command != nil {
		t.Fatal("mouse release must not activate the selected panel")
	}

	_, command = view.Update(leftClick(5, chromeHeaderHeight+4))
	if command == nil {
		t.Fatal("second click on the selected panel should zoom")
	}
	message, ok := command().(pushViewMsg)
	if !ok {
		t.Fatal("zoom did not use the existing view stack")
	}
	panel, ok := message.v.(*panelView)
	if !ok || panel.initialPanelID != 42 {
		t.Fatalf("zoom target = %#v, want panel 42", message.v)
	}
}

func TestDashboardMouseIgnoresChromeAndOutsideGrid(t *testing.T) {
	t.Parallel()

	view := mouseDashboardFixture()
	view.selected = 1
	_, command := view.Update(leftClick(5, chromeHeaderHeight-1))
	if command != nil || view.selected != 1 {
		t.Fatal("a header click must not select or zoom a panel")
	}
	_, command = view.Update(leftClick(500, chromeHeaderHeight+1))
	if command != nil {
		t.Fatal("an off-grid click must not activate a panel")
	}
}

func TestDashboardMouseWheelUsesExistingScrollBounds(t *testing.T) {
	t.Parallel()

	view := mouseDashboardFixture()
	view.Update(tea.MouseMsg{Y: chromeHeaderHeight, Button: tea.MouseButtonWheelUp})
	if view.scroll != 0 {
		t.Fatalf("wheel up above the dashboard changed scroll to %d", view.scroll)
	}
	view.Update(tea.MouseMsg{Y: chromeHeaderHeight, Button: tea.MouseButtonWheelDown})
	if view.scroll != 3 {
		t.Fatalf("wheel down scroll = %d, want 3", view.scroll)
	}
	for range 10 {
		view.Update(tea.MouseMsg{Y: chromeHeaderHeight, Button: tea.MouseButtonWheelDown})
	}
	if view.scroll != view.maxScroll() {
		t.Fatalf("scroll = %d, want maximum %d", view.scroll, view.maxScroll())
	}
	view.Update(tea.MouseMsg{Y: chromeHeaderHeight, Button: tea.MouseButtonWheelUp})
	if view.scroll != view.maxScroll()-3 {
		t.Fatalf("wheel up scroll = %d, want %d", view.scroll, view.maxScroll()-3)
	}
}

func TestDashboardMouseZoomKeepsRepeatedCluster(t *testing.T) {
	t.Parallel()

	view := newDashboardView(nil, "overview")
	view.dashboard = &grafana.Dashboard{
		Title: "Overview fixture",
		Templating: grafana.Templating{List: []grafana.TemplateVariable{{
			Name: labelCluster, Multi: true, IncludeAll: true,
		}}},
		Panels: []grafana.Panel{{
			ID: 7, Type: "stat", Title: "$cluster", Repeat: labelCluster, RepeatDirection: "h", MaxPerRow: 2,
			GridPos: grafana.GridPos{W: 24, H: 4},
		}},
	}
	view.variableValues = map[string]string{labelCluster: allOptionValue}
	view.variableOptions = map[string][]string{labelCluster: {"alpha", "beta"}}
	view.width = 80
	view.height = 10
	view.expandPanels()

	view.Update(leftClick(45, chromeHeaderHeight+2))
	if view.selected != 1 {
		t.Fatalf("selected = %d, want repeated cluster beta", view.selected)
	}
	_, command := view.Update(leftClick(45, chromeHeaderHeight+2))
	message, ok := command().(pushViewMsg)
	if !ok {
		t.Fatal("clicking the selected repeated tile should zoom")
	}
	panel, ok := message.v.(*panelView)
	if !ok || panel.initialVariables[labelCluster] != "beta" {
		t.Fatalf("zoom variables = %#v, want cluster beta", panel.initialVariables)
	}
}

func TestAppHelpOverlayIgnoresMouse(t *testing.T) {
	t.Parallel()

	dashboard := mouseDashboardFixture()
	dashboard.scroll = 2
	app := NewApp(nil, Options{})
	app.views = []view{dashboard}
	app.showHelp = true
	app.Update(leftClick(5, chromeHeaderHeight+4))
	if dashboard.selected != 0 {
		t.Fatal("help-overlay click changed the hidden dashboard selection")
	}
	app.showHelp = false
	app.Update(leftClick(5, chromeHeaderHeight+4))
	if dashboard.selected != 1 {
		t.Fatal("mouse input should work again after closing help")
	}
}

func TestDashboardErrorScreenIgnoresMouse(t *testing.T) {
	t.Parallel()

	view := mouseDashboardFixture()
	view.err = errors.New("query failed")
	view.selected = 1
	view.scroll = 2
	_, command := view.Update(leftClick(5, chromeHeaderHeight+4))
	if command != nil {
		t.Fatal("a hidden panel opened from the dashboard error screen")
	}
}
