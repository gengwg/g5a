//nolint:exhaustruct,testpackage // mouse hit testing needs concrete list state
package grafanatui

import (
	"fmt"
	"testing"

	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/gengwg/g5a/grafana"
)

const dashboardListHeaderRows = 4 // default list title and status rows

func dashboardListMouseFixture(count int) *dashboardListView {
	view := newDashboardListView(nil)
	view.loaded = true
	items := make([]list.Item, count)
	for index := range count {
		items[index] = dashboardItem{result: grafana.DashboardSearchResult{
			UID: fmt.Sprintf("dashboard-%d", index), Title: fmt.Sprintf("Dashboard %d", index),
		}}
	}
	view.list.SetItems(items)
	view.View(80, 20)
	return view
}

func dashboardListClick(y int) tea.MouseMsg {
	return tea.MouseMsg{
		X: 5, Y: chromeHeaderHeight + dashboardListHeaderRows + y,
		Action: tea.MouseActionPress, Button: tea.MouseButtonLeft,
	}
}

func TestDashboardListMouseOpensClickedDashboard(t *testing.T) {
	t.Parallel()

	view := dashboardListMouseFixture(3)
	_, command := view.Update(dashboardListClick(3))
	if command == nil {
		t.Fatal("clicking a dashboard row should open it")
	}
	message, ok := command().(pushViewMsg)
	if !ok {
		t.Fatal("dashboard click did not use the existing view stack")
	}
	target, ok := message.v.(*dashboardView)
	if !ok || target.uid != "dashboard-1" {
		t.Fatalf("dashboard click opened %#v, want dashboard-1", message.v)
	}

	_, command = view.Update(tea.MouseMsg{
		X: 5, Y: chromeHeaderHeight + dashboardListHeaderRows + 3,
		Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft,
	})
	if command != nil {
		t.Fatal("mouse release must not open another dashboard")
	}
}

func TestDashboardListMouseUsesCurrentPage(t *testing.T) {
	t.Parallel()

	view := dashboardListMouseFixture(8)
	for range 4 {
		view.list.CursorDown()
	}
	_, command := view.Update(dashboardListClick(0))
	if command == nil {
		t.Fatal("clicking the first row on the next page should open it")
	}
	message := command().(pushViewMsg)
	target := message.v.(*dashboardView)
	if target.uid != "dashboard-4" {
		t.Fatalf("dashboard click opened %q, want dashboard-4", target.uid)
	}
}

func TestDashboardListMouseUsesFilteredItems(t *testing.T) {
	t.Parallel()

	view := dashboardListMouseFixture(4)
	view.list.SetFilterText("Dashboard 2")
	_, command := view.Update(dashboardListClick(0))
	if command == nil {
		t.Fatal("clicking a filtered dashboard row should open it")
	}
	target := command().(pushViewMsg).v.(*dashboardView)
	if target.uid != "dashboard-2" {
		t.Fatalf("filtered click opened %q, want dashboard-2", target.uid)
	}
}

func TestDashboardListMouseWheelMovesCursorWithoutOpening(t *testing.T) {
	t.Parallel()

	view := dashboardListMouseFixture(3)
	view.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown})
	if view.list.Index() != 1 {
		t.Fatalf("wheel down selected index %d, want 1", view.list.Index())
	}
	view.Update(tea.MouseMsg{Button: tea.MouseButtonWheelUp})
	if view.list.Index() != 0 {
		t.Fatalf("wheel up selected index %d, want 0", view.list.Index())
	}
}

func TestDashboardListMouseIgnoresHeaderAndSpacing(t *testing.T) {
	t.Parallel()

	view := dashboardListMouseFixture(3)
	for _, y := range []int{-1, 2, 99} {
		_, command := view.Update(dashboardListClick(y))
		if command != nil {
			t.Fatalf("row %d should not open a dashboard", y)
		}
	}
}

func TestDashboardListMouseIgnoresClicksWhileFiltering(t *testing.T) {
	t.Parallel()

	view := dashboardListMouseFixture(3)
	view.list.SetFilterState(list.Filtering)
	_, command := view.Update(dashboardListClick(0))
	if command != nil {
		t.Fatal("clicking a dashboard while editing the filter should not navigate")
	}
}

func TestDashboardListMouseWheelIgnoredWhileFiltering(t *testing.T) {
	t.Parallel()

	view := dashboardListMouseFixture(3)
	view.list.SetFilterText("Dashboard")
	view.list.SetFilterState(list.Filtering)
	_, command := view.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown})
	if command != nil {
		t.Fatal("wheel input while editing the filter should not run a command")
	}
	if view.list.Index() != 0 {
		t.Fatalf("wheel input moved the cursor during filtering to %d", view.list.Index())
	}
}

func TestDashboardListMouseUsesStyleDerivedHeader(t *testing.T) {
	t.Parallel()

	view := dashboardListMouseFixture(3)
	view.list.Styles.TitleBar = view.list.Styles.TitleBar.PaddingBottom(2)
	message := dashboardListClick(3)
	message.Y++ // The title bar gained one bottom-padding row.
	_, command := view.Update(message)
	if command == nil {
		t.Fatal("clicking the second item after the header grew should open it")
	}
	target := command().(pushViewMsg).v.(*dashboardView)
	if target.uid != "dashboard-1" {
		t.Fatalf("style-adjusted header opened %q, want dashboard-1", target.uid)
	}
}

func TestDashboardListMouseIgnoresDrag(t *testing.T) {
	t.Parallel()

	view := dashboardListMouseFixture(3)
	_, command := view.Update(tea.MouseMsg{
		X: 5, Y: chromeHeaderHeight + dashboardListHeaderRows,
		Action: tea.MouseActionMotion, Button: tea.MouseButtonLeft,
	})
	if command != nil {
		t.Fatal("dragging must not open a dashboard")
	}
}
