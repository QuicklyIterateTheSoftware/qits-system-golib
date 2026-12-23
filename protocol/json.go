package protocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The JSON layer, shaped like the one the Java peers used (Jackson, and Vert.x
// on top of it), which the wire's spelling was fixed by: objects keep their keys in order, a number is read as Java
// reads it (an integer as int, long or BigInteger by size, anything else as a
// double) and written as Java writes it.

// --- writing ---------------------------------------------------------------------------------

// object is a JSON object written in its keys' insertion order.
type object struct {
	keys []string
	vals []any
}

func newObject() *object { return &object{} }

// put appends key, or replaces its value in place as a LinkedHashMap does.
func (o *object) put(key string, value any) *object {
	for i, k := range o.keys {
		if k == key {
			o.vals[i] = value
			return o
		}
	}
	o.keys = append(o.keys, key)
	o.vals = append(o.vals, value)
	return o
}

// putPresent puts value unless it is a nil pointer.
func (o *object) putPresent(key string, value any) *object {
	if isNil(value) {
		return o
	}
	return o.put(key, value)
}

func isNil(v any) bool {
	switch p := v.(type) {
	case nil:
		return true
	case *string:
		return p == nil
	case *int:
		return p == nil
	case *int64:
		return p == nil
	case *float64:
		return p == nil
	case *bool:
		return p == nil
	case *object:
		return p == nil
	}
	return false
}

// javaDouble is a float64 written as Java's Double.toString writes it.
type javaDouble float64

func marshal(v any) []byte {
	var b bytes.Buffer
	write(&b, v)
	return b.Bytes()
}

func write(b *bytes.Buffer, v any) {
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case string:
		writeString(b, x)
	case *string:
		if x == nil {
			b.WriteString("null")
		} else {
			writeString(b, *x)
		}
	case bool:
		b.WriteString(strconv.FormatBool(x))
	case *bool:
		if x == nil {
			b.WriteString("null")
		} else {
			b.WriteString(strconv.FormatBool(*x))
		}
	case int:
		b.WriteString(strconv.Itoa(x))
	case *int:
		if x == nil {
			b.WriteString("null")
		} else {
			b.WriteString(strconv.Itoa(*x))
		}
	case int64:
		b.WriteString(strconv.FormatInt(x, 10))
	case *int64:
		if x == nil {
			b.WriteString("null")
		} else {
			b.WriteString(strconv.FormatInt(*x, 10))
		}
	case javaDouble:
		writeDouble(b, float64(x))
	case float64:
		writeDouble(b, x)
	case *float64:
		if x == nil {
			b.WriteString("null")
		} else {
			writeDouble(b, *x)
		}
	case json.Number:
		b.WriteString(javaNumberString(x))
	case *object:
		if x == nil {
			b.WriteString("null")
			return
		}
		b.WriteByte('{')
		for i, k := range x.keys {
			if i > 0 {
				b.WriteByte(',')
			}
			writeString(b, k)
			b.WriteByte(':')
			write(b, x.vals[i])
		}
		b.WriteByte('}')
	case map[string]string:
		if x == nil {
			b.WriteString("null")
			return
		}
		o := newObject()
		for _, k := range sortedKeys(x) {
			o.put(k, x[k])
		}
		write(b, o)
	case map[string]any:
		if x == nil {
			b.WriteString("null")
			return
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		o := newObject()
		for _, k := range keys {
			o.put(k, x[k])
		}
		write(b, o)
	case []string:
		if x == nil {
			b.WriteString("null")
			return
		}
		b.WriteByte('[')
		for i, s := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			writeString(b, s)
		}
		b.WriteByte(']')
	case []any:
		if x == nil {
			b.WriteString("null")
			return
		}
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			write(b, e)
		}
		b.WriteByte(']')
	default:
		refuse("not a wire value: %T", v)
	}
}

