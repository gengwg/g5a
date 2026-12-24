//nolint:cyclop,exhaustruct,testpackage // drives internal views through whole failure scenarios
package grafanatui

import (
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/gengwg/g5a/grafana"
)

const failedVariableDashboard = `{"dashboard":{"title":"Fleet",
	"templating":{"list":[{"name":"node","type":"query","refresh":1,"multi":true,"includeAll":true,
		"datasource":{"type":"prometheus","uid":"deleted"},"definition":"label_values(up, instance)",
		"current":{"text":"n1","value":["n1"]}}]},
	"panels":[
		{"id":1,"type":"stat","title":"Healthy","gridPos":{"x":0,"y":0,"w":12,"h":4},
			"datasource":{"type":"prometheus","uid":"prom1"},"targets":[{"refId":"A","expr":"up"}]},
		{"id":2,"type":"stat","title":"Uses node","gridPos":{"x":12,"y":0,"w":12,"h":4},
			"datasource":{"type":"prometheus","uid":"prom1"},"targets":[{"refId":"A","expr":"up{instance=~\"$node\"}"}]},
		{"id":3,"type":"stat","title":"Repeats","repeat":"node","gridPos":{"x":0,"y":4,"w":24,"h":4},
			"datasource":{"type":"prometheus","uid":"prom1"},"targets":[{"refId":"A","expr":"up"}]}
	]}}`

// failedVariableServer rejects the datasource "deleted" until it is repaired.
type failedVariableServer struct {
	dashboard string
	repaired  atomic.Bool
	selector  atomic.Value // of the last query to another datasource
}

func (s *failedVariableServer) RoundTrip(request *http.Request) (*http.Response, error) {
	status, body := http.StatusOK, `{"results":{"A":{"frames":[{
		"schema":{"refId":"A","fields":[{"name":"Value","type":"number"}]},"data":{"values":[[42]]}
	}]}}}`
	switch {
	case request.URL.Path == "/api/datasources":
		body = `[{"uid":"prom1","name":"Prometheus","type":"prometheus"}]`
	case strings.HasPrefix(request.URL.Path, "/api/dashboards/uid/"):
		body = s.dashboard
	case strings.HasPrefix(request.URL.Path, "/api/datasources/proxy/"):
		body = `{"status":"success","data":["n1","n2"]}`
		if !strings.Contains(request.URL.Path, "/uid/deleted/") {
			s.selector.Store(request.URL.Query().Get("match[]"))
		} else if !s.repaired.Load() {
			status, body = http.StatusNotFound, `{}`
		}
	}

	return &http.Response{
		StatusCode: status, Status: http.StatusText(status), Header: http.Header{}, Request: request,
		Body: io.NopCloser(strings.NewReader(body)),
	}, nil
}

func newFailedVariableDashboard(t *testing.T, dashboard string) (*dashboardView, *failedVariableServer) {
	t.Helper()

	server := &failedVariableServer{dashboard: dashboard}
	client, err := grafana.NewClient(
		"https://grafana.example.com", grafana.WithHTTPClient(&http.Client{Transport: server}),
	)
	if err != nil {
		t.Fatal(err)
	}
	view := newDashboardView(client, "fleet")
	view.refreshSet = true
	settle(view, view.Init())

	return view, server
}

// settle runs a command and everything that follows from it.
func settle(target view, command tea.Cmd) {
	for _, message := range executeImmediateCommands(command) {
		_, next := target.Update(message)
		settle(target, next)
	}
}

func TestFailedVariableOnlyAffectsItsPanels(t *testing.T) {
	t.Parallel()

	view, server := newFailedVariableDashboard(t, failedVariableDashboard)
	if view.err != nil || len(view.instances) != 3 {
		t.Fatalf("one failed variable stopped the dashboard: error=%v panels=%d", view.err, len(view.instances))
	}
	if got := view.variableValues["node"]; got != "n1" {
		t.Errorf("failed variable selection = %q, want the saved n1", got)
	}
	warnings := make(map[string]string)
	for _, instance := range view.instances {
		result := view.results[instance.Key]
		if result == nil {
			t.Fatalf("panel %q has no result: %v", instance.Panel.Title, view.errors[instance.Key])
		}
		warnings[instance.Panel.Title] = strings.Join(result.Warnings, "; ")
	}
	if warnings["Healthy"] != "" {
		t.Errorf("panel that does not use the variable has a warning: %q", warnings["Healthy"])
	}
	for _, title := range []string{"Uses node", "Repeats"} {
		if !strings.Contains(warnings[title], "variable node") {
			t.Errorf("%s does not show why its variable failed: %q", title, warnings[title])
		}
	}
	if !strings.Contains(view.Title(), "node") {
		t.Errorf("dashboard title does not name the failed variable: %q", view.Title())
	}

	server.repaired.Store(true)
	_, command := view.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
	settle(view, command)
	if view.Title() != "Fleet" || len(view.variableOptions["node"]) != 2 {
		t.Errorf("manual refresh did not retry the variable: title=%q options=%v",
			view.Title(), view.variableOptions["node"])
	}
}

