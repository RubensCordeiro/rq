package results

import (
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"time"
)

const maxIDLength = 64

func asInt(v any) (int64, bool) {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int(), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		u := rv.Uint()
		return int64(u), u <= math.MaxInt64
	case reflect.Float32, reflect.Float64:
		f := rv.Float()
		if f == math.Trunc(f) && math.Abs(f) < 1<<53 {
			return int64(f), true
		}
	}
	return 0, false
}

func asFloat(v any) (float64, bool) {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Float32, reflect.Float64:
		f := rv.Float()
		return f, !math.IsNaN(f) && !math.IsInf(f, 0)
	}
	if n, ok := asInt(v); ok {
		return float64(n), true
	}
	return 0, false
}

func withinDecimals(f float64, places int) bool {
	scale := math.Pow10(places)
	return math.Abs(f*scale-math.Round(f*scale)) < 1e-6
}

func groupThousands(digits string) string {
	neg := strings.HasPrefix(digits, "-")
	digits = strings.TrimPrefix(digits, "-")
	var b strings.Builder
	for i, r := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

func formatFloat(f float64) string {
	s := strconv.FormatFloat(f, 'f', -1, 64)
	whole, frac, has := strings.Cut(s, ".")
	if has {
		return groupThousands(whole) + "." + frac
	}
	return groupThousands(whole)
}

func formatBytes(n int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB"}
	f := float64(n)
	i := 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	if i == 0 {
		return groupThousands(strconv.FormatInt(n, 10)) + " B"
	}
	return formatFloat(math.Round(f*10)/10) + " " + units[i]
}

type kindSpec struct {
	check  func(v any) error
	format func(v any) string
}

func formatInt(v any) string {
	n, _ := asInt(v)
	return groupThousands(strconv.FormatInt(n, 10))
}

var kindTable = map[string]kindSpec{
	"int": {
		check: func(v any) error {
			if _, ok := asInt(v); !ok {
				return fmt.Errorf("want an integer, got %v", v)
			}
			return nil
		},
		format: formatInt,
	},
	"num": {
		check: func(v any) error {
			f, ok := asFloat(v)
			if !ok || !withinDecimals(f, 2) {
				return fmt.Errorf("want a number with at most 2 decimals, got %v", v)
			}
			return nil
		},
		format: func(v any) string {
			f, _ := asFloat(v)
			return formatFloat(f)
		},
	},
	"ms": {
		check: func(v any) error {
			if _, ok := v.(time.Duration); ok {
				return nil
			}
			if _, ok := asInt(v); !ok {
				return fmt.Errorf("want integer milliseconds, got %v", v)
			}
			return nil
		},
		format: func(v any) string {
			if d, ok := v.(time.Duration); ok {
				return groupThousands(strconv.FormatInt(d.Milliseconds(), 10)) + " ms"
			}
			return formatInt(v) + " ms"
		},
	},
	"bytes": {
		check: func(v any) error {
			if n, ok := asInt(v); !ok || n < 0 {
				return fmt.Errorf("want a non-negative integer, got %v", v)
			}
			return nil
		},
		format: func(v any) string {
			n, _ := asInt(v)
			return formatBytes(n)
		},
	},
	"pct": {
		check: func(v any) error {
			f, ok := asFloat(v)
			if !ok || f < 0 || f > 100 || !withinDecimals(f, 1) {
				return fmt.Errorf("want a number from 0 to 100 with at most 1 decimal, got %v", v)
			}
			return nil
		},
		format: func(v any) string {
			f, _ := asFloat(v)
			return formatFloat(f) + "%"
		},
	},
	"id": {
		check: func(v any) error {
			s, ok := v.(string)
			if !ok {
				return fmt.Errorf("want a string, got %v", v)
			}
			if len(s) > maxIDLength {
				return fmt.Errorf("id is %d characters, the limit is %d", len(s), maxIDLength)
			}
			return nil
		},
		format: func(v any) string { return v.(string) },
	},
}

func validKind(k string) bool {
	_, ok := kindTable[k]
	return ok
}

func checkValue(kind string, v any) error {
	k, ok := kindTable[kind]
	if !ok {
		return fmt.Errorf("unknown kind %q", kind)
	}
	return k.check(v)
}

func formatValue(kind string, v any) string {
	return kindTable[kind].format(v)
}
