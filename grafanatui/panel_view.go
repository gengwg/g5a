package grafanatui

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/gengwg/g5a/grafana"
)

// Messages for async dashboard and panel data loading.
const (
	panelTitleRows  = 1 // panel title
	panelActionRows = 2 // source URL and drill-down links
)

type (
	dashboardLoadedMsg struct {
		requestedBy

		dashboard *grafana.Dashboard
	}
	panelDataMsg struct {
		requestedBy

		result     *grafana.QueryResult
		generation int
	}
	panelErrorMsg struct {
		requestedBy

		err        error
		generation int
	}
	browserErrorMsg struct{ err error }
	panelRefreshMsg struct{ view *panelView }
)

// panelView shows one panel at a time with navigation.
type panelView struct {
	client                    *grafana.Client
	uid                       string
	dashboard                 *grafana.Dashboard
	panels                    []grafana.Panel
	index                     int
	data                      *grafana.QueryResult
	loading                   bool
	width                     int
	height                    int
	timeRange                 grafana.TimeRange
	err                       error
	hiddenSeries              map[string]bool
	variableValues            map[string]string
	variableOptions           map[string][]string
	variableErrors            grafana.VariablesError
	initialPanelID            int // if >0, jump to this panel after loading
	initialVariables          map[string]string
	preserveTimeRange         bool
	generation                int
	variableGeneration        int
	variablesReady            bool
	variableResolutionPending bool
	cancel                    context.CancelFunc
	refresh                   time.Duration // set only when no open dashboard refreshes the panel
	openURL                   func(string) error
	linkAreas                 []panelLinkArea
}

// newPanelView creates a panel view that will load the given
// dashboard by UID.
func newPanelView(client *grafana.Client, uid string) *panelView {
	return &panelView{ //nolint:exhaustruct // optional navigation and refresh state starts zero-valued
		client:          client,
		uid:             uid,
		dashboard:       nil,
		panels:          nil,
		index:           0,
		data:            nil,
		loading:         true,
		width:           0,
		height:          0,
		timeRange:       grafana.TimeRange{From: defaultTimeFrom, To: timeNow, Timezone: "", WeekStart: "", NowDelay: ""},
		err:             nil,
		hiddenSeries:    nil,
		variableValues:  nil,
		variableOptions: nil,
		initialPanelID:  0,
		openURL:         openInBrowser,
	}
}

// Init starts loading the dashboard.
func (p *panelView) Init() tea.Cmd {
	return p.fetchDashboard()
}

// Update handles messages for the panel view.
//
//nolint:cyclop // panel message routing is centralized here
func (p *panelView) Update(msg tea.Msg) (view, tea.Cmd) {
	switch msg := msg.(type) {
	case dashboardLoadedMsg:
		return p.handleDashboardLoaded(msg)
	case variablesResolvedMsg:
		return p.handleVariablesResolved(msg)
	case variablesResolveErrorMsg:
		return p.handleVariablesResolveError(msg)
	case panelDataMsg, panelErrorMsg:
		return p.handlePanelResult(msg)
	case setVariablesMsg:
		return p.handleSetVariables(msg)
	case setTimeRangeMsg:
		return p.handleSetTimeRange(msg)
	case popAndFilterMsg:
		return p.handlePopAndFilter(msg)
	case jumpToPanelMsg:
		return p.jumpToPanel(msg.index)
	case tea.KeyMsg:
		return p.handleKeyMsgGuarded(msg)
	case tea.MouseMsg:
		return p.handleMouseMsg(msg)
	case browserErrorMsg:
		p.err = msg.err
		return p, nil
	default:
		return p, nil
	}
}

func (p *panelView) handlePanelResult(msg tea.Msg) (view, tea.Cmd) {
	switch msg := msg.(type) {
	case panelDataMsg:
		if msg.generation != p.generation {
			return p, nil
		}
		p.data = msg.result
		p.err = nil
	case panelErrorMsg:
		if msg.generation != p.generation {
			return p, nil
		}
		if !isContextCancellation(msg.err) {
			p.err = msg.err
		}
	}

	p.loading = false

	return p, nil
}

