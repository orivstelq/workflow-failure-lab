package lab

import "encoding/json"

// Count canonical JSON against the target budget before marshaling a resolved
// tree. Many template references can point at the same large input object.
func fitsPayload(v any, remaining *int) bool {
	charge := func(n int) bool { *remaining -= n; return *remaining >= 0 }
	switch x := v.(type) {
	case map[string]any:
		if !charge(2 + max(0, len(x)-1)) {
			return false
		}
		for key, val := range x {
			if !fitsPayload(key, remaining) || !charge(1) || !fitsPayload(val, remaining) {
				return false
			}
		}
		return true
	case []any:
		if !charge(2 + max(0, len(x)-1)) {
			return false
		}
		for _, item := range x {
			if !fitsPayload(item, remaining) {
				return false
			}
		}
		return true
	case string:
		// Encoded UTF-8 cannot be shorter than the input including quotation marks.
		if len(x)+2 > *remaining {
			return false
		}
	}
	b, e := json.Marshal(v)
	return e == nil && charge(len(b))
}
