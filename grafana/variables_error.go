package grafana

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// VariablesError holds the variables that could not be resolved, by name. The
// other results returned with it are valid: a failed variable keeps its
// selection and has no options.
type VariablesError map[string]error

func (e VariablesError) Error() string {
	messages := make([]string, 0, len(e))
	for _, name := range e.Names() {
		messages = append(messages, fmt.Sprintf("resolving variable %s: %v", name, e[name]))
	}

	return strings.Join(messages, "; ")
}

// Unwrap returns the error of each variable, in the order of [VariablesError.Names].
func (e VariablesError) Unwrap() []error {
	errs := make([]error, 0, len(e))
	for _, name := range e.Names() {
		errs = append(errs, e[name])
	}

	return errs
}

// Names returns the failed variables in alphabetical order.
func (e VariablesError) Names() []string {
	return slices.Sorted(maps.Keys(e))
}

// UsedBy returns the failed variables that a panel refers to.
func (e VariablesError) UsedBy(panel Panel) VariablesError {
	var text strings.Builder
	if panel.Datasource != nil {
		text.WriteString(panel.Datasource.UID + "\n")
	}
	for _, target := range panel.Targets {
		text.Write(target.Raw())
	}
	for _, transformation := range panel.Transformations {
		text.Write(transformation.Options)
	}
	text.Write(panel.Options)

	used := make(VariablesError)
	for name, err := range e {
		if panel.Repeat == name || textReferencesVariable(text.String(), map[string]bool{name: true}) {
			used[name] = err
		}
	}

	return used
}
