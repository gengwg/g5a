package grafana

import (
	"cmp"
	"maps"
	"slices"
	"strings"
)

// tableFormatFrames lays out table-format series as Grafana's Prometheus
// datasource does, before any transformation runs: one frame per query with
// Time, a column per label, and Value. The value column is named "Value #A"
// when several queries to one datasource return tables. targets maps the refID
// of each table-format query to its datasource UID.
func tableFormatFrames(result *QueryResult, targets map[string]string) {
	queries := make(map[string]int)
	for refID, datasourceUID := range targets {
		if len(result.Results[refID].Frames) > 0 {
			queries[datasourceUID]++
		}
	}
	for refID, datasourceUID := range targets {
		data := result.Results[refID]
		if !isSeriesPerFrame(data.Frames) {
			continue
		}
		valueName := "Value"
		if queries[datasourceUID] > 1 {
			valueName += " #" + refID
		}
		data.Frames = []DataFrame{seriesTable(refID, data.Frames, valueName)}
		result.Results[refID] = data
	}
}

// isSeriesPerFrame reports whether each frame is one time series, which is how
// Prometheus answers. Datasources that return real tables, such as SQL, also
// use the table format and must be left alone.
func isSeriesPerFrame(frames []DataFrame) bool {
	series := false
	for _, frame := range frames {
		fields := frame.Schema.Fields
		if len(fields) == 0 {
			continue
		}
		if len(fields) != 2 || fields[0].Type != fieldTypeTime || fields[1].Type != fieldTypeNumber {
			return false
		}
		series = series || len(fields[1].Labels) > 0 || strings.HasSuffix(frame.Schema.Meta.Type, "-multi")
	}

	return series
}

type seriesSample struct {
	time   any
	value  any
	labels map[string]string
}

func seriesTable(refID string, frames []DataFrame, valueName string) DataFrame {
	samples, labelNames := collectSeriesSamples(frames)
	names := slices.Concat([]string{"Time"}, labelNames, []string{valueName})
	last := len(names) - 1
	fields := make([]DataFrameField, len(names))
	columns := make([][]any, len(names))
	for index, name := range names {
		fields[index] = DataFrameField{Name: name, Type: fieldTypeString, Labels: nil, Config: nil}
		columns[index] = make([]any, len(samples))
	}
	fields[0].Type = fieldTypeTime
	fields[last].Type = fieldTypeNumber
	for row, sample := range samples {
		columns[0][row] = sample.time
		for index, name := range labelNames {
			columns[index+1][row] = sample.labels[name]
		}
		columns[last][row] = sample.value
	}

	return DataFrame{
		Schema: DataFrameSchema{RefID: refID, Meta: DataFrameMeta{Type: "", TypeVersion: nil}, Fields: fields},
		Data:   DataFrameData{Values: rawColumns(columns)},
	}
}

// collectSeriesSamples returns the samples of all series in time order, and
// their label names in the order Grafana adds them as columns.
func collectSeriesSamples(frames []DataFrame) ([]seriesSample, []string) {
	samples := make([]seriesSample, 0, len(frames))
	labelNames := make([]string, 0)
	for _, frame := range frames {
		columns := parseAllColumns(&frame)
		if len(frame.Schema.Fields) == 0 || len(columns) < 2 {
			continue
		}
		labels := frame.Schema.Fields[1].Labels
		for _, name := range slices.Sorted(maps.Keys(labels)) {
			if !slices.Contains(labelNames, name) {
				labelNames = append(labelNames, name)
			}
		}
		for row := range min(len(columns[0]), len(columns[1])) {
			samples = append(samples, seriesSample{
				time: columns[0][row], value: columns[1][row], labels: labels,
			})
		}
	}
	slices.SortStableFunc(samples, func(left, right seriesSample) int {
		leftTime, _ := left.time.(float64)
		rightTime, _ := right.time.(float64)

		return cmp.Compare(leftTime, rightTime)
	})

	return samples, labelNames
}
