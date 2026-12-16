package goals

import (
	"strconv"
)

// intParam normalizes a goal param value (int from in-memory calls, float64
// after a JSONB roundtrip) to int; 0 when absent or non-numeric.
func intParam(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	}
	return 0
}

// floatParam normalizes a goal param value to float64; 0 when absent.
func floatParam(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	}
	return 0
}

func itoa(n int) string { return strconv.Itoa(n) }

func ftoa(f float64) string {
	if f == float64(int64(f)) {
		return strconv.Itoa(int(f))
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}
