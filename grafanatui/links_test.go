//nolint:exhaustruct,testpackage // link interpolation uses the real panel and frame model
package grafanatui

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/gengwg/g5a/grafana"
)

func labeledSeriesResult(clusters ...string) *grafana.QueryResult {
	fields := make([]grafana.DataFrameField, 0, len(clusters)+1)
	fields = append(fields, grafana.DataFrameField{Name: "Time", Type: "time"})
	for _, cluster := range clusters {
		fields = append(fields, grafana.DataFrameField{
			Name: "Value", Type: "number", Labels: map[string]string{labelCluster: cluster},
		})
	}
	values := make([]json.RawMessage, 0, len(clusters)+1)
	values = append(values, json.RawMessage(`[1700000000000]`))
	for range clusters {
		values = append(values, json.RawMessage(`[2]`))
	}
	return &grafana.QueryResult{Results: map[string]grafana.QueryResultData{
		"A": {Frames: []grafana.DataFrame{{
			Schema: grafana.DataFrameSchema{RefID: "A", Fields: fields},
			Data:   grafana.DataFrameData{Values: values},
		}}},
	}}
}

func clusterLinkPanels() []grafana.Panel {
	return []grafana.Panel{{
		ID: 51, Type: "stat", Title: "$cluster",
		FieldConfig: json.RawMessage(`{"defaults":{"links":[{
			"title":"Cluster details: ${__field.labels.cluster}",
			"url":"/d/cluster/cluster?var-cluster=${__field.labels.cluster}&${__url_time_range}"
		}]}}`),
	}}
}

func nestedRegionLinkPanels() []grafana.Panel {
	return []grafana.Panel{{
		ID: 30, Type: "row", Title: "Collapsed", Collapsed: true,
		Panels: []grafana.Panel{{
			ID: 31, Type: "stat", Title: "$region",
			FieldConfig: json.RawMessage(`{"defaults":{"links":[{
				"title":"Region: ${__field.labels.region} / $region",
				"url":"/d/region-detail?var-region=${__field.labels.region}&${__url_time_range}"
			}]}}`),
		}},
	}}
}

func TestPanelLinksInterpolateClusterAndTime(t *testing.T) {
	t.Parallel()

	panel := grafana.Panel{
		ID: 51, Type: "stat",
		FieldConfig: json.RawMessage(`{"defaults":{"links":[{
			"title":"Detail ${__field.labels.cluster} / $cluster",
			"url":"/d/cluster/cluster?var-cluster=${__field.labels.cluster}&${__url_time_range}"
		}]}}`),
	}
	links := panelLinks(
		panel, nil, labeledSeriesResult("alpha"), map[string]string{labelCluster: "alpha"},
		grafana.TimeRange{From: "now-6h", To: "now"},
	)
	if len(links) != 1 {
		t.Fatalf("got %d links, want one", len(links))
	}
	link := links[0]
	if link.title != "Detail alpha / alpha" || link.dashboardUID != "cluster" || link.panelID != 0 {
		t.Fatalf("unexpected destination: %#v", link)
	}
	if got := link.variables[labelCluster]; got != "alpha" {
		t.Fatalf("cluster = %q, want alpha", got)
	}
	if link.timeRange.From != "now-6h" || link.timeRange.To != "now" {
		t.Fatalf("time range = %s to %s", link.timeRange.From, link.timeRange.To)
	}
}

func TestLinkTitleSubstitutionDoesNotReprocessValues(t *testing.T) {
	t.Parallel()

	title, ok := interpolateLinkTitle(
		"Detail ${__field.labels.region} / $region",
		map[string]string{"region": "$literal"},
		map[string]string{"region": "west"},
	)
	if !ok || title != "Detail $literal / west" {
		t.Fatalf("title = %q, ok=%v; want one-pass substitution", title, ok)
	}

	title, ok = interpolateLinkTitle("$region", nil, map[string]string{"region": allOptionValue})
	if !ok || title != allVariableLabel {
		t.Fatalf("All title = %q, ok=%v; want %q", title, ok, allVariableLabel)
	}
}

func TestGraphReusesNestedLinkWithAnyConcreteVariable(t *testing.T) {
	t.Parallel()

	links := panelLinks(
		grafana.Panel{ID: 41, Type: timeSeriesPanelType, Title: "Request rate"},
		nestedRegionLinkPanels(), labeledSeriesResult("alpha"),
		map[string]string{"region": "west"}, grafana.TimeRange{From: "now-3h", To: "now"},
	)
	if len(links) != 1 {
		t.Fatalf("nested variable-aware link = %#v, want one", links)
	}
	link := links[0]
	if link.dashboardUID != "region-detail" || link.title != "Region: west / west" {
		t.Fatalf("unexpected destination or title: %#v", link)
	}
	if len(link.variables) != 1 || link.variables["region"] != "west" {
		t.Fatalf("destination variables = %#v, want only region=west", link.variables)
	}
	if !link.preserveTimeRange || link.timeRange.From != "now-3h" || link.timeRange.To != "now" {
		t.Fatalf("destination time = %#v", link.timeRange)
	}
}