// writeString escapes as Jackson does: the quote, the backslash, the short
// escapes for \b \f \n \r \t, \u00XX (upper-case hex) for the other control
// characters, and nothing else — no HTML escaping, no escaping of U+2028.
// Invalid UTF-8 is written as U+FFFD.
func writeString(b *bytes.Buffer, s string) {
	const hex = "0123456789ABCDEF"
	b.WriteByte('"')
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\b':
			b.WriteString(`\b`)
		case r == '\f':
			b.WriteString(`\f`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x20:
			b.WriteString(`\u00`)
			b.WriteByte(hex[r>>4])
			b.WriteByte(hex[r&0xF])
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
}

// writeDouble writes d as Java's Double.toString does: NaN and the infinities
// as Jackson's default quoted strings, otherwise plain decimal with at least
// one fractional digit for 1e-3 <= |d| < 1e7 and computerized scientific
// notation (1.0E7, 1.5E-4) outside it, both with the shortest digits that
// read back as d.
func writeDouble(b *bytes.Buffer, d float64) {
	b.WriteString(javaDoubleString(d, true))
}

func javaDoubleString(d float64, quoteSpecial bool) string {
	switch {
	case math.IsNaN(d):
		return quoteIf("NaN", quoteSpecial)
	case math.IsInf(d, 1):
		return quoteIf("Infinity", quoteSpecial)
	case math.IsInf(d, -1):
		return quoteIf("-Infinity", quoteSpecial)
	case d == 0:
		if math.Signbit(d) {
			return "-0.0"
		}
		return "0.0"
	}
	sign := ""
	if d < 0 {
		sign = "-"
		d = -d
	}
	// d.ddddde±XX: the shortest digits and the decimal exponent of the first.
	e := strconv.FormatFloat(d, 'e', -1, 64)
	mant, expText, _ := strings.Cut(e, "e")
	digits := strings.Replace(mant, ".", "", 1)
	exp, _ := strconv.Atoi(expText)
	if d >= 1e-3 && d < 1e7 {
		if exp >= 0 {
			intPart := digits
			frac := ""
			if len(digits) > exp+1 {
				intPart, frac = digits[:exp+1], digits[exp+1:]
			} else {
				intPart += strings.Repeat("0", exp+1-len(digits))
			}
			if frac == "" {
				frac = "0"
			}
			return sign + intPart + "." + frac
		}
		return sign + "0." + strings.Repeat("0", -exp-1) + digits
	}
	frac := digits[1:]
	if frac == "" {
		frac = "0"
	}
	return sign + digits[:1] + "." + frac + "E" + strconv.Itoa(exp)
}

func quoteIf(s string, quote bool) string {
	if quote {
		return `"` + s + `"`
	}
	return s
}

// --- reading ---------------------------------------------------------------------------------

// parse reads one JSON document into the reader's values: nil, bool, string,
// json.Number, *object (keys in arrival order, a repeated key's last value in
// its first place) and []any.
func parse(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := parseValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("trailing content after the frame")
	}
	return v, nil
}

func parseValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			o := newObject()
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, _ := kt.(string)
				v, err := parseValue(dec)
				if err != nil {
					return nil, err
				}
				o.put(key, v)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return o, nil
		case '[':
			list := []any{}
			for dec.More() {
				v, err := parseValue(dec)
				if err != nil {
					return nil, err
				}
				list = append(list, v)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return list, nil
		}
		return nil, fmt.Errorf("unexpected %v", t)
	default:
		return t, nil
	}
}

func (o *object) get(key string) any {
	for i, k := range o.keys {
		if k == key {
			return o.vals[i]
		}
	}
	return nil
}

// plain is a read value as a CheckResult's data holds it: an object becomes a
// map[string]any and a number its Java spelling.
func plain(v any) any {
	switch x := v.(type) {
	case *object:
		m := make(map[string]any, len(x.keys))
		for i, k := range x.keys {
			m[k] = plain(x.vals[i])
		}
		return m
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = plain(e)
		}
		return out
	case json.Number:
		return json.Number(javaNumberString(x))
	}
	return v
}

// --- Java's numbers --------------------------------------------------------------------------

// jnum is a JSON number as Jackson boxes it: an integer literal as Integer,
// Long or BigInteger by size, any other literal as Double.
type jnum struct {
	integer bool
	big     *big.Int
	f       float64
}

func readNumber(n json.Number) jnum {
	s := string(n)
	if !strings.ContainsAny(s, ".eE") {
		if b, ok := new(big.Int).SetString(s, 10); ok {
			return jnum{integer: true, big: b}
		}
	}
	f, _ := strconv.ParseFloat(s, 64) // out of range is ±Inf, as Double.parseDouble reads it
	return jnum{f: f}
}

// intValue is Number.intValue(): an integer's low 32 bits, a double cast as (int).
func (n jnum) intValue() int {
	if n.integer {
		return int(int32(lowBits(n.big)))
	}
	return int(saturate(n.f, math.MinInt32, math.MaxInt32))
}

// longValue is Number.longValue(): an integer's low 64 bits, a double cast as (long).
func (n jnum) longValue() int64 {
	if n.integer {
		return int64(lowBits(n.big))
	}
	return saturate(n.f, math.MinInt64, math.MaxInt64)
}

// doubleValue is Number.doubleValue().
func (n jnum) doubleValue() float64 {
	if n.integer {
		f, _ := new(big.Float).SetInt(n.big).Float64()
		return f
	}
	return n.f
}

func lowBits(b *big.Int) uint64 {
	m := new(big.Int).And(b, new(big.Int).SetUint64(math.MaxUint64))
	return m.Uint64()
}

func saturate(f float64, lo, hi int64) int64 {
	switch {
	case math.IsNaN(f):
		return 0
	case f <= float64(lo):
		return lo
	case f >= float64(hi):
		return hi
	}
	return int64(f)
}

// javaNumberString is the number's toString() once Java read it.
func javaNumberString(n json.Number) string {
	j := readNumber(n)
	if j.integer {
		return j.big.String()
	}
	return javaDoubleString(j.f, false)
}
