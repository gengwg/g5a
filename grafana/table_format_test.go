//nolint:exhaustruct // API fixtures intentionally vary relevant fields only
package grafana_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gengwg/g5a/grafana"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Prometheus answers one frame per series, with the labels on the value field.
const (
	seriesRequests = `{"schema":{"refId":"A","meta":{"type":"numeric-multi"},"fields":[
		{"name":"Time","type":"time"},
		{"name":"Value","type":"number","labels":{"instance":"10.0.0.1:9100","code":"200"},
			"config":{"displayNameFromDS":"legend is ignored"}}
	]},"data":{"values":[[1700000000000,1700000060000],[7,8]]}}`
	seriesUp = `{"schema":{"refId":"A","meta":{"type":"numeric-multi"},"fields":[
		{"name":"Time","type":"time"},
		{"name":"Value","type":"number","labels":{"instance":"10.0.0.2:9100","job":"node"}}
	]},"data":{"values":[[1700000000000],[null]]}}`
	seriesUnlabelled = `{"schema":{"refId":"B","meta":{"type":"numeric-multi"},"fields":[
		{"name":"Time","type":"time"},{"name":"Value","type":"number","labels":{}}
	]},"data":{"values":[[1700000000000],[3]]}}`
	sqlTable = `{"schema":{"refId":"A","fields":[
		{"name":"created","type":"time"},{"name":"orders","type":"number"}
	]},"data":{"values":[[1700000000000],[5]]}}`
)

func TestQueryPanel_TableFormat(t *testing.T) {
	t.Parallel()

	tableA := `{"refId":"A","expr":"a","format":"table"}`
	tableB := `{"refId":"B","expr":"b","format":"table"}`
	tests := []struct {
		name       string
		panelType  string
		targets    []string
		response   string
		wantFields []string
		wantValues []string
	}{
		{
			name: "one row per sample with every label", panelType: "table",
			targets:    []string{tableA},
			response:   `{"A":{"frames":[` + seriesRequests + `,` + seriesUp + `]}}`,
			wantFields: []string{"Time", "code", "instance", "job", "Value"},
			wantValues: []string{
				`[1700000000000,1700000000000,1700000060000]`,
				`["200","","200"]`,
				`["10.0.0.1:9100","10.0.0.2:9100","10.0.0.1:9100"]`,
				`["","node",""]`,
				`[7,null,8]`,
			},
		},
		{
			name: "several queries name their value columns", panelType: "table",
			targets:    []string{tableA, tableB},
			response:   `{"A":{"frames":[` + seriesUp + `]},"B":{"frames":[` + seriesUnlabelled + `]}}`,
			wantFields: []string{"Time", "instance", "job", "Value #A"},
			wantValues: []string{`[1700000000000]`, `["10.0.0.2:9100"]`, `["node"]`, `[null]`},
		},
		{
			name: "tables from other datasources are left alone", panelType: "table",
			targets:    []string{tableA},
			response:   `{"A":{"frames":[` + sqlTable + `]}}`,
			wantFields: []string{"created", "orders"},
			wantValues: []string{`[1700000000000]`, `[5]`},
		},
		{
			name: "a frame without its data does not panic", panelType: "table",
			targets: []string{tableA},
			response: `{"A":{"frames":[` + seriesUp + `,{"schema":{"refId":"A","fields":[
				{"name":"Time","type":"time"},{"name":"Value","type":"number","labels":{"job":"x"}}
			]},"data":{"values":[]}}]}}`,
			wantFields: []string{"Time", "instance", "job", "Value"},
			wantValues: []string{`[1700000000000]`, `["10.0.0.2:9100"]`, `["node"]`, `[null]`},
		},
		{
			name: "other formats keep labels on the field", panelType: "table",
			targets:    []string{`{"refId":"A","expr":"a","format":"time_series"}`},
			response:   `{"A":{"frames":[` + seriesUp + `]}}`,
			wantFields: []string{"Time", "Value"},
			wantValues: []string{`[1700000000000]`, `[null]`},
		},
		{
			name: "other panels keep labels to name their series", panelType: "bargauge",
			targets:    []string{tableA},
			response:   `{"A":{"frames":[` + seriesUp + `]}}`,
			wantFields: []string{"Time", "Value"},
			wantValues: []string{`[1700000000000]`, `[null]`},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			result := queryFixture(t, test.panelType, test.targets, nil, test.response)
			frames := result.Results["A"].Frames
			require.Len(t, frames, 1)
			assert.Equal(t, test.wantFields, fieldNames(frames[0]))
			values := make([]string, 0, len(frames[0].Data.Values))
			for _, column := range frames[0].Data.Values {
				values = append(values, string(column))
			}
			assert.Equal(t, test.wantValues, values)
		})
	}
}

// Transformations see the label columns and the names Grafana gives the values.
func TestQueryPanel_TableFormatFeedsTransformations(t *testing.T) {
	t.Parallel()

	result := queryFixture(t, "table",
		[]string{`{"refId":"A","expr":"a","format":"table"}`, `{"refId":"B","expr":"b","format":"table"}`},
		[]grafana.Transformation{
			{ID: "merge", Options: json.RawMessage(`{}`)},
		},
		`{"A":{"frames":[`+seriesUp+`]},"B":{"frames":[`+seriesUnlabelled+`]}}`,
	)
	require.Len(t, result.Results, 1)
	assert.Equal(t,
		[]string{"Time", "instance", "job", "Value #A", "Value #B"}, fieldNames(result.Results["A"].Frames[0]),
	)
}

func queryFixture(
	t *testing.T,
	panelType string,
	targets []string,
	transformations []grafana.Transformation,
	response string,
) *grafana.QueryResult {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/datasources" {
			_, _ = w.Write([]byte(`[{"uid":"prom1","name":"Prometheus","type":"prometheus"}]`))
			return
		}
		_, _ = w.Write([]byte(`{"results":` + response + `}`))
	}))
	t.Cleanup(server.Close)
	client, err := grafana.NewClient(server.URL, grafana.WithHTTPClient(server.Client()))
	require.NoError(t, err)
	panel := grafana.Panel{
		ID: 1, Type: panelType, Transformations: transformations,
		Datasource: &grafana.DatasourceRef{UID: "prom1", Type: "prometheus"},
	}
	for _, target := range targets {
		panel.Targets = append(panel.Targets, mustUnmarshalTarget(t, target))
	}
	result, err := client.QueryPanel(
		t.Context(), panel, grafana.TimeRange{From: "now-1h", To: "now"}, 100, nil, nil, nil,
	)
	require.NoError(t, err)

	return result
}

func fieldNames(frame grafana.DataFrame) []string {
	names := make([]string, 0, len(frame.Schema.Fields))
	for _, field := range frame.Schema.Fields {
		names = append(names, field.Name)
	}

	return names
}
