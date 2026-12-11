package stack

import (
	"fmt"
	"slices"
	"strings"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
)

// stackKeys are the top-level keys a Stack declares.
var stackKeys = func() map[string]bool {
	keys := map[string]bool{"description": true, "root": true, "extends": true}
	for _, c := range definitions.AllCategories {
		keys[c.CategoryDir()] = true
	}
	return keys
}()

// HasStackShape reports whether doc, a decoded YAML document, has the shape
// of a Stack, and when it does not, why. A stacks directory is shared with
// unrelated YAML such as infrastructure and Helm templates, so a key a Stack
// also declares is not enough: a Kubernetes Role carries `rules`.
//
// A document that is not a map is never a Stack. A map is one when it has a
// top-level `extends`, or when every top-level key is a Stack key and one of
// them is a category; `root` and `description` never qualify a map on their
// own. A map with a `root` and a key that misses a category by case or one
// trailing `s` is one too, so a strict parse fails naming the key; without
// that, a stack with a mistyped category is silently passed over.
func HasStackShape(doc any) (bool, string) {
	var keys []string
	switch m := doc.(type) {
	case map[string]any:
		for k := range m {
			keys = append(keys, k)
		}
	case map[any]any:
		for k := range m {
			keys = append(keys, fmt.Sprint(k))
		}
	default:
		return false, "not a map"
	}
	slices.Sort(keys)
	var outside []string
	category, root, nearMiss := false, false, false
	for _, k := range keys {
		switch {
		case k == "extends":
			return true, ""
		case !stackKeys[k]:
			outside = append(outside, k)
			nearMiss = nearMiss || missesACategory(k)
		case k == "root":
			root = true
		case k != "description":
			category = true
		}
	}
	if root && nearMiss {
		return true, ""
	}
	if len(outside) > 0 {
		return false, "has keys outside a Stack: " + strings.Join(outside, ", ")
	}
	if !category {
		return false, "no category or extends key"
	}
	return true, ""
}

// missesACategory reports whether k is a category's directory name with a
// trailing `s` added or removed, or as it is, compared case-insensitively.
func missesACategory(k string) bool {
	k = strings.ToLower(k)
	for _, c := range definitions.AllCategories {
		dir := strings.ToLower(c.CategoryDir())
		if k == dir || k == dir+"s" || k+"s" == dir {
			return true
		}
	}
	return false
}
