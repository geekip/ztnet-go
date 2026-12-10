// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"encoding/json"
	"math"
	"reflect"
)

// Keep the upstream zod number/array contracts: a malformed string must never
// become numeric zero or an empty list that clears live controller state.
func networkInteger(value any, minimum, maximum float64) (float64, bool) {
	switch value.(type) {
	case int, int32, int64, uint, uint32, uint64, float32, float64, json.Number:
	default:
		return 0, false
	}
	n := Num(value)
	return n, !math.IsNaN(n) && !math.IsInf(n, 0) && n >= minimum && n <= maximum && n == math.Trunc(n)
}

func networkArray(value any) ([]any, bool) {
	if value == nil {
		return nil, false
	}
	v := reflect.ValueOf(value)
	if v.Kind() != reflect.Slice && v.Kind() != reflect.Array {
		return nil, false
	}
	out := make([]any, v.Len())
	for i := range out {
		out[i] = v.Index(i).Interface()
	}
	return out, true
}