func (p *panelView) handleSetVariables(msg setVariablesMsg) (view, tea.Cmd) {
	changedVariables := changedVariableNames(p.variableValues, msg.values)
	p.variableValues = msg.values
	p.loading = true
	p.data = nil
	p.err = nil
	p.invalidatePanelQuery()

	return p, p.resolveVariablesWithChanges(changedVariables)
}

func (p *panelView) handleSetTimeRange(msg setTimeRangeMsg) (view, tea.Cmd) {
	p.timeRange = preserveTimeRangeSettings(p.timeRange, msg.timeRange)
	p.loading = true
	p.data = nil
	p.err = nil
	p.invalidatePanelQuery()

	return p, p.resolveVariables()
}

// handleDashboardLoaded processes a loaded dashboard.
func (p *panelView) handleDashboardLoaded(msg dashboardLoadedMsg) (view, tea.Cmd) {
	p.dashboard = msg.dashboard
	if !p.preserveTimeRange && p.dashboard.Time.From != "" && p.dashboard.Time.To != "" {
		p.timeRange = grafana.TimeRange{
			From: p.dashboard.Time.From, To: p.dashboard.Time.To,
			Timezone: "", WeekStart: "", NowDelay: "",
		}
	}
	p.timeRange.Timezone = p.dashboard.Timezone
	p.timeRange.WeekStart = p.dashboard.WeekStart
	p.timeRange.NowDelay = p.dashboard.NowDelay
	for index := range msg.dashboard.Panels {
		msg.dashboard.Panels[index].Timezone = p.dashboard.Timezone
	}
	p.panels = grafana.FlattenPanels(msg.dashboard.Panels)

	if len(p.panels) == 0 {
		p.loading = false

		return p, nil
	}

	// Jump to the requested panel if an initial panel ID was set.
	if p.initialPanelID > 0 {
		for i, panel := range p.panels {
			if panel.ID == p.initialPanelID {
				p.index = i
				break
			}
		}

		p.initialPanelID = 0
	}

	// Resolve template variable options before fetching panel data.
	return p, p.resolveVariables()
}

// handleVariablesResolved stores resolved variable options and
// defaults, then fetches panel data.
func (p *panelView) handleVariablesResolved(
	msg variablesResolvedMsg,
) (view, tea.Cmd) {
	if msg.generation != p.variableGeneration {
		return p, nil
	}
	restoreOptions(msg.options, p.variableOptions, msg.failed)
	p.variableOptions = msg.options
	p.variableErrors = msg.failed
	p.variableValues = msg.defaults
	p.variablesReady = true
	p.variableResolutionPending = false
	p.err = nil
	p.initialVariables = nil

	return p, p.fetchPanelData()
}

func (p *panelView) handleVariablesResolveError(
	msg variablesResolveErrorMsg,
) (view, tea.Cmd) {
	if msg.generation != p.variableGeneration {
		return p, nil
	}
	p.err = msg.err
	p.variablesReady = false
	p.variableResolutionPending = false
	p.loading = false

	return p, nil
}

// resolveVariables returns a command to resolve template variable
// options via the Prometheus API.
func (p *panelView) resolveVariables() tea.Cmd {
	return p.resolveVariablesWithChanges(nil)
}

func (p *panelView) resolveVariablesWithChanges(changedVariables map[string]bool) tea.Cmd {
	p.variablesReady = false
	p.variableResolutionPending = true
	p.variableGeneration++
	generation := p.variableGeneration
	client := p.client
	variables := withResolvedVariableOptions(p.dashboard.Templating.List, p.variableOptions)
	timeRange := p.timeRange
	selections := p.variableValues
	if selections == nil {
		selections = p.initialVariables
	}
	selections = cloneVariableValues(selections)
	previousOptions := optionsToKeep(p.variableOptions, p.variableErrors)

	return func() tea.Msg {
		options, defaults, err := client.ResolveVariableOptionsWithChanges(
			contextBackground(),
			variables,
			timeRange,
			selections,
			generation == 1,
			previousOptions,
			changedVariables,
		)
		var failed grafana.VariablesError
		if err != nil && !errors.As(err, &failed) {
			return variablesResolveErrorMsg{requestedBy: requestedBy{p}, err: err, generation: generation}
		}

		return variablesResolvedMsg{
			requestedBy: requestedBy{p}, options: options, defaults: defaults, failed: failed, generation: generation,
		}
	}
}

