package grafanatui

import (
	"log/slog"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/gengwg/g5a/grafana"
)

type panelLink struct {
	title             string
	dashboardUID      string
	panelID           int
	variables         map[string]string
	timeRange         grafana.TimeRange
	preserveTimeRange bool
}

type panelLinkArea struct {
	start int
	end   int
	index int
}

var (
	fieldLabelLinkPattern = regexp.MustCompile(`\$\{__field\.labels\.([A-Za-z_][A-Za-z0-9_]*)\}`)
	dashboardVariableLink = regexp.MustCompile(`\$\{(\w+)(?::([^}]*))?\}|\$(\w+)`)
	linkTitlePattern      = regexp.MustCompile(
		`\$\{__field\.labels\.([A-Za-z_][A-Za-z0-9_]*)\}` +
			`|\$\{(\w+)(?::([^}]*))?\}|\$(\w+)`,
	)
	dashboardPathLink = regexp.MustCompile(`^/(?:d|d-solo)/([^/]+)(?:/[^/]*)?$`)
)

const (
	timeSeriesPanelType  = "timeseries"
	legacyGraphPanelType = "graph"
	allVariableLabel     = "All"
)

func panelLinks(
	panel grafana.Panel,
	dashboardPanels []grafana.Panel,
	result *grafana.QueryResult,
	variables map[string]string,
	timeRange grafana.TimeRange,
) []panelLink {
	if result == nil {
		return nil
	}
	links := configuredPanelLinks(panel, result, variables, timeRange)

	if len(links) == 0 && (panel.Type == timeSeriesPanelType || panel.Type == legacyGraphPanelType) {
		if configured, labels, ok := existingVariableLink(dashboardPanels, variables); ok {
			link, ok := interpolatePanelLink(configured, labels, variables, timeRange)
			if ok {
				links = append(links, link)
			}
		}
	}

	return links
}

// existingVariableLink returns a field link and concrete variable substitutions
// when all of its field-label placeholders can be resolved.
func existingVariableLink(
	panels []grafana.Panel,
	variables map[string]string,
) (grafana.DashboardLink, map[string]string, bool) {
	for _, panel := range grafana.FlattenPanels(panels) {
		config := resolveFieldConfig(panel.FieldConfig, "")
		for _, link := range config.links {
			if !strings.HasPrefix(link.URL, "/d/") && !strings.HasPrefix(link.URL, "/d-solo/") {
				continue
			}
			labels, ok := concreteLinkLabels(link.URL, variables)
			if ok {
				return link, labels, true
			}
		}
	}

	return grafana.DashboardLink{Title: "", URL: ""}, nil, false
}

func concreteLinkLabels(rawURL string, variables map[string]string) (map[string]string, bool) {
	matches := fieldLabelLinkPattern.FindAllStringSubmatch(rawURL, -1)
	if len(matches) == 0 {
		return nil, false
	}
	labels := make(map[string]string, len(matches))
	for _, match := range matches {
		name := match[1]
		value := concreteVariableValue(variables[name])
		if value == "" {
			return nil, false
		}
		labels[name] = value
	}

	return labels, true
}

func configuredPanelLinks(
	panel grafana.Panel,
	result *grafana.QueryResult,
	variables map[string]string,
	timeRange grafana.TimeRange,
) []panelLink {
	links := make([]panelLink, 0)
	seen := make(map[string]bool)
	if result == nil {
		return links
	}
	labels := consistentNumericLabels(result)
	for _, refID := range sortedRefIDs(result) {
		for _, frame := range result.Results[refID].Frames {
			for _, field := range frame.Schema.Fields {
				if field.Type != fieldTypeNumber {
					continue
				}
				config := applyFieldConfig(resolveFieldConfig(field.Config, field.Name), panel.FieldConfig, field.Name)
				for _, configured := range config.links {
					link, ok := interpolatePanelLink(configured, labels, variables, timeRange)
					key := link.dashboardUID + "\x00" + strconv.Itoa(link.panelID) + "\x00" + link.title +
						"\x00" + allVariablesQuery(link.variables) + "\x00" + timeRangeQuery(link.timeRange)
					if ok && !seen[key] {
						links = append(links, link)
						seen[key] = true
					}
				}
			}
		}
	}

	return links
}

func sortedRefIDs(result *grafana.QueryResult) []string {
	refIDs := make([]string, 0, len(result.Results))
	for refID := range result.Results {
		refIDs = append(refIDs, refID)
	}
	slices.Sort(refIDs)

	return refIDs
}

func consistentNumericLabels(result *grafana.QueryResult) map[string]string {
	labels := make(map[string]string)
	ambiguous := make(map[string]bool)
	for _, refID := range sortedRefIDs(result) {
		for _, frame := range result.Results[refID].Frames {
			for _, field := range frame.Schema.Fields {
				if field.Type != fieldTypeNumber {
					continue
				}
				for name, value := range field.Labels {
					if previous, exists := labels[name]; exists && previous != value {
						ambiguous[name] = true
						continue
					}
					labels[name] = value
				}
			}
		}
	}
	for name := range ambiguous {
		delete(labels, name)
	}

	return labels
}