func TestGraphRejectsFallbackWithoutConcreteMatchingVariable(t *testing.T) {
	t.Parallel()

	for _, selection := range []map[string]string{
		{}, {"region": allOptionValue}, {"region": "west,east"}, {"other": "west"},
	} {
		links := panelLinks(
			grafana.Panel{Type: timeSeriesPanelType}, nestedRegionLinkPanels(),
			labeledSeriesResult("alpha"), selection, grafana.TimeRange{},
		)
		if len(links) != 0 {
			t.Errorf("selection %#v produced unsafe fallback: %#v", selection, links)
		}
	}
}

func TestPanelLinksRejectAmbiguousAndUnsafeDestinations(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		rawURL string
		result *grafana.QueryResult
	}{
		{
			name: "multiple clusters", rawURL: "/d/cluster?var-cluster=${__field.labels.cluster}",
			result: labeledSeriesResult("alpha", "beta"),
		},
		{name: "external URL", rawURL: "https://attacker.example/steal", result: labeledSeriesResult("alpha")},
		{
			name: "unknown interpolation", rawURL: "/d/cluster?var-cluster=${__data.fields.cluster}",
			result: labeledSeriesResult("alpha"),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			panel := grafana.Panel{FieldConfig: json.RawMessage(`{"defaults":{"links":[{"title":"detail","url":` +
				strconv.Quote(test.rawURL) + `}]}}`)}
			if links := panelLinks(panel, nil, test.result, nil, grafana.TimeRange{}); len(links) != 0 {
				t.Fatalf("unsafe or ambiguous links = %#v", links)
			}
		})
	}
}

func TestGraphUsesExistingClusterLink(t *testing.T) {
	t.Parallel()

	panel := grafana.Panel{ID: 41, Type: timeSeriesPanelType, Title: "Request rate"}
	links := panelLinks(
		panel, clusterLinkPanels(), labeledSeriesResult("alpha"),
		map[string]string{labelCluster: "alpha", "datasource": "prom-1"},
		grafana.TimeRange{From: "now-12h", To: "now"},
	)
	if len(links) != 1 || links[0].dashboardUID != "cluster" {
		t.Fatalf("graph links = %#v", links)
	}
	if links[0].title != testClusterLinkTitle || len(links[0].variables) != 1 ||
		links[0].variables[labelCluster] != "alpha" {
		t.Fatalf("destination variables = %#v", links[0].variables)
	}
	if links[0].timeRange.From != "now-12h" {
		t.Fatalf("destination time = %#v", links[0].timeRange)
	}
}

func TestGraphDoesNotGuessAllClusters(t *testing.T) {
	t.Parallel()

	for _, cluster := range []string{allOptionValue, allVariableLabel, ".*", "alpha,beta", ""} {
		links := panelLinks(
			grafana.Panel{Type: timeSeriesPanelType}, clusterLinkPanels(), labeledSeriesResult("alpha", "beta"),
			map[string]string{labelCluster: cluster}, grafana.TimeRange{},
		)
		if len(links) != 0 {
			t.Errorf("cluster %q produced a guessed destination: %#v", cluster, links)
		}
	}
}

func TestPanelLinksCanTargetPanel(t *testing.T) {
	t.Parallel()

	panel := grafana.Panel{FieldConfig: json.RawMessage(`{"defaults":{"links":[{
		"title":"Alerts", "url":"/d/fleet/fleet?viewPanel=14` +
		`&var-cluster=alpha&from=` + testLast24Hours + `&to=now"
	}]}}`)}
	links := panelLinks(
		panel, nil, labeledSeriesResult("alpha"), nil,
		grafana.TimeRange{From: "now-6h", To: "now"},
	)
	if len(links) != 1 || links[0].panelID != 14 {
		t.Fatalf("panel links = %#v", links)
	}
	if links[0].timeRange.From != testLast24Hours || links[0].variables[labelCluster] != "alpha" {
		t.Fatalf("target context = %#v", links[0])
	}
}

func TestPanelLinksDashboardVariableForms(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		rawURL string
		valid  bool
	}{
		{name: "braced", rawURL: "/d/cluster?var-cluster=${cluster}", valid: true},
		{name: "bare", rawURL: "/d/cluster?var-cluster=$cluster", valid: true},
		{name: "query parameter", rawURL: "/d/cluster?${cluster:queryparam}", valid: true},
		{name: "unknown", rawURL: "/d/cluster?var-cluster=$missing", valid: false},
		{name: "var prefix is not Grafana syntax", rawURL: "/d/cluster?var-cluster=${var-cluster}", valid: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			panel := grafana.Panel{FieldConfig: json.RawMessage(`{"defaults":{"links":[{
				"title":"detail", "url":` + strconv.Quote(test.rawURL) + `}]}}`)}
			links := panelLinks(
				panel, nil, labeledSeriesResult("alpha"),
				map[string]string{labelCluster: "alpha"}, grafana.TimeRange{},
			)
			if test.valid && (len(links) != 1 || links[0].variables[labelCluster] != "alpha") {
				t.Fatalf("valid variable form produced %#v", links)
			}
			if !test.valid && len(links) != 0 {
				t.Fatalf("invalid variable form produced %#v", links)
			}
		})
	}
}

