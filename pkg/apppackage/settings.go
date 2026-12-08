package apppackage

import (
	"fmt"
	"math"
	"strconv"
)

// SettingValue is one setting an App receives: as an environment variable
// named Key, holding Value.
type SettingValue struct {
	Key   string
	Value string
	// Secret is true for settings of type secret, which the Hub keeps
	// encrypted and never shows back.
	Secret bool
}

// ResolveSettings checks what an Admin filled in at install against the
// settings the manifest declares, and returns what the App receives, in
// the order the manifest declares them. given holds values as decoded from
// JSON: strings, numbers and booleans.
//
// A setting left out, null or empty takes its default. One with neither a value
// nor a default is refused when required, and otherwise not passed to the
// App at all.
func ResolveSettings(declared []Setting, given map[string]any) ([]SettingValue, []Problem) {
	var out []SettingValue
	var problems []Problem
	add := func(key, format string, args ...any) {
		problems = append(problems, Problem{Field: "settings." + key, Message: fmt.Sprintf(format, args...)})
	}
	known := map[string]bool{}
	for _, s := range declared {
		known[s.Key] = true
		v, ok := given[s.Key]
		if !ok || v == nil || v == "" {
			v = s.Default
		}
		if v == nil || v == "" {
			if s.Required {
				add(s.Key, "%s is required", s.Label)
			}
			continue
		}
		text, ok := settingText(s.Type, v)
		if !ok {
			add(s.Key, "%s must be a %s", s.Label, typeNoun(s.Type))
			continue
		}
		out = append(out, SettingValue{Key: s.Key, Value: text, Secret: s.Type == "secret"})
	}
	for key := range given {
		if !known[key] {
			add(key, "the App has no setting %q", key)
		}
	}
	return out, problems
}

// settingText writes a value of a setting's type as its environment
// variable holds it.
func settingText(typ string, v any) (string, bool) {
	switch typ {
	case "string", "secret":
		s, ok := v.(string)
		return s, ok
	case "boolean":
		b, ok := v.(bool)
		return strconv.FormatBool(b), ok
	case "number":
		var f float64
		switch n := v.(type) {
		case int:
			f = float64(n)
		case float64:
			f = n
		default:
			return "", false
		}
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return "", false
		}
		return strconv.FormatFloat(f, 'f', -1, 64), true
	}
	return "", false
}

func typeNoun(typ string) string {
	switch typ {
	case "boolean":
		return "yes or no (true or false)"
	case "secret":
		return "string"
	}
	return typ
}
