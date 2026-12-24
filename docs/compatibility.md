# Grafana compatibility

`g5a` aims for operational fidelity: values, mapped states, colors, table rows, and layout should remain meaningful in a terminal. It does not attempt pixel-perfect browser rendering or complete Grafana plugin compatibility.

Unsupported transformations and panel types are shown explicitly rather than silently presented as healthy data.

## Dashboard model and APIs

- Classic dashboard JSON from `GET /api/dashboards/uid/:uid`.
- Dashboard resources from `/apis/dashboard.grafana.app/{v2,v2beta1,v1beta1,v1}/namespaces/:namespace/dashboards/:uid`, with GridLayout, RowsLayout, AutoGrid, and Tabs converted into the existing dashboard model. Namespace selection uses `default` for org 1, `org-<id>` for other OSS orgs, and the namespace returned by `/api/frontend/settings` for Grafana Cloud. Tabs are stacked with text headings and can repeat with their panels. AutoGrid honors width modes and converts custom pixel sizes to a deterministic 24-column grid using a 1360px reference viewport. Both stable-v2 and v2beta1 transformation IDs are preserved. Library panels are expanded through `GET /api/library-elements/:uid`; unsupported variable kinds return explicit errors.
- Dashboard search through `GET /api/search`.
- Panel and variable queries through Grafana's backend APIs, primarily `POST /api/ds/query`.
- Current alert rules through `/api/prometheus/:uid/api/v1/rules`, with legacy `/api/alerts` fallback.
- Grafana versions that retain these legacy read APIs. Grafana 13 deprecates some `/api` routes but keeps them operational.

## Datasources

Prometheus is covered by unit and real Grafana integration tests. Other backend datasources are forwarded with their raw datasource-specific target fields preserved, but do not yet have dedicated integration coverage.

A panel that references a missing datasource shows Grafana's error; it never queries another one. Only references that name no datasource, such as `default` with a type or the `${DS_PROMETHEUS}` placeholder of an exported dashboard, use the default datasource of their type, or else the first one.

Legacy timeseries targets without explicit `instant` or `range` fields default to range queries. Explicit `instant`, `range`, `format`, `intervalMs`, and `maxDataPoints` values are preserved. Calculated intervals honor target min steps, and `$__rate_interval` uses the target min step when set, otherwise the datasource scrape interval. Relative Grafana time expressions and `/s` through `/y` rounding are supported; unsupported expressions produce a visible error instead of silently using the current time.

## Variables

| Feature | Status |
|---------|--------|
| Datasource variables | Supported, including type/regex filtering and a saved `default` selection |
| Custom and constant variables | Supported |
| Prometheus `label_values` | Supported |
| `query_result` and raw instant queries | Supported |
| Datasource-native `queryType` variables (for example Incident `labels`/`severities`) | Supported |
| Dependent variables | Resolved before the variables that use them, whatever their order in the dashboard; selection edits refresh direct and transitive query/datasource dependencies |
| Regex extraction | Supported, including escaped interpolation, datasource-variable filters, filtering without a capture group, and the first capture group |
| Multi-value and All | Supported, including repeat expansion |
| Raw, pipe, regex, glob, text, CSV, JSON, query-param formatting | Supported |
| Saved multi-value selections | Supported, including values that contain a comma |
| Dashboard schema v2 | GridLayout and RowsLayout supported; datasource, query, custom, constant, textbox, interval, and switch variables |
| Interval Auto | Supported with `auto_min` and `auto_count`, including dependent variables and legacy Auto selections |

Without an explicit format, Prometheus and Loki expressions and variable queries receive multi-value selections as an alternation escaped for a quoted string, panel titles show `a + b` or `All`, text panels show `a, b`, and legends and transformation options use Grafana's glob form (`a` or `{a,b}`). Other datasources' query fields receive a plain regex alternation; their own quoting rules are not implemented.

Query and datasource regexes interpolate with Grafana's regex formatter: single values are escaped, multi-value selections become escaped alternations, and explicit formats such as `:raw` are preserved. Patterns without a capture group keep the whole value; a first capture group extracts that group. Regex-only dependencies refresh on selection edits.

## Repeated panels and layout

- Classic `gridPos` layout on a 24-column grid.
- Horizontal and vertical panel repeats with scoped variable values.
- Row repeats with scoped variable values, including repeated panels within repeated rows.
- `repeatDirection` and `maxPerRow` for panel repeats.
- Schema v2 GridLayout, RowsLayout, AutoGrid, stacked/repeated Tabs, and library panels are supported.
- Nested RowsLayout levels are supported with independent variable scopes and following-panel offsets. Reusing the same variable keeps the inner value equal to the outer value.
- Narrow terminals reduce repeated-panel columns and scroll vertically.

## Panel types

First-class support for the current dashboard viewer:

| Panel | Behavior |
|-------|----------|
| `stat` | Reductions, mappings, thresholds, units, labels, foreground/background colors |
| `table` | Typed cells, time-aligned multi-series columns, sorting, mappings, thresholds, units, per-column overrides, truncation, sum/count footers and row counts |
| `timeseries` / legacy `graph` | Braille lines, duplicate-name handling, units, Last/Max and other basic legend calculations |
| `alertlist` | Unified and legacy read APIs, Grafana and supported datasource-managed rules, list/stat views, custom label grouping, filters, sorting, max items, and instance labels |
| `geomap` | Latitude/longitude and geohash points on an ASCII coordinate grid, aliases, names/labels, values, threshold colors, and exact point rows |