func TestConfiguredLinkUsesOnlyExplicitContext(t *testing.T) {
	t.Parallel()

	panel := grafana.Panel{FieldConfig: json.RawMessage(`{"defaults":{"links":[{
		"title":"detail", "url":"/d/other?var-node=n1"
	}]}}`)}
	links := panelLinks(
		panel, nil, labeledSeriesResult("alpha"),
		map[string]string{labelCluster: allOptionValue, "datasource": "prom1", "namespace": "default"},
		grafana.TimeRange{From: "now-1h", To: "now"},
	)
	if len(links) != 1 {
		t.Fatalf("links = %#v", links)
	}
	if len(links[0].variables) != 1 || links[0].variables["node"] != "n1" {
		t.Fatalf("configured link inherited unrelated variables: %#v", links[0].variables)
	}
	if links[0].preserveTimeRange {
		t.Fatal("configured link inherited time without a time-range variable")
	}
}

func TestConfiguredLinksKeepDifferentDestinations(t *testing.T) {
	t.Parallel()

	panel := grafana.Panel{FieldConfig: json.RawMessage(`{"defaults":{"links":[
		{"title":"Detail", "url":"/d/detail?var-region=west&from=now-1h&to=now"},
		{"title":"Detail", "url":"/d/detail?var-region=east&from=now-2h&to=now"}
	]}}`)}
	links := panelLinks(panel, nil, labeledSeriesResult("alpha"), nil, grafana.TimeRange{})
	if len(links) != 2 {
		t.Fatalf("links with distinct variables/time were deduplicated: %#v", links)
	}
	if links[0].variables["region"] != "west" || links[1].variables["region"] != "east" {
		t.Fatalf("unexpected destination contexts: %#v", links)
	}
}

func TestPanelLinksCompletePartialTimeRange(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		rawURL   string
		wantFrom string
		wantTo   string
	}{
		{name: "missing to", rawURL: "/d/other?from=now-2h", wantFrom: "now-2h", wantTo: timeNow},
		{name: "missing from", rawURL: "/d/other?to=1700000000000", wantFrom: defaultTimeFrom, wantTo: "1700000000000"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			panel := grafana.Panel{FieldConfig: json.RawMessage(`{"defaults":{"links":[{
				"title":"detail", "url":` + strconv.Quote(test.rawURL) + `}]}}`)}
			links := panelLinks(panel, nil, labeledSeriesResult("alpha"), nil, grafana.TimeRange{})
			if len(links) != 1 || !links[0].preserveTimeRange {
				t.Fatalf("partial time link = %#v", links)
			}
			if links[0].timeRange.From != test.wantFrom || links[0].timeRange.To != test.wantTo {
				t.Fatalf("time range = %s to %s, want %s to %s",
					links[0].timeRange.From, links[0].timeRange.To, test.wantFrom, test.wantTo)
			}
		})
	}
}

func TestGraphWaitsForDataBeforeOfferingLinks(t *testing.T) {
	t.Parallel()

	panel := grafana.Panel{
		Type: timeSeriesPanelType,
		FieldConfig: json.RawMessage(`{"defaults":{"links":[{
			"title":"Configured", "url":"/d/configured"
		}]}}`),
	}
	variables := map[string]string{labelCluster: "alpha"}
	if links := panelLinks(panel, nil, nil, variables, grafana.TimeRange{}); len(links) != 0 {
		t.Fatalf("loading panel offered links: %#v", links)
	}
	links := panelLinks(panel, nil, labeledSeriesResult("alpha"), variables, grafana.TimeRange{})
	if len(links) != 1 || links[0].dashboardUID != "configured" {
		t.Fatalf("loaded configured link was replaced: %#v", links)
	}
}

func TestDashboardUsesInitialDrilldownVariables(t *testing.T) {
	t.Parallel()

	view := newDashboardView(nil, "cluster")
	view.dashboard = &grafana.Dashboard{
		Title: "Destination fixture",
		Templating: grafana.Templating{List: []grafana.TemplateVariable{{
			Name: labelCluster, Type: "constant",
			Current: grafana.TemplateVariableCurrent{Value: json.RawMessage(`"alpha"`)},
			Options: []grafana.TemplateVariableOption{{Text: "alpha", Value: "alpha"}, {Text: "beta", Value: "beta"}},
		}}},
	}
	view.initialVariables = map[string]string{labelCluster: "beta"}
	resolved, ok := view.resolveVariables()().(variablesResolvedMsg)
	if !ok {
		t.Fatal("constant variables did not resolve")
	}
	view.Update(resolved)
	if view.variableValues[labelCluster] != "beta" {
		t.Fatalf("target cluster = %q, want beta", view.variableValues[labelCluster])
	}
	if view.initialVariables != nil {
		t.Fatal("initial drill-down variables should be consumed after validation")
	}
}

const (
	testLast24Hours      = "now-24h"
	testClusterLinkTitle = "Cluster details: alpha"
)