func (p *panelView) handlePopAndFilter(msg popAndFilterMsg) (view, tea.Cmd) {
	p.hiddenSeries = msg.hidden

	return p, nil
}

// handleKeyMsgGuarded ignores key events while variables are being
// resolved or the dashboard is still loading. Escape is always
// allowed so the user can go back.
func (p *panelView) handleKeyMsgGuarded(msg tea.KeyMsg) (view, tea.Cmd) {
	if msg.String() == keyEsc {
		return p, func() tea.Msg { return popViewMsg{} }
	}

	if p.dashboard == nil {
		return p, nil
	}
	if !p.variablesReady {
		if msg.String() == "r" && !p.variableResolutionPending {
			p.err = nil
			p.loading = true

			return p, p.resolveVariables()
		}

		return p, nil
	}

	return p.handleKeyMsg(msg)
}

// handleKeyMsg processes key events for the panel view.
//
//nolint:cyclop // keyboard command routing is centralized here
func (p *panelView) handleKeyMsg(msg tea.KeyMsg) (view, tea.Cmd) {
	switch msg.String() {
	case "k", keyUp:
		return p.navigatePanel(-1)
	case "j", keyDown:
		return p.navigatePanel(1)
	case "g":
		return p.openPanelPicker()
	case "t":
		return p.openTimePicker()
	case "v":
		return p.openVariablePicker()
	case "f":
		return p.openSeriesFilter()
	case "r":
		return p, p.manualRefresh()
	case "o":
		return p.openSourcePanel()
	case "d":
		return p.openDrilldown(0)
	case keyEsc:
		return p, func() tea.Msg { return popViewMsg{} }
	default:
		return p, nil
	}
}

func (p *panelView) handleMouseMsg(msg tea.MouseMsg) (view, tea.Cmd) {
	if msg.Action != tea.MouseActionPress || msg.Button != tea.MouseButtonLeft {
		return p, nil
	}
	if !p.mouseReady() {
		return p, nil
	}
	y := msg.Y - chromeHeaderHeight - panelTitleRows
	if p.sourceURLContains(msg.X, y) {
		return p.openSourcePanel()
	}
	if index, ok := p.drilldownLinkAt(msg.X, y); ok {
		return p.openDrilldown(index)
	}

	return p, nil
}

func (p *panelView) mouseReady() bool {
	return p.dashboard != nil && p.variablesReady && len(p.panels) > 0
}

func (p *panelView) sourceURLContains(x, y int) bool {
	return y == 0 && pointInArea(x, 0, min(p.width, lipgloss.Width(p.sourcePanelURL())), 1)
}

func (p *panelView) drilldownLinkAt(x, y int) (int, bool) {
	if y != 1 {
		return 0, false
	}
	for _, area := range p.linkAreas {
		if x >= area.start && x < area.end {
			return area.index, true
		}
	}

	return 0, false
}

func (p *panelView) openSourcePanel() (view, tea.Cmd) {
	if len(p.panels) == 0 {
		return p, nil
	}
	// Only the internally constructed, configured-origin source URL reaches the browser.
	rawURL := p.sourcePanelURL()

	return p, func() tea.Msg {
		if err := p.openURL(rawURL); err != nil {
			return browserErrorMsg{err: fmt.Errorf("opening browser: %w", err)}
		}

		return nil
	}
}

