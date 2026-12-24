package grafana

import "strings"

// A selection is one string per variable, with commas between several values.
// A comma inside a value is stored as the ASCII unit separator, so that it
// does not split the value. Text without one reads as it always did.
const commaInValue = "\x1f"

// JoinSelection returns the selection of the given values.
func JoinSelection(values []string) string {
	encoded := make([]string, 0, len(values))
	for _, value := range values {
		encoded = append(encoded, strings.ReplaceAll(value, ",", commaInValue))
	}

	return strings.Join(encoded, ",")
}

// SplitSelection returns the values of a selection, without surrounding spaces,
// because a list typed into a link may have them.
func SplitSelection(selection string) []string {
	values := splitVariableValues(selection)
	for index := range values {
		values[index] = SelectionText(values[index])
	}

	return values
}

// SelectionText returns a selection for display. It cannot be split again.
func SelectionText(selection string) string {
	return strings.ReplaceAll(selection, commaInValue, ",")
}

// SelectionFromQuery returns the selection of a var- URL parameter. Links that
// were not written by Grafana may hold several values in one parameter, so a
// single one is kept as it is until the options of the variable are known.
func SelectionFromQuery(values []string) string {
	if len(values) == 1 {
		return values[0]
	}

	return JoinSelection(values)
}

// selectedOptions returns the values of a selection if they all are options. A
// comma that is not known to separate values may also be part of one.
func selectedOptions(variable TemplateVariable, options []string, selection string) ([]string, bool) {
	known := make(map[string]bool, len(options))
	for _, option := range options {
		known[option] = true
	}
	if variable.Multi {
		if values, ok := knownValues(SplitSelection(selection), known); ok {
			return values, true
		}
	}
	if text := SelectionText(selection); known[text] {
		return []string{text}, true
	}

	return nil, false
}

func knownValues(selected []string, known map[string]bool) ([]string, bool) {
	values := make([]string, 0, len(selected))
	for _, value := range selected {
		if known[value] {
			values = append(values, value)
			continue
		}
		for _, part := range splitVariableValues(value) {
			if !known[part] {
				return nil, false
			}
			values = append(values, part)
		}
	}

	return values, len(values) > 0
}
