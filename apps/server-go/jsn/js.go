package jsn

import (
	"math"
	"strconv"
	"strings"
	"unicode"
)

func Nullish(v any) bool { return v == nil || v == Undefined }

func Finite(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }

// OrZero is f || 0.
func OrZero(f float64) float64 { return OrElse(f, 0) }

// OrElse is f || def.
func OrElse(f, def float64) float64 {
	if math.IsNaN(f) || f == 0 {
		return def
	}
	return f
}

// String is String(v).
func String(v any) string {
	switch v := v.(type) {
	case nil:
		return "null"
	case undefined:
		return "undefined"
	case bool:
		return strconv.FormatBool(v)
	case Number:
		return FormatNumber(v.Float())
	case string:
		return v
	case *Array:
		parts := make([]string, len(v.Items))
		for i, item := range v.Items {
			if !Nullish(item) {
				parts[i] = String(item)
			}
		}
		return strings.Join(parts, ",")
	}
	return "[object Object]"
}

// FormatNumber is String(f).
func FormatNumber(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	case f == 0:
		return "0" // also -0
	}
	if abs := math.Abs(f); abs >= 1e-6 && abs < 1e21 {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	s := strconv.FormatFloat(f, 'e', -1, 64)
	mantissa, exp, _ := strings.Cut(s, "e")
	return mantissa + "e" + exp[:1] + strings.TrimLeft(exp[1:], "0") // JS does not pad the exponent
}

// ToNumber is Number(v).
func ToNumber(v any) float64 {
	switch v := v.(type) {
	case nil:
		return 0
	case bool:
		if v {
			return 1
		}
		return 0
	case Number:
		return v.Float()
	case string:
		return ParseNumber(v)
	case *Array:
		switch len(v.Items) {
		case 0:
			return 0
		case 1:
			return ToNumber(v.Items[0])
		}
	}
	return math.NaN()
}

// ParseNumber is Number(s) for a string.
func ParseNumber(s string) float64 {
	s = Trim(s)
	switch s {
	case "":
		return 0
	case "Infinity", "+Infinity":
		return math.Inf(1)
	case "-Infinity":
		return math.Inf(-1)
	}
	if len(s) > 2 && s[0] == '0' && (s[1] == 'x' || s[1] == 'X') {
		n, err := strconv.ParseUint(s[2:], 16, 64)
		if err != nil {
			return math.NaN()
		}
		return float64(n)
	}
	// ParseFloat also takes "inf", "nan", hex floats and underscores; JS does not.
	if strings.Trim(s, "0123456789+-.eE") != "" || strings.ContainsFunc(s, func(r rune) bool { return r > 'e' || r == '_' }) {
		return math.NaN()
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil && !math.IsInf(f, 0) {
		return math.NaN()
	}
	return f
}

// Trim is String.prototype.trim.
func Trim(s string) string { return strings.TrimFunc(s, IsSpace) }

func IsSpace(r rune) bool { return r == '\uFEFF' || (r != '\u0085' && unicode.IsSpace(r)) }