func (p *panelView) openDrilldown(index int) (view, tea.Cmd) {
	links := panelLinks(p.panels[p.index], p.dashboard.Panels, p.data, p.variableValues, p.timeRange)
	if index < 0 || index >= len(links) {
		return p, nil
	}
	link := links[index]
	var target view
	if link.panelID > 0 {
		next := newPanelView(p.client, link.dashboardUID)
		next.initialPanelID = link.panelID
		next.initialVariables = cloneVariableValues(link.variables)
		next.preserveTimeRange = link.preserveTimeRange
		if link.preserveTimeRange {
			next.timeRange = link.timeRange
		}
		target = next
	} else {
		next := newDashboardView(p.client, link.dashboardUID)
		next.initialVariables = cloneVariableValues(link.variables)
		next.preserveTimeRange = link.preserveTimeRange
		if link.preserveTimeRange {
			next.timeRange = link.timeRange
		}
		target = next
	}

	return p, func() tea.Msg { return pushDrilldownViewMsg{from: p, v: target} }
}

// navigatePanel moves to the next or previous panel.
func (p *panelView) navigatePanel(delta int) (view, tea.Cmd) {
	if len(p.panels) == 0 {
		return p, nil
	}

	p.index = (p.index + delta + len(p.panels)) % len(p.panels)
	p.loading = true
	p.data = nil
	p.err = nil
	p.hiddenSeries = nil

	return p, p.fetchPanelData()
}

// jumpToPanel navigates to a specific panel index.
func (p *panelView) jumpToPanel(index int) (view, tea.Cmd) {
	if index < 0 || index >= len(p.panels) {
		return p, nil
	}

	p.index = index
	p.loading = true
	p.data = nil
	p.err = nil

	return p, p.fetchPanelData()
}

// openPanelPicker pushes the panel picker view.
func (p *panelView) openPanelPicker() (view, tea.Cmd) {
	if len(p.panels) == 0 {
		return p, nil
	}

	panels := make([]grafana.Panel, 0, len(p.panels))
	for _, panel := range p.panels {
		panels = append(panels, p.withVariables(panel))
	}
	picker := newPanelPickerView(panels, p.index)

	return p, func() tea.Msg {
		return pushViewMsg{from: p, v: picker}
	}
}

// openTimePicker pushes the time range picker view.
func (p *panelView) openTimePicker() (view, tea.Cmd) {
	picker := newTimeRangePickerView(p.timeRange)

	return p, func() tea.Msg {
		return pushViewMsg{from: p, v: picker}
	}
}

// openVariablePicker pushes the variable picker view.
func (p *panelView) openVariablePicker() (view, tea.Cmd) {
	if p.dashboard == nil {
		return p, nil
	}

	picker := newVariablePickerView(
		p.dashboard.Templating.List,
		p.variableOptions,
		p.variableValues,
	)

	return p, func() tea.Msg {
		return pushViewMsg{from: p, v: picker}
	}
}

// openSeriesFilter pushes the series filter view.
func (p *panelView) openSeriesFilter() (view, tea.Cmd) {
	if p.data == nil {
		return p, nil
	}

	filter := newSeriesFilterView(p.data, p.hiddenSeries)

	return p, func() tea.Msg {
		return pushViewMsg{from: p, v: filter}
	}
}

// fetchDashboard returns a command to load the dashboard.
func (p *panelView) fetchDashboard() tea.Cmd {
	client := p.client
	uid := p.uid

	return func() tea.Msg {
		dashboard, err := client.GetDashboard(
			contextBackground(), uid,
		)
		if err != nil {
			return panelErrorMsg{requestedBy: requestedBy{p}, err: err, generation: 0}
		}

		return dashboardLoadedMsg{requestedBy: requestedBy{p}, dashboard: dashboard}
	}
}

func (p *panelView) invalidatePanelQuery() {
	if p.cancel != nil {
		p.cancel()
	}
	p.generation++
}

// autoRefresh reloads the panel unless its previous query is still running.
func (p *panelView) autoRefresh() tea.Cmd {
	if len(p.panels) == 0 || p.variableResolutionPending {
		return nil
	}
	if !p.variablesReady {
		p.err = nil
		p.loading = true

		return p.resolveVariables()
	}
	if p.loading {
		return nil
	}

	return p.fetchPanelData()
}

func (p *panelView) scheduleRefresh() tea.Cmd {
	if p.refresh <= 0 {
		return nil
	}

	return tea.Tick(p.refresh, func(time.Time) tea.Msg { return panelRefreshMsg{view: p} })
}

