//nolint:exhaustruct // sparse fixtures focus on variable order
package grafana_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gengwg/g5a/grafana"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// labelServer answers label_values queries and records the selector of each label.
type labelServer struct {
	mu        sync.Mutex
	labels    []string
	selectors map[string]string
}

func newLabelClient(t *testing.T, values map[string][]string) (*grafana.Client, *labelServer) {
	t.Helper()
	recorder := &labelServer{selectors: map[string]string{}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/datasources" {
			_, _ = w.Write([]byte(`[{"uid":"prom1","name":"Main","type":"prometheus"}]`))
			return
		}
		label := strings.TrimSuffix(r.URL.Path[strings.LastIndex(r.URL.Path, "/label/")+len("/label/"):], "/values")
		recorder.mu.Lock()
		recorder.labels = append(recorder.labels, label)
		recorder.selectors[label] = r.URL.Query().Get("match[]")
		recorder.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": values[label]})
	}))
	t.Cleanup(server.Close)
	client, err := grafana.NewClient(server.URL, grafana.WithHTTPClient(server.Client()))
	require.NoError(t, err)

	return client, recorder
}

func labelVariable(name, definition, current string) grafana.TemplateVariable {
	return grafana.TemplateVariable{
		Name: name, Type: "query", Refresh: 1, Multi: true, IncludeAll: true,
		Datasource: &grafana.DatasourceRef{UID: "prom1", Type: "prometheus"}, Definition: definition,
		Current: grafana.TemplateVariableCurrent{Value: json.RawMessage(current)},
	}
}

func lastHour() grafana.TimeRange { return grafana.TimeRange{From: "now-1h", To: "now"} }

// The order of a dashboard's variables only decides how they are shown.
func TestVariableListedBeforeItsParent(t *testing.T) {
	t.Parallel()

	client, server := newLabelClient(t, map[string][]string{
		"cluster": {"c1", "c2"}, "node": {"n1"}, "disk": {"d1"},
	})
	variables := []grafana.TemplateVariable{
		labelVariable("disk", `label_values(up{node=~"$node"}, disk)`, `["$__all"]`),
		labelVariable("node", `label_values(up{cluster=~"${cluster}"}, node)`, `["$__all"]`),
		labelVariable("cluster", "label_values(up, cluster)", `["$__all"]`),
	}

	options, selections, err := client.ResolveVariableOptionsWithTimeRange(t.Context(), variables, lastHour())
	require.NoError(t, err)
	assert.Equal(t, []string{"cluster", "node", "disk"}, server.labels)
	assert.Equal(t, `up{cluster=~"(c1|c2)"}`, server.selectors["node"])
	assert.Equal(t, `up{node=~"n1"}`, server.selectors["disk"])
	assert.Equal(t, map[string][]string{"cluster": {"c1", "c2"}, "node": {"n1"}, "disk": {"d1"}}, options)

	selections["cluster"] = "c2"
	_, _, err = client.ResolveVariableOptionsWithChanges(
		t.Context(), variables, lastHour(), selections, false, options, map[string]bool{"cluster": true},
	)
	require.NoError(t, err)
	assert.Equal(t, `up{cluster=~"c2"}`, server.selectors["node"])
	assert.Equal(t, []string{"cluster", "node", "disk", "node", "disk"}, server.labels)
}

func TestVariableListedBeforeItsDatasource(t *testing.T) {
	t.Parallel()

	for _, uid := range []string{"", "$datasource"} {
		client, _ := newLabelClient(t, map[string][]string{"node": {"n1"}})
		node := labelVariable("node", "label_values(up, node)", `"n1"`)
		node.Datasource = &grafana.DatasourceRef{UID: uid, Type: "prometheus"}
		options, _, err := client.ResolveVariableOptionsWithTimeRange(t.Context(), []grafana.TemplateVariable{
			node, {Name: "datasource", Type: "datasource", Query: json.RawMessage(`"prometheus"`)},
		}, lastHour())
		require.NoError(t, err, "datasource %q", uid)
		assert.Equal(t, []string{"n1"}, options["node"])
	}
}