//nolint:exhaustruct // an empty link is the invalid result
func interpolatePanelLink(
	configured grafana.DashboardLink,
	labels map[string]string,
	variables map[string]string,
	timeRange grafana.TimeRange,
) (panelLink, bool) {
	resolved := true
	rawURL := fieldLabelLinkPattern.ReplaceAllStringFunc(configured.URL, func(match string) string {
		name := fieldLabelLinkPattern.FindStringSubmatch(match)[1]
		value, ok := labels[name]
		if !ok {
			resolved = false
			return ""
		}

		return url.QueryEscape(value)
	})
	rawURL = strings.ReplaceAll(rawURL, "${__url_time_range}", timeRangeQuery(timeRange))
	rawURL = strings.ReplaceAll(rawURL, "${__all_variables}", allVariablesQuery(variables))
	rawURL = dashboardVariableLink.ReplaceAllStringFunc(rawURL, func(match string) string {
		parts := dashboardVariableLink.FindStringSubmatch(match)
		name := parts[1]
		if name == "" {
			name = parts[3]
		}
		value, exists := variables[name]
		if !exists || (parts[2] != "" && parts[2] != "queryparam") {
			resolved = false
			return ""
		}
		if parts[2] == "queryparam" {
			return variableQueryParameter(name, value)
		}

		return url.QueryEscape(grafana.SelectionText(value))
	})
	if !resolved || strings.Contains(rawURL, "$") {
		slog.Debug("dropping unresolved panel link")
		return panelLink{}, false
	}

	title, ok := interpolateLinkTitle(configured.Title, labels, variables)
	if !ok {
		return panelLink{}, false
	}

	return parseInternalPanelLink(title, rawURL)
}

func interpolateLinkTitle(raw string, labels, variables map[string]string) (string, bool) {
	resolved := true
	title := linkTitlePattern.ReplaceAllStringFunc(raw, func(match string) string {
		parts := linkTitlePattern.FindStringSubmatch(match)
		if parts[1] != "" {
			value, ok := labels[parts[1]]
			if !ok {
				resolved = false
				return ""
			}

			return value
		}
		name := parts[2]
		if name == "" {
			name = parts[4]
		}
		value, exists := variables[name]
		if !exists || parts[3] != "" {
			resolved = false
			return ""
		}
		if value == allOptionValue || value == allVariableLabel || value == ".*" {
			return allVariableLabel
		}

		return grafana.SelectionText(value)
	})

	return title, resolved
}

//nolint:exhaustruct // an empty link is the invalid result
func parseInternalPanelLink(
	title, rawURL string,
) (panelLink, bool) {
	parsed, err := url.Parse(rawURL)
	if err != nil || !safeInternalURL(parsed) {
		return panelLink{}, false
	}
	uid, ok := dashboardLinkUID(parsed.Path)
	if !ok {
		return panelLink{}, false
	}

	query := parsed.Query()
	variables := linkVariables(query)
	timeRange, preserveTimeRange := linkedTimeRange(query)
	panelID, ok := linkedPanelID(query)
	if !ok {
		return panelLink{}, false
	}
	if title == "" {
		title = "Details"
	}

	return panelLink{
		title: title, dashboardUID: uid, panelID: panelID,
		variables: variables,
		timeRange: timeRange, preserveTimeRange: preserveTimeRange,
	}, true
}

func linkedTimeRange(query url.Values) (grafana.TimeRange, bool) {
	from, to := query.Get("from"), query.Get("to")
	if from == "" && to == "" {
		return grafana.TimeRange{From: "", To: "", Timezone: "", WeekStart: "", NowDelay: ""}, false
	}
	if from == "" {
		from = defaultTimeFrom
	}
	if to == "" {
		to = timeNow
	}

	return grafana.TimeRange{
		From: from, To: to, Timezone: "", WeekStart: "", NowDelay: "",
	}, true
}

func safeInternalURL(parsed *url.URL) bool {
	return !parsed.IsAbs() && parsed.Host == "" && parsed.User == nil && parsed.Fragment == ""
}

func dashboardLinkUID(path string) (string, bool) {
	matches := dashboardPathLink.FindStringSubmatch(path)
	if matches == nil {
		return "", false
	}
	uid, err := url.PathUnescape(matches[1])

	return uid, err == nil && uid != "" && uid != "." && uid != ".."
}

func linkVariables(query url.Values) map[string]string {
	variables := make(map[string]string)
	for name, values := range query {
		if strings.HasPrefix(name, "var-") && len(values) > 0 {
			variables[strings.TrimPrefix(name, "var-")] = grafana.SelectionFromQuery(values)
		}
	}

	return variables
}

func linkedPanelID(query url.Values) (int, bool) {
	raw := query.Get("viewPanel")
	if raw == "" {
		return 0, true
	}
	panelID, err := strconv.Atoi(raw)

	return panelID, err == nil && panelID > 0
}

func timeRangeQuery(timeRange grafana.TimeRange) string {
	query := url.Values{}
	query.Set("from", timeRange.From)
	query.Set("to", timeRange.To)

	return query.Encode()
}

func allVariablesQuery(variables map[string]string) string {
	names := make([]string, 0, len(variables))
	for name := range variables {
		names = append(names, name)
	}
	slices.Sort(names)
	parts := make([]string, 0, len(names))
	for _, name := range names {
		parts = append(parts, variableQueryParameter(name, variables[name]))
	}

	return strings.Join(parts, "&")
}

func variableQueryParameter(name, value string) string {
	values := strings.Split(value, ",")
	if value == allOptionValue || value == allVariableLabel || value == ".*" {
		values = []string{allVariableLabel}
	}
	parts := make([]string, 0, len(values))
	for _, item := range values {
		parts = append(parts, "var-"+url.QueryEscape(name)+"="+url.QueryEscape(grafana.SelectionText(item)))
	}

	return strings.Join(parts, "&")
}

func concreteVariableValue(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || value == allOptionValue || value == allVariableLabel ||
		value == ".*" || strings.Contains(value, ",") {
		return ""
	}

	return grafana.SelectionText(value)
}
