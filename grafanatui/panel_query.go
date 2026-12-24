package grafanatui

import (
	"context"
	"fmt"

	"github.com/gengwg/g5a/grafana"
)

func queryPanelData(
	ctx context.Context,
	client *grafana.Client,
	dashboardUID string,
	panel grafana.Panel,
	timeRange grafana.TimeRange,
	maxDataPoints int,
	variables []grafana.TemplateVariable,
	variableOverrides map[string]string,
	variableOptions map[string][]string,
	allPanels []grafana.Panel,
	failedVariables grafana.VariablesError,
) (*grafana.QueryResult, error) {
	result, err := queryResolvedPanel(
		ctx, client, dashboardUID, panel, timeRange, maxDataPoints,
		variables, variableOverrides, variableOptions, allPanels,
	)
	failed := failedVariables.UsedBy(panel)
	switch {
	case len(failed) == 0:
		return result, err
	case err != nil:
		return nil, fmt.Errorf("%w; %w", err, failed)
	default:
		result.Warnings = append([]string{failed.Error()}, result.Warnings...)

		return result, nil
	}
}

func queryResolvedPanel(
	ctx context.Context,
	client *grafana.Client,
	dashboardUID string,
	panel grafana.Panel,
	timeRange grafana.TimeRange,
	maxDataPoints int,
	variables []grafana.TemplateVariable,
	variableOverrides map[string]string,
	variableOptions map[string][]string,
	allPanels []grafana.Panel,
) (*grafana.QueryResult, error) {
	variables = withResolvedVariableOptions(variables, variableOptions)
	if panel.Type == "alertlist" {
		result, err := client.QueryAlertList(ctx, panel, dashboardUID, variables, variableOverrides)
		if err != nil {
			return nil, fmt.Errorf("querying alert list: %w", err)
		}
		return result, nil
	}

	result, err := client.QueryPanel(
		ctx, panel, timeRange, maxDataPoints,
		variables, variableOverrides, allPanels,
	)
	if err != nil {
		return nil, fmt.Errorf("querying panel data: %w", err)
	}

	return result, nil
}

// optionsToKeep returns the options to pass to the next resolution, which
// fetches a missing variable again.
func optionsToKeep(options map[string][]string, failed grafana.VariablesError) map[string][]string {
	kept := cloneVariableOptions(options)
	for name := range failed {
		delete(kept, name)
	}

	return kept
}

// restoreOptions puts back the earlier options of variables that failed.
func restoreOptions(options, earlier map[string][]string, failed grafana.VariablesError) {
	for name := range failed {
		if values, ok := earlier[name]; ok {
			options[name] = values
		}
	}
}

func withResolvedVariableOptions(
	variables []grafana.TemplateVariable,
	options map[string][]string,
) []grafana.TemplateVariable {
	resolved := append([]grafana.TemplateVariable(nil), variables...)
	for index := range resolved {
		values, ok := options[resolved[index].Name]
		if !ok {
			continue
		}
		resolved[index].Options = make([]grafana.TemplateVariableOption, 0, len(values))
		for _, value := range values {
			resolved[index].Options = append(resolved[index].Options, grafana.TemplateVariableOption{
				Text: value, Value: value, Selected: false,
			})
		}
	}

	return resolved
}
