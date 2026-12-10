package ledgerdoc

import (
	"fmt"
	"slices"
)

// Require returns container[key] when it holds one of kinds, and fails naming
// where it is missing or ill-typed. A boolean is never an int.
func Require(container Obj, key string, kinds []string, where string, optional bool) (any, error) {
	value, present := container[key]
	if !present {
		if optional {
			return nil, nil
		}
		return nil, fmt.Errorf("%s has no %s", where, Quote(key))
	}
	if !slices.Contains(kinds, KindOf(value)) {
		return nil, fmt.Errorf("%s %s is %s", where, Quote(key), KindOf(value))
	}
	return value, nil
}

// RequireStrings fails unless container[key] is a list of strings.
func RequireStrings(container Obj, key, where string) error {
	items, err := Require(container, key, []string{KindList}, where, false)
	if err != nil {
		return err
	}
	for _, item := range AsList(items) {
		if _, ok := item.(string); !ok {
			return fmt.Errorf("%s %s holds something that is not a string", where, Quote(key))
		}
	}
	return nil
}