// A repeated panel must not vanish when the values of its variable are unknown.
func TestFailedVariableKeepsRepeatedPanel(t *testing.T) {
	t.Parallel()

	const allowAll, saved = `"multi":true,"includeAll":true`, `"current":{"text":"n1","value":["n1"]}`
	for _, replacements := range [][]string{
		{saved, `"current":{"text":"All","value":["$__all"]}`},
		{saved, `"current":{}`, allowAll, `"multi":true`},
	} {
		view, _ := newFailedVariableDashboard(t, strings.NewReplacer(replacements...).Replace(failedVariableDashboard))
		if len(view.instances) != 3 {
			t.Fatalf("%v: got %d panels, want the repeated one kept: %v", replacements, len(view.instances), view.err)
		}
		repeated := view.results[view.instances[2].Key]
		if repeated == nil || len(repeated.Warnings) == 0 {
			t.Errorf("%v: repeated panel does not show why its variable failed", replacements)
		}
	}
}

func TestFailedVariableKeepsEarlierOptions(t *testing.T) {
	t.Parallel()

	view, server := newFailedVariableDashboard(t, strings.Replace(
		failedVariableDashboard, `"refresh":1`, `"refresh":2`, 1,
	))
	server.repaired.Store(true)
	settle(view, view.resolveVariables())
	server.repaired.Store(false)
	for range 2 {
		settle(view, view.resolveVariables())
		if got := view.variableOptions["node"]; len(got) != 2 {
			t.Errorf("options after a failed reload = %v, want the earlier two", got)
		}
		if !strings.Contains(view.Title(), "node") {
			t.Errorf("failed reload is not reported: %q", view.Title())
		}
	}
}

func TestZoomedPanelSurvivesFailedVariable(t *testing.T) {
	t.Parallel()

	grid, server := newFailedVariableDashboard(t, failedVariableDashboard)
	for _, test := range []struct {
		panelID int
		warns   bool
	}{{panelID: 1}, {panelID: 2, warns: true}} {
		panel := newPanelView(grid.client, "fleet")
		panel.initialPanelID = test.panelID
		settle(panel, panel.Init())
		output := panel.renderContent(80, 6)
		if !strings.Contains(output, "42") || strings.Contains(output, "variable node") != test.warns {
			t.Errorf("panel %d: want data and warning=%v:\n%s", test.panelID, test.warns, output)
		}
		if !test.warns {
			continue
		}
		server.repaired.Store(true)
		_, command := panel.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
		settle(panel, command)
		if output := panel.renderContent(80, 6); strings.Contains(output, "variable node") {
			t.Errorf("manual refresh did not retry the variable:\n%s", output)
		}
	}
}

// When the panel fails too, the variable is the likely cause.
func TestFailedVariableIsNamedInPanelError(t *testing.T) {
	t.Parallel()

	view, _ := newFailedVariableDashboard(t, strings.Replace(
		failedVariableDashboard, `"targets":[{"refId":"A","expr":"up{instance`,
		`"transformations":[],"targets":[{"refId":"A","datasource":{"uid":"${gone}"},"expr":"up{instance`, 1,
	))
	found := false
	for _, instance := range view.instances {
		if instance.Panel.Title != "Uses node" {
			continue
		}
		found = true
		if err := view.errors[instance.Key]; err == nil || !strings.Contains(err.Error(), "variable node") {
			t.Errorf("panel error does not name the failed variable: %v", err)
		}
	}
	if !found {
		t.Fatalf("panel is missing: %v", view.err)
	}
}

// Without the datasource list no variable can be resolved, so the grid shows
// only the error until a retry succeeds.
func TestManualRefreshRetriesFailedDatasourceList(t *testing.T) {
	t.Parallel()

	view := newDashboardView(newFlakyVariableClient(t), "fixture")
	view.dashboard = datasourceVariableDashboard()
	settle(view, view.resolveVariables())
	if view.err == nil {
		t.Fatal("fixture did not fail")
	}
	_, command := view.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
	settle(view, command)
	if view.err != nil || view.variableValues["datasource"] != "prom1" {
		t.Errorf("manual refresh did not retry: error=%v values=%v", view.err, view.variableValues)
	}
}

// While a reload of a variable set to All fails, variables that depend on it
// must keep using the options loaded earlier.
func TestDependentVariableSurvivesFailedReload(t *testing.T) {
	t.Parallel()

	const all = `"refresh":2,"multi":true,"includeAll":true,"current":{"text":"All","value":["$__all"]}`
	view, server := newFailedVariableDashboard(t, `{"dashboard":{"title":"Fleet","templating":{"list":[
		{"name":"cluster","type":"query","datasource":{"type":"prometheus","uid":"deleted"},
			"definition":"label_values(up, cluster)",`+all+`},
		{"name":"node","type":"query","datasource":{"type":"prometheus","uid":"prom1"},
			"definition":"label_values(up{cluster=~\"$cluster\"}, node)",`+all+`}
	]},"panels":[]}}`)
	server.repaired.Store(true)
	settle(view, view.resolveVariables())
	server.repaired.Store(false)
	for range 2 {
		settle(view, view.resolveVariables())
		if got := server.selector.Load(); got != `up{cluster=~"(n1|n2)"}` {
			t.Errorf("dependent variable queried %v, want the earlier options", got)
		}
	}
}