In a `table` panel, Prometheus queries with the Table format become rows before transformations run, as in Grafana: `Time`, one column per label, and `Value`, or `Value #A` when several queries return tables. Other panel types keep labels on each series. A panel narrower than its columns cuts off the last ones, so exclude unneeded labels with `organize`.

Existing best-effort renderers also cover `gauge`, `bargauge`, `barchart`, `heatmap`, `histogram`, `piechart`, `state-timeline`, `status-history`, `candlestick`, `trend`, and `logs`. Their Grafana option coverage is more limited.

Text panels remain visible in navigation. Alert-list acknowledgement and other alerting writes are intentionally unsupported.

## Transformations

- `joinByField` with `outer`, `inner`, and `outerTabular` joins across frames and refIDs, including joins on Prometheus labels. Tabular modes preserve duplicate-key cartesian matches; `outerTabular` retains unmatched rows and null keys.
- `organize` preserves label fields in their original relative order before numeric values. Other transformations expand labels only when needed by `joinByField`, `groupingToMatrix`, or exact-name/literal-alternative field filters; unrelated labels remain attached to their fields instead of becoming sparse table columns.
- `groupingToMatrix` with `rowField`, `columnField`, `valueField`, and all `emptyValue` settings (`null`, `true`, `false`, `zero`, and `empty`; the default is an empty string).
- `groupBy` with ordered group fields, count/distinct/change and first/last reducers, and numeric aggregations. Unsupported reducers produce a visible warning.
- `formatTime` for time fields with Moment-style date/time tokens, weekday names, escaped literal text, and explicit or dashboard time zones. Unsupported tokens produce a visible warning.
- `sortBy` with ordered field rules and numeric-aware stable sorting.
- `merge` with field-name alignment and null padding for missing fields.
- `filterFieldsByName`.
- `organize`, including exclusions, renaming, and `indexByName` ordering.
- `filterByValue` with numeric comparisons, equality, null checks, regular expressions, case-insensitive substring filters, and inclusive/exclusive numeric or time ranges. Transformation options interpolate dashboard and built-in time variables. Unsupported condition IDs produce a visible warning.
- `convertFieldType` for string-to-number conversion.
- `calculateField` with binary arithmetic (including all-number-fields), unary operations, row reduction, cumulative sum/mean, trailing/centered moving windows, and row indices, including legacy/current operands, constants, aliases, field replacement, and time-aligned cross-query operands.
- `reduce` with common reducers; series-to-rows emits one column per selected reducer.

Unknown transformation IDs produce a visible warning in the affected panel. Other transformation types are not yet implemented.

## Field presentation

- DataFrame `field.Config`, panel defaults, and ordered `byName` / `byRegexp` overrides.
- Display names, compact datasource `displayNameFromDS` names (metric prefix or first label value), width-aware URL legends, and `${__field.labels.name}` interpolation.
- Units, including Grafana's currency, SI-prefixed, binary-prefixed, count, and fixed-symbol catalog units, locale-formatted numbers, literal, prefix, suffix, and scaled count custom units, decimals, no-value text, min/max, and absolute/percentage thresholds.
- DataFrame time fields rendered as local timestamps.
- Value, range, regex, null, and NaN mappings.
- Mapping colors, threshold colors, and color-background cells.
- Table alignment and width hints.
- Internal `/d/` and `/d-solo/` links from field defaults and matching field overrides, including unambiguous `${__field.labels.name}` values, `$name` / `${name}` dashboard variables, and explicitly requested current time ranges. Destination panel IDs are supported. Table-row `${__data.fields.*}` and per-point series links are not yet covered.
- Time-series graphs can reuse an existing field-label link from their dashboard when every placeholder has a single concrete dashboard variable, including links nested in collapsed rows. No destination is inferred when the link is absent or a value is ambiguous. `${__url_time_range}` is supported; `${__from}` and `${__to}` are not yet supported.
- Mouse panel selection, zoom, and wheel scrolling in terminals with SGR mouse reporting. The zoomed view can open its constructed same-origin source-panel URL through the OS browser launcher. Arbitrary external links and Grafana actions are not executed.

Grafana's complete field-override matcher set, color schemes, and every visualization-specific option are not yet covered.

## Refresh and failures

- Dashboard refresh interval, or 30 seconds when unspecified; string durations, including Grafana's `d` and `w` units, and `refresh: false` are accepted.
- Explicit CLI interval overrides and `--refresh=0` to disable polling.
- Zoomed panels use the dashboard interval; hidden dashboard grids do not issue queries.
- Bounded panel-query concurrency: four at a time, not counting queries that have run for more than five seconds. An automatic refresh skips panels whose query is still running; a manual refresh and variable or time changes cancel and restart them.
- Stale responses cannot overwrite newer variable/time selections.
- One failed panel does not clear other panels.
- A query variable that cannot be resolved keeps its saved selection. Panels that use it show the reason, the breadcrumb names the variable, and `r` tries it again. Other panels are not affected.
- Unsupported features are shown as warnings or placeholders, never silently treated as healthy values.
