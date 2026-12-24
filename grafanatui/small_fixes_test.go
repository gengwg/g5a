//nolint:exhaustruct,testpackage // drives internal views directly
package grafanatui

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gengwg/g5a/grafana"
)

const commaValue = "Example, Inc."

func ownerVariable() grafana.TemplateVariable {
	return grafana.TemplateVariable{
		Name: "owner", Type: "query", Multi: true, IncludeAll: true,
		Current: grafana.TemplateVariableCurrent{Value: json.RawMessage(`["$__all"]`)},
	}
}

func ownerPanels() []grafana.Panel {
	return []grafana.Panel{
		{ID: 1, Type: "text", Title: "By $owner (${owner:csv})", Options: json.RawMessage(`{"content":"Owners: $owner"}`)},
		{ID: 2, Type: "stat", Title: "Second"},
	}
}

func TestTextPanelShowsResolvedOptionsForAll(t *testing.T) {
	t.Parallel()

	view := newDashboardView(nil, "a")
	view.dashboard = &grafana.Dashboard{
		Panels: ownerPanels(), Templating: grafana.Templating{List: []grafana.TemplateVariable{ownerVariable()}},
	}
	view.variableOptions = map[string][]string{"owner": {"a", "b"}}
	view.variableValues = map[string]string{"owner": allOptionValue}
	view.expandPanels()

	panel := view.instances[0].Panel
	if want := "By All (a,b)"; panel.Title != want {
		t.Errorf("title = %q, want %q", panel.Title, want)
	}
	if !strings.Contains(string(panel.Options), "Owners: a, b") {
		t.Errorf("text = %s, want both owners", panel.Options)
	}
}

func TestZoomedPanelResolvesVariables(t *testing.T) {
	t.Parallel()

	view := newPanelView(testClient(t, "https://grafana.example.com"), "a")
	view.dashboard = &grafana.Dashboard{
		Panels: ownerPanels(), Templating: grafana.Templating{List: []grafana.TemplateVariable{ownerVariable()}},
	}
	view.panels = grafana.FlattenPanels(view.dashboard.Panels)
	view.variableOptions = map[string][]string{"owner": {"a", "b"}}
	view.variableValues = map[string]string{"owner": "a,b"}
	view.data = &grafana.QueryResult{}
	view.loading = false

	output := view.View(100, 20)
	for _, want := range []string{"By a + b (a,b)  (1/2)", "Owners: a, b"} {
		if !strings.Contains(output, want) {
			t.Errorf("zoomed panel does not show %q:\n%s", want, output)
		}
	}
	if view.panels[0].Title != "By $owner (${owner:csv})" {
		t.Errorf("the panel itself changed to %q", view.panels[0].Title)
	}
}

func TestPanelPickerEnterTwice(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		defer time.Sleep(2 * testRefreshInterval)
		driver := newAppDriver(t, Options{InitialPanelID: 1})
		driver.key("g")
		if _, open := driver.app.views[len(driver.app.views)-1].(*panelPickerView); !open {
			t.Fatal("the panel picker is not open")
		}
		driver.together(keyEnter, keyEnter)
		driver.pump(time.Second)
		if got := openViews(driver.app); fmt.Sprint(got) != "[list grid panel]" {
			t.Errorf("open views = %v, want the panel", got)
		}
	})
}

func TestPanelPickerJumps(t *testing.T) {
	t.Parallel()

	panel := newPanelView(testClient(t, "https://grafana.example.com"), "a")
	panel.panels = ownerPanels()
	panel.dashboard = &grafana.Dashboard{}
	picker := newPanelPickerView(panel.panels, 1)
	app := &App{views: []view{panel, picker}}
	_, command := picker.Update(keyMessage(keyEnter))
	_, _ = app.Update(command())
	if len(app.views) != 1 || panel.index != 1 {
		t.Errorf("views = %d, panel index = %d, want the second panel", len(app.views), panel.index)
	}
}

func TestPickerKeepsValueWithComma(t *testing.T) {
	t.Parallel()

	variable := ownerVariable()
	picker := newVariablePickerView(
		[]grafana.TemplateVariable{variable}, map[string][]string{"owner": {commaValue, "a"}},
		map[string]string{"owner": allOptionValue},
	)
	picker.toggleOption(commaValue)
	picker.toggleOption("a")
	for _, option := range []string{commaValue, "a"} {
		if !picker.optionSelected(variable, option) {
			t.Errorf("%q is not marked as selected", option)
		}
	}
	got := grafana.ResolveVariables("${owner:json}", []grafana.TemplateVariable{variable}, picker.values)
	if want := `["Example, Inc.","a"]`; got != want {
		t.Errorf("selected values = %s, want %s", got, want)
	}
	if output := picker.View(80, 10); !strings.Contains(output, commaValue+",a") {
		t.Errorf("the variable list does not show the values:\n%s", output)
	}
	picker.toggleOption(commaValue)
	if got := picker.values["owner"]; got != "a" {
		t.Errorf("after deselecting = %q, want a", got)
	}

	variable.Multi, variable.IncludeAll = false, false
	single := newVariablePickerView(
		[]grafana.TemplateVariable{variable}, map[string][]string{"owner": {"a", commaValue}},
		map[string]string{"owner": "a"},
	)
	_, _ = single.selectOption([]string{"a", commaValue})
	single.optCursor = 1
	_, _ = single.selectOption([]string{"a", commaValue})
	if !single.optionSelected(variable, commaValue) {
		t.Errorf("a single value with a comma is not marked as selected: %q", single.values["owner"])
	}
	_, _ = single.enterEditMode()
	if single.optCursor != 1 {
		t.Errorf("cursor = %d, want the selected option", single.optCursor)
	}
}

func TestLinksKeepValueWithComma(t *testing.T) {
	t.Parallel()

	variable := ownerVariable()
	picker := newVariablePickerView(
		[]grafana.TemplateVariable{variable}, nil, map[string]string{"owner": allOptionValue},
	)
	picker.toggleOption(commaValue)
	if got := allVariablesQuery(picker.values); got != "var-owner=Example%2C+Inc." {
		t.Errorf("query for one value = %q", got)
	}
	if got := concreteVariableValue(picker.values["owner"]); got != commaValue {
		t.Errorf("concrete value = %q, want %q", got, commaValue)
	}
	title, _ := interpolateLinkTitle("Owner $owner", nil, picker.values)
	if title != "Owner "+commaValue {
		t.Errorf("link title = %q", title)
	}

	picker.toggleOption("a")
	if got := allVariablesQuery(picker.values); got != "var-owner=Example%2C+Inc.&var-owner=a" {
		t.Errorf("query for two values = %q", got)
	}
	link, ok := interpolatePanelLink(
		grafana.DashboardLink{Title: "Go", URL: "/d/other?${owner:queryparam}"}, nil, picker.values, grafana.TimeRange{},
	)
	if !ok || link.variables["owner"] != picker.values["owner"] {
		t.Errorf("linked selection = %q, want %q", link.variables["owner"], picker.values["owner"])
	}
	if slices.ContainsFunc(strings.Split(title, ""), func(char string) bool { return char < " " }) {
		t.Errorf("title contains a control character: %q", title)
	}
}

func testClient(t *testing.T, url string) *grafana.Client {
	t.Helper()
	client, err := grafana.NewClient(url)
	if err != nil {
		t.Fatal(err)
	}

	return client
}