// manualRefresh reloads the panel, and first retries failed variables.
func (p *panelView) manualRefresh() tea.Cmd {
	if len(p.variableErrors) == 0 {
		return p.fetchPanelData()
	}
	p.invalidatePanelQuery()
	p.loading = true

	return p.resolveVariables()
}

// fetchPanelData returns a command to load the current panel's data.
func (p *panelView) fetchPanelData() tea.Cmd {
	if len(p.panels) == 0 || !p.variablesReady {
		return nil
	}

	client := p.client
	panel := p.panels[p.index]
	allPanels := p.panels
	timeRange := p.timeRange
	variables := p.dashboard.Templating.List
	variableOverrides := p.variableValues
	variableOptions := p.variableOptions
	variableErrors := p.variableErrors
	width := p.width

	if width <= 0 {
		width = 80 //nolint:mnd // sensible default
	}

	p.invalidatePanelQuery()
	ctx, cancel := context.WithTimeout(context.Background(), panelQueryTimeout)
	p.cancel = cancel
	generation := p.generation
	p.loading = true

	return func() tea.Msg {
		result, err := queryPanelData(
			ctx, client, p.uid, panel, timeRange, width,
			variables, variableOverrides, variableOptions, allPanels, variableErrors,
		)
		if err != nil {
			return panelErrorMsg{requestedBy: requestedBy{p}, err: err, generation: generation}
		}

		return panelDataMsg{requestedBy: requestedBy{p}, result: result, generation: generation}
	}
}

// View renders the panel view.
func (p *panelView) View(width, height int) string {
	p.width = width
	p.height = height
	p.linkAreas = nil

	if p.dashboard == nil {
		if p.err != nil {
			return centerText("Error: "+p.err.Error(), width, height)
		}

		return centerText("Loading dashboard...", width, height)
	}

	if len(p.panels) == 0 {
		return centerText("No panels found", width, height)
	}

	titleBar := p.renderTitleBar(width)
	contentHeight := max(height-panelTitleRows-panelActionRows, 0)
	content := p.renderContent(width, contentHeight)

	sourceURL := truncateTableText(p.sourcePanelURL(), max(width, 1))
	sourceStyle := lipgloss.NewStyle().Underline(true).Foreground(lipgloss.Color("#00FFFF"))

	return titleBar + "\n" + sourceStyle.Render(sourceURL) + "\n" + p.renderDrilldownLinks(width) + "\n" + content
}

func (p *panelView) renderDrilldownLinks(width int) string {
	links := panelLinks(p.panels[p.index], p.dashboard.Panels, p.data, p.variableValues, p.timeRange)
	p.linkAreas = nil
	if len(links) == 0 {
		return ""
	}

	const prefix = "Links: "
	line := prefix
	style := lipgloss.NewStyle().Underline(true).Foreground(lipgloss.Color("#00FFFF"))
	for index, link := range links {
		label := "[" + link.title + "]"
		if lipgloss.Width(line)+lipgloss.Width(label) > width {
			break
		}
		start := lipgloss.Width(line)
		line += style.Render(label)
		p.linkAreas = append(p.linkAreas, panelLinkArea{start: start, end: start + lipgloss.Width(label), index: index})
		if index+1 < len(links) {
			line += " "
		}
	}

	return line
}

// renderTitleBar renders the panel title and index.
func (p *panelView) renderTitleBar(width int) string {
	panel := p.withVariables(p.panels[p.index])

	titleStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.AdaptiveColor{
			Light: colorLightText,
			Dark:  colorDarkText,
		})

	marker := " "
	if p.loading {
		marker = "* "
	}
	title := fmt.Sprintf(
		"%s%s  (%d/%d)",
		marker, panel.Title, p.index+1, len(p.panels),
	)
	title = truncateTableText(title, max(width, 1))

	return titleStyle.Render(
		lipgloss.NewStyle().Width(width).Render(title),
	)
}

