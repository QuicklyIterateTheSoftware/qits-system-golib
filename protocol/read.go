package protocol

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// The readers every frame is decoded through, as WireMaps and SystemRunnerCodec
// read: a wrong shape is a malformed frame (raised as a malformed panic and
// turned into a *DecodeError by Decode), never a guess.

type malformed struct{ msg string }

func refuse(format string, args ...any) {
	panic(malformed{fmt.Sprintf(format, args...)})
}

// str is WireMaps.str: absent or null is nil, a string itself, anything else its Java toString.
func str(o *object, key string) *string {
	v := o.get(key)
	if v == nil {
		return nil
	}
	s := javaToString(v)
	return &s
}

// javaToString is a read value's toString() once Java decoded it.
func javaToString(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case json.Number:
		return javaNumberString(x)
	case *object:
		var b strings.Builder
		b.WriteByte('{')
		for i, k := range x.keys {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(k)
			b.WriteByte('=')
			b.WriteString(javaToString(x.vals[i]))
		}
		b.WriteByte('}')
		return b.String()
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = javaToString(e)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	return fmt.Sprint(v)
}

// intVal is WireMaps.intVal: a number's int value, anything else 0.
func intVal(o *object, key string) int {
	if n, ok := o.get(key).(json.Number); ok {
		return readNumber(n).intValue()
	}
	return 0
}

// number is WireMaps.number: absent or null is not there, a number is, anything else refused.
func number(o *object, key string) (jnum, bool) {
	v := o.get(key)
	if v == nil {
		return jnum{}, false
	}
	n, ok := v.(json.Number)
	if !ok {
		refuse("'%s' is not a number", key)
	}
	return readNumber(n), true
}

func integer(o *object, key string) *int {
	if n, ok := number(o, key); ok {
		return Ptr(n.intValue())
	}
	return nil
}

func long(o *object, key string) *int64 {
	if n, ok := number(o, key); ok {
		return Ptr(n.longValue())
	}
	return nil
}

func double(o *object, key string) *float64 {
	if n, ok := number(o, key); ok {
		return Ptr(n.doubleValue())
	}
	return nil
}

// boolVal is WireMaps.boolVal: true only for a boolean true.
func boolVal(o *object, key string) bool {
	b, ok := o.get(key).(bool)
	return ok && b
}

// boolPtr is SystemRunnerCodec.bool: a boolean, anything else nil.
func boolPtr(o *object, key string) *bool {
	if b, ok := o.get(key).(bool); ok {
		return &b
	}
	return nil
}

// obj is WireMaps.object: absent or null is nil, an object itself, anything else refused.
func obj(o *object, key string) *object {
	v := o.get(key)
	if v == nil {
		return nil
	}
	n, ok := v.(*object)
	if !ok {
		refuse("'%s' is not an object", key)
	}
	return n
}

// stringList is WireMaps.stringList: absent is empty, a null item "".
func stringList(o *object, key string) []string {
	v := o.get(key)
	if v == nil {
		return []string{}
	}
	items, ok := v.([]any)
	if !ok {
		refuse("'%s' is not a list", key)
	}
	out := make([]string, len(items))
	for i, item := range items {
		if item != nil {
			out[i] = javaToString(item)
		}
	}
	return out
}

// stringListOrNil is a list whose absence is not emptiness: null stays nil.
func stringListOrNil(o *object, key string) []string {
	if o.get(key) == nil {
		return nil
	}
	return stringList(o, key)
}

// requiredStrings refuses an absent list.
func requiredStrings(o *object, key string) []string {
	if o.get(key) == nil {
		refuse("%s is missing", key)
	}
	return stringList(o, key)
}

// stringMap is WireMaps.stringMap: absent is empty, a null value "".
func stringMap(o *object, key string) map[string]string {
	m := nullableStringMap(o, key)
	if m == nil {
		return map[string]string{}
	}
	return m
}

// nullableStringMap keeps absent apart from empty.
func nullableStringMap(o *object, key string) map[string]string {
	n := obj(o, key)
	if n == nil {
		return nil
	}
	m := make(map[string]string, len(n.keys))
	for i, k := range n.keys {
		if n.vals[i] == nil {
			m[k] = ""
		} else {
			m[k] = javaToString(n.vals[i])
		}
	}
	return m
}

// objects is a required list of objects.
func objects(o *object, key string) []*object {
	v := o.get(key)
	if v == nil {
		refuse("%s is missing", key)
	}
	items, ok := v.([]any)
	if !ok {
		refuse("'%s' is not a list", key)
	}
	out := make([]*object, len(items))
	for i, item := range items {
		if item == nil {
			refuse("'%s' holds a null", key)
		}
		n, ok := item.(*object)
		if !ok {
			refuse("'%s' is not an object", key)
		}
		out[i] = n
	}
	return out
}

// required is a required, non-blank string.
func required(o *object, key string) string {
	s := str(o, key)
	if s == nil || isBlank(*s) {
		refuse("%s is missing", key)
	}
	return *s
}

// constant is an enum spelled as its constant's name: absent or unknown is refused.
func constant[T ~string](o *object, key string, all []T) T {
	s := str(o, key)
	if s == nil {
		refuse("%s is missing", key)
	}
	v := T(*s)
	if !known(v, all) {
		refuse("unknown %s: %s", key, *s)
	}
	return v
}

// uuid is a required UUID in its canonical spelling.
func uuid(o *object, key string) string {
	s := required(o, key)
	c, ok := canonicalUUID(s)
	if !ok {
		refuse("%s is not a uuid: %s", key, s)
	}
	return c
}

// canonicalUUID reads s as java.util.UUID.fromString does (five dash-separated
// hex fields, at most 36 characters, each field masked to its width) and
// answers UUID.toString's lower-case canonical spelling.
func canonicalUUID(s string) (string, bool) {
	if len(s) > 36 {
		return "", false
	}
	parts := strings.Split(s, "-")
	if len(parts) != 5 {
		return "", false
	}
	widths := []uint{32, 16, 16, 16, 48}
	vals := make([]uint64, 5)
	for i, p := range parts {
		if p == "" || strings.HasPrefix(p, "-") {
			return "", false
		}
		n, err := strconv.ParseInt(p, 16, 64)
		if err != nil {
			return "", false
		}
		vals[i] = uint64(n) & (1<<widths[i] - 1)
	}
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", vals[0], vals[1], vals[2], vals[3], vals[4]), true
}

// isBlank is String.isBlank: empty or Java whitespace only.
func isBlank(s string) bool { return javaStrip(s) == "" }

// javaStrip is String.strip: Character.isWhitespace trimmed from both ends.
func javaStrip(s string) string {
	return strings.TrimFunc(s, javaWhitespace)
}

func javaWhitespace(r rune) bool {
	switch r {
	case ' ', ' ', ' ':
		return false
	case '\t', '\n', '\u000B', '\f', '\r', '\u001C', '\u001D', '\u001E', '\u001F':
		return true
	}
	return unicode.In(r, unicode.Zs, unicode.Zl, unicode.Zp)
}

var (
	repositorySegment = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]{0,199}$`)
	projectID         = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`) // part of a docker volume's name (qits-4739)
	safePath          = regexp.MustCompile(`^[A-Za-z0-9._/@+-]+$`)
	safeFile          = regexp.MustCompile(`^[A-Za-z0-9._+-]+$`)
	safeTarget        = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	safeImage         = regexp.MustCompile(`^[A-Za-z0-9._:/@+-]+$`)
	safeArgKey        = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)
