//nolint:exhaustruct // variable fixtures intentionally vary relevant fields only
package grafana_test

import (
	"encoding/json"
	"regexp"
	"strconv"
	"testing"

	"github.com/gengwg/g5a/grafana"
)

func TestResolveVariables_SimpleVar(t *testing.T) {
	t.Parallel()

	variables := []grafana.TemplateVariable{
		{ //nolint:exhaustruct // test only sets relevant fields
			Name: "instance",
			Type: "query",
			Current: grafana.TemplateVariableCurrent{
				Text:  json.RawMessage(`"localhost"`),
				Value: json.RawMessage(`"localhost:9090"`),
			},
		},
	}

	got := grafana.ResolveVariables(`up{instance="$instance"}`, variables, nil)
	want := `up{instance="localhost:9090"}`

	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestResolveVariables_BracedVar(t *testing.T) {
	t.Parallel()

	variables := []grafana.TemplateVariable{
		{ //nolint:exhaustruct // test only sets relevant fields
			Name: "job",
			Type: "query",
			Current: grafana.TemplateVariableCurrent{
				Text:  json.RawMessage(`"prometheus"`),
				Value: json.RawMessage(`"prometheus"`),
			},
		},
	}

	got := grafana.ResolveVariables(`up{job="${job}"}`, variables, nil)
	want := `up{job="prometheus"}`

	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestResolveVariables_MultiValue(t *testing.T) {
	t.Parallel()

	variables := []grafana.TemplateVariable{
		{ //nolint:exhaustruct // test only sets relevant fields
			Name: "instance",
			Type: "query",
			Current: grafana.TemplateVariableCurrent{
				Text:  json.RawMessage(`"All"`),
				Value: json.RawMessage(`["host1:9090","host2:9090","host3:9090"]`),
			},
		},
	}

	got := grafana.ResolveVariables(`up{instance=~"$instance"}`, variables, nil)
	want := `up{instance=~"(host1:9090|host2:9090|host3:9090)"}`

	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestResolveVariables_NoVariables(t *testing.T) {
	t.Parallel()

	expr := `rate(http_requests_total[5m])`
	got := grafana.ResolveVariables(expr, nil, nil)

	if got != expr {
		t.Errorf("got %q, want %q", got, expr)
	}
}

func TestResolveVariables_UnknownVariable(t *testing.T) {
	t.Parallel()

	variables := []grafana.TemplateVariable{
		{ //nolint:exhaustruct // test only sets relevant fields
			Name: "known",
			Type: "query",
			Current: grafana.TemplateVariableCurrent{
				Text:  json.RawMessage(`"value"`),
				Value: json.RawMessage(`"value"`),
			},
		},
	}

	expr := `up{instance="$unknown", job="$known"}`
	got := grafana.ResolveVariables(expr, variables, nil)
	want := `up{instance="$unknown", job="value"}`

	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestResolveVariables_BracedWithFormat(t *testing.T) {
	t.Parallel()

	variables := []grafana.TemplateVariable{
		{ //nolint:exhaustruct // test only sets relevant fields
			Name: "instance",
			Type: "query",
			Current: grafana.TemplateVariableCurrent{
				Text:  json.RawMessage(`"host1"`),
				Value: json.RawMessage(`"host1:9090"`),
			},
		},
	}

	got := grafana.ResolveVariables(`up{instance="${instance:regex}"}`, variables, nil)
	want := `up{instance="host1:9090"}`

	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestResolveVariables_RegexEscapesMultiValue(t *testing.T) {
	t.Parallel()

	variables := []grafana.TemplateVariable{{
		Name: "cluster", Type: "query", Multi: true,
		Current: grafana.TemplateVariableCurrent{
			Value: json.RawMessage(`["a.1","b-2"]`),
		},
	}}

	got := grafana.ResolveVariables(`up{cluster=~"${cluster:regex}"}`, variables, nil)
	want := `up{cluster=~"(a\.1|b-2)"}`
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// The default format goes inside a quoted PromQL or LogQL string, so unquoting
// it must give a regex that matches exactly the selected values.
func TestResolveVariables_DefaultFormatSurvivesQuotedString(t *testing.T) {
	t.Parallel()

	values := []string{"10.0.0.1:9100", "node+1", "disk(a)", `share\data`}
	saved, err := json.Marshal(values)
	if err != nil {
		t.Fatal(err)
	}
	options := make([]grafana.TemplateVariableOption, 0, len(values))
	for _, value := range values {
		options = append(options, grafana.TemplateVariableOption{Text: value, Value: value})
	}
	tests := []struct {
		name     string
		variable grafana.TemplateVariable
		override string
		want     string
		matches  []string
	}{
		{
			name:     "several values",
			variable: grafana.TemplateVariable{Multi: true, Current: grafana.TemplateVariableCurrent{Value: saved}},
			want:     `"(10\\.0\\.0\\.1:9100|node\\+1|disk\\(a\\)|share\\\\data)"`,
			matches:  values,
		},
		{
			name:     "all values",
			variable: grafana.TemplateVariable{IncludeAll: true, Options: options},
			override: "$__all",
			want:     `"(10\\.0\\.0\\.1:9100|node\\+1|disk\\(a\\)|share\\\\data)"`,
			matches:  values,
		},
		{
			name:     "one value",
			variable: grafana.TemplateVariable{Multi: true},
			override: "10.0.0.1:9100",
			want:     `"10\\.0\\.0\\.1:9100"`,
			matches:  values[:1],
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			test.variable.Name = "instance"
			got := grafana.ResolveVariables(
				`"$instance"`, []grafana.TemplateVariable{test.variable}, map[string]string{"instance": test.override},
			)
			if got != test.want {
				t.Errorf("got %s, want %s", got, test.want)
			}
			unquoted, err := strconv.Unquote(got)
			if err != nil {
				t.Fatalf("%s is not a valid quoted string: %v", got, err)
			}
			matcher := regexp.MustCompile("^(?:" + unquoted + ")$")
			for _, value := range test.matches {
				if !matcher.MatchString(value) {
					t.Errorf("%s does not match %q", got, value)
				}
			}
			if matcher.MatchString("10x0x0x1:9100") {
				t.Errorf("%s matches an unselected value", got)
			}
		})
	}
}

func TestResolveVariables_All(t *testing.T) {
	t.Parallel()

	variables := []grafana.TemplateVariable{{
		Name: "cluster", Type: "query", Multi: true, IncludeAll: true,
		Current: grafana.TemplateVariableCurrent{
			Value: json.RawMessage(`"$__all"`),
		},
		Options: []grafana.TemplateVariableOption{
			{Text: "All", Value: "$__all"},
			{Text: "alpha", Value: "alpha"},
			{Text: "beta", Value: "beta"},
		},
	}}

	got := grafana.ResolveVariables(`up{cluster=~"$cluster"}`, variables, nil)
	want := `up{cluster=~"(alpha|beta)"}`
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestResolveVariables_CustomAllValue(t *testing.T) {
	t.Parallel()

	variables := []grafana.TemplateVariable{
		{
			Name: "cluster", Type: "query", Multi: true, IncludeAll: true, AllValue: "$env",
			Current: grafana.TemplateVariableCurrent{Value: json.RawMessage(`"$__all"`)},
		},
		{
			Name: "env", Type: "query",
			Current: grafana.TemplateVariableCurrent{Value: json.RawMessage(`"prod"`)},
		},
	}

	got := grafana.ResolveVariables(`up{cluster=~"$cluster"}`, variables, nil)
	want := `up{cluster=~"prod"}`
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestResolveVariables_PreservesLiteralEquality(t *testing.T) {
	t.Parallel()

	variables := []grafana.TemplateVariable{{
		Name: "env", Type: "query",
		Current: grafana.TemplateVariableCurrent{Value: json.RawMessage(`"prod"`)},
	}}
	tests := []struct {
		name string
		expr string
		want string
	}{
		{
			name: "SQL",
			expr: `SELECT * FROM metrics WHERE job=".*" AND env="$env"`,
			want: `SELECT * FROM metrics WHERE job=".*" AND env="prod"`,
		},
		{
			name: "literal Prometheus matcher",
			expr: `up{job=".*",env="$env"}`,
			want: `up{job=".*",env="prod"}`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got := grafana.ResolveVariables(test.expr, variables, nil)
			if got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}
}