func (p *panelView) sourcePanelURL() string {
	rawURL := fmt.Sprintf(
		"%s/d/%s?viewPanel=%d",
		strings.TrimRight(p.client.BaseURL(), "/"),
		url.PathEscape(p.uid),
		p.panels[p.index].ID,
	)
	rawURL += "&" + timeRangeQuery(p.timeRange)
	if variables := allVariablesQuery(p.variableValues); variables != "" {
		rawURL += "&" + variables
	}

	return rawURL
}

// withVariables returns a panel as it is shown, with the variables in its title
// and text resolved.
func (p *panelView) withVariables(panel grafana.Panel) grafana.Panel {
	variables := withResolvedVariableOptions(p.dashboard.Templating.List, p.variableOptions)

	return grafana.InterpolatePanel(panel, variables, p.variableValues)
}

// renderContent renders either loading state, error, or panel data.
func (p *panelView) renderContent(width, height int) string {
	if p.loading && p.data == nil {
		return centerText("Loading panel data...", width, height)
	}

	if p.err != nil {
		return centerText("Error: "+p.err.Error(), width, height)
	}

	if p.data == nil {
		return centerText("No data", width, height)
	}

	panel := p.withVariables(p.panels[p.index])
	if len(p.data.Warnings) == 0 {
		return renderPanel(p.data, panel, width, height, p.hiddenSeries)
	}

	warning := "! " + strings.Join(p.data.Warnings, "; ")
	warning = truncateTableText(warning, width)
	body := renderPanel(p.data, panel, width, max(height-1, 1), p.hiddenSeries)

	return warning + "\n" + body
}

// Title returns the view title for breadcrumbs.
func (p *panelView) Title() string {
	if p.dashboard == nil {
		return "Loading..."
	}

	if len(p.panels) == 0 {
		return p.dashboard.Title
	}

	return fmt.Sprintf(
		"%s > Panel %d/%d",
		p.dashboard.Title, p.index+1, len(p.panels),
	)
}

// IsFiltering always returns false; panelView has no filtering state.
func (p *panelView) IsFiltering() bool { return false }

// KeyBindings returns the key bindings for the help bar.
func (p *panelView) KeyBindings() []key.Binding {
	return []key.Binding{
		key.NewBinding(
			key.WithKeys("k", keyUp),
			key.WithHelp("j/k", "next/prev"),
		),
		key.NewBinding(
			key.WithKeys("g"),
			key.WithHelp("g", "jump"),
		),
		key.NewBinding(
			key.WithKeys("t"),
			key.WithHelp("t", "time"),
		),
		key.NewBinding(
			key.WithKeys("v"),
			key.WithHelp("v", "vars"),
		),
		key.NewBinding(
			key.WithKeys("f"),
			key.WithHelp("f", "filter"),
		),
		key.NewBinding(
			key.WithKeys("r"),
			key.WithHelp("r", "refresh"),
		),
		key.NewBinding(
			key.WithKeys("o"),
			key.WithHelp("o", "browser"),
		),
		key.NewBinding(
			key.WithKeys("d"),
			key.WithHelp("d", "drill down"),
		),
		key.NewBinding(
			key.WithKeys(keyEsc),
			key.WithHelp(keyEsc, "back"),
		),
	}
}

// centerText centers text within the given dimensions.
func centerText(text string, width, height int) string {
	return lipgloss.Place(
		width, height,
		lipgloss.Center, lipgloss.Center,
		text,
	)
}

// padContent pads the content to exactly width x height, inserting an
// ANSI reset (\x1b[0m) before padding on each line. This prevents
// background colors (e.g. from heatmap cells) from bleeding into the
// padding spaces or subsequent UI elements.
func padContent(content string, width, height int) string {
	lines := strings.Split(content, "\n")

	// Pad or truncate to the target height.
	for len(lines) < height {
		lines = append(lines, "")
	}

	lines = lines[:height]

	for i, line := range lines {
		// Use ANSI-aware width to compute how much padding is needed.
		lineWidth := lipgloss.Width(line)
		if lineWidth < width {
			// Reset ANSI state before adding padding spaces.
			lines[i] = line + "\x1b[0m" + strings.Repeat(" ", width-lineWidth)
		}
	}

	return strings.Join(lines, "\n")
}