func TestVariableOrderIsStableAndEndsOnCycles(t *testing.T) {
	t.Parallel()

	client, server := newLabelClient(t, map[string][]string{"a": {"a1"}, "b": {"b1"}, "c": {"c1"}, "d": {"d1"}})
	options, _, err := client.ResolveVariableOptionsWithTimeRange(t.Context(), []grafana.TemplateVariable{
		labelVariable("d", "label_values(up, d)", `"d1"`),
		labelVariable("c", `label_values(up{c=~"$c"}, c)`, `"c1"`),
		labelVariable("a", `label_values(up{b=~"$b"}, a)`, `"a1"`),
		labelVariable("b", `label_values(up{a=~"$a"}, b)`, `"b1"`),
	}, lastHour())
	require.NoError(t, err)
	assert.Len(t, options, 4)
	assert.Equal(t, []string{"d", "c"}, server.labels[:2])
	assert.Len(t, server.labels, 4)
}

// A label value may contain the comma that separates selected values.
func TestSelectedValueWithComma(t *testing.T) {
	t.Parallel()

	const company = "Example, Inc."
	owners := []string{company, "a", "b"}
	tests := []struct {
		name      string
		multi     bool
		selection string
		saved     string
		want      string
		title     string
	}{
		{"saved list", true, "", `["Example, Inc.","a"]`, `up{owner=~"(Example, Inc\\.|a)"}`, company + " + a"},
		{"saved value", false, "", `"Example, Inc."`, `up{owner=~"Example, Inc."}`, company},
		{"one value of a link", true, company, `"a"`, `up{owner=~"Example, Inc\\."}`, company},
		{"one value, not multi", false, company, `"a"`, `up{owner=~"Example, Inc."}`, company},
		{"joined values of a link", true, "a,b", `"a"`, `up{owner=~"(a|b)"}`, "a + b"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			client, server := newLabelClient(t, map[string][]string{"owner": owners, "node": {"n1"}})
			owner := labelVariable("owner", "label_values(up, owner)", test.saved)
			owner.Multi, owner.IncludeAll = test.multi, false
			variables := []grafana.TemplateVariable{
				owner, labelVariable("node", `label_values(up{owner=~"$owner"}, node)`, `"n1"`),
			}
			options, selections, err := client.ResolveVariableOptionsWithSelections(
				t.Context(), variables, lastHour(), map[string]string{"owner": test.selection},
			)
			require.NoError(t, err)
			assert.Equal(t, test.want, server.selectors["node"])

			// The selection survives another round and reaches the panels.
			_, again, err := client.ResolveVariableOptionsWithSelections(t.Context(), variables, lastHour(), selections)
			require.NoError(t, err)
			assert.Equal(t, selections, again)
			panels := grafana.ExpandPanels(
				[]grafana.Panel{{ID: 1, Title: "$owner"}}, variables, options, selections,
			)
			assert.Equal(t, test.title, panels[0].Panel.Title)
		})
	}
}

func TestRepeatForValueWithComma(t *testing.T) {
	t.Parallel()

	variable := labelVariable("owner", "", `["Example, Inc.","a"]`)
	panel := grafana.Panel{ID: 1, Title: "$owner", Repeat: "owner", GridPos: grafana.GridPos{W: 12, H: 4}}
	options := map[string][]string{"owner": {"Example, Inc.", "a", "b"}}
	instances := grafana.ExpandPanels([]grafana.Panel{panel}, []grafana.TemplateVariable{variable}, options, nil)
	require.Len(t, instances, 2)
	assert.Equal(t, "Example, Inc.", instances[0].Panel.Title)
	assert.Equal(t, "a", instances[1].Panel.Title)
	assert.Equal(t, `{owner=~"Example, Inc\\."}`, grafana.ResolveVariables(
		`{owner=~"$owner"}`, []grafana.TemplateVariable{variable}, instances[0].Variables,
	))
}
