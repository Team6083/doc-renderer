package template

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"

	"github.com/team6083/doc-renderer/internal/httpx"
)

// ErrNotJSON is returned by Decode. Its text never contains input.
var ErrNotJSON = errors.New("not a single valid JSON value in UTF-8")

// maxFieldErrors bounds the size of an error response.
const maxFieldErrors = 1000

// rootField names the whole document in field errors.
const rootField = "$"

// Decode parses exactly one JSON value, keeping numbers as written.
func Decode(raw []byte) (any, error) {
	if !utf8.Valid(raw) {
		return nil, ErrNotJSON
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var data any
	if err := dec.Decode(&data); err != nil {
		return nil, ErrNotJSON
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, ErrNotJSON
	}
	return data, nil
}

// Encode writes validated data for the template. Callers must pass the value
// that was validated instead of the original bytes: JSON parsers disagree on
// things such as duplicate keys, and the template must see what was checked.
// Whole numbers are written without a fraction or exponent, so 2026.0, an
// integer to JSON Schema, also is one to Typst.
func Encode(data any) ([]byte, error) { return json.Marshal(normalize(data)) }

func normalize(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = normalize(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = normalize(e)
		}
		return out
	case json.Number:
		if r, ok := new(big.Rat).SetString(string(x)); ok && r.IsInt() {
			return json.Number(r.Num().String())
		}
	}
	return v
}

// problem is a field error with its location kept as path segments: string for
// object keys, int for array indexes.
type problem struct {
	at            []any
	code, message string
}

// Validate checks data against the schema and the printable characters. It
// returns every problem, ordered by field. Messages never repeat values,
// except for the characters that cannot be printed.
func (v *Version) Validate(data any) []httpx.FieldError {
	// The schema library cannot handle numbers it does not expand.
	problems := checkNumbers(data, nil, nil)
	if len(problems) == 0 {
		var ve *jsonschema.ValidationError
		if err := v.schema.Validate(data); errors.As(err, &ve) {
			problems = collect(ve, data, nil)
		} else if err != nil {
			problems = []problem{{nil, httpx.FieldInvalid, "Value does not match the schema."}}
		}
	}
	problems = v.checkStrings(data, nil, problems)

	slices.SortStableFunc(problems, func(a, b problem) int { return comparePaths(a.at, b.at) })
	var out []httpx.FieldError
	seen := map[[2]string]bool{}
	for _, p := range problems {
		f := httpx.FieldError{Field: formatPath(p.at), Code: p.code, Message: p.message}
		if key := [2]string{f.Field, f.Code}; !seen[key] && len(out) < maxFieldErrors {
			seen[key] = true
			out = append(out, f)
		}
	}
	return out
}

func child(at []any, seg any) []any { return append(slices.Clip(at), seg) }

// checkNumbers rejects numbers that are absurdly long or have a huge exponent.
func checkNumbers(v any, at []any, out []problem) []problem {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			out = checkNumbers(e, child(at, k), out)
		}
	case []any:
		for i, e := range x {
			out = checkNumbers(e, child(at, i), out)
		}
	case json.Number:
		s := string(x)
		ok := len(s) <= 40
		if i := strings.IndexAny(s, "eE"); ok && i >= 0 {
			exp, err := strconv.Atoi(s[i+1:])
			ok = err == nil && exp >= -30 && exp <= 30
		}
		if !ok {
			out = append(out, problem{at, httpx.FieldOutOfRange, "Number is out of range."})
		}
	}
	return out
}

// checkStrings reports characters that cannot be printed.
func (v *Version) checkStrings(data any, at []any, out []problem) []problem {
	switch x := data.(type) {
	case map[string]any:
		for k, e := range x {
			out = v.checkStrings(e, child(at, k), out)
		}
	case []any:
		for i, e := range x {
			out = v.checkStrings(e, child(at, i), out)
		}
	case string:
		var missing, control []string
		for _, r := range x {
			switch {
			case r == '\n' || r == '\r' || r == '\t':
			case unicode.IsControl(r):
				control = appendNew(control, fmt.Sprintf("U+%04X", r))
			case !v.chars.Has(r):
				missing = appendNew(missing, fmt.Sprintf("%q (U+%04X)", string(r), r))
			}
		}
		if control != nil {
			out = append(out, problem{at, httpx.FieldInvalid, "Control characters are not allowed: " + strings.Join(control, ", ") + "."})
		}
		if missing != nil {
			out = append(out, problem{at, httpx.FieldUnsupportedCharacter, "Characters without a glyph in the document font: " + strings.Join(missing, ", ") + "."})
		}
	}
	return out
}

// appendNew appends s unless it is present, keeping the list short.
func appendNew(list []string, s string) []string {
	if len(list) >= 10 || slices.Contains(list, s) {
		return list
	}
	return append(list, s)
}

// collect turns the leaves of a schema validation error into problems.
func collect(e *jsonschema.ValidationError, data any, out []problem) []problem {
	at := locate(data, e.InstanceLocation)
	add := func(code, format string, args ...any) {
		out = append(out, problem{at, code, fmt.Sprintf(format, args...)})
	}
	switch k := e.ErrorKind.(type) {
	case *kind.Required:
		for _, name := range k.Missing {
			out = append(out, problem{child(at, name), httpx.FieldRequired, "Field is required."})
		}
	case *kind.DependentRequired:
		for _, name := range k.Missing {
			out = append(out, problem{child(at, name), httpx.FieldRequired, "Field is required together with " + k.Prop + "."})
		}
	case *kind.AdditionalProperties:
		for _, name := range k.Properties {
			out = append(out, problem{child(at, name), httpx.FieldUnknown, "Unknown field."})
		}
	case *kind.Type:
		add(httpx.FieldInvalid, "Must be of type %s.", strings.Join(k.Want, " or "))
	case *kind.MinLength:
		add(httpx.FieldTooShort, "Must be at least %d characters.", k.Want)
	case *kind.MaxLength:
		add(httpx.FieldTooLong, "Must be at most %d characters.", k.Want)
	case *kind.MinItems:
		add(httpx.FieldTooShort, "Must have at least %d items.", k.Want)
	case *kind.MaxItems:
		add(httpx.FieldTooLong, "Must have at most %d items.", k.Want)
	case *kind.UniqueItems:
		add(httpx.FieldDuplicate, "Items %d and %d are equal.", k.Duplicates[0], k.Duplicates[1])
	case *kind.Minimum:
		add(httpx.FieldOutOfRange, "Must be at least %s.", k.Want.RatString())
	case *kind.Maximum:
		add(httpx.FieldOutOfRange, "Must be at most %s.", k.Want.RatString())
	case *kind.ExclusiveMinimum:
		add(httpx.FieldOutOfRange, "Must be greater than %s.", k.Want.RatString())
	case *kind.ExclusiveMaximum:
		add(httpx.FieldOutOfRange, "Must be less than %s.", k.Want.RatString())
	case *kind.Pattern:
		switch {
		case k.Got == "": // reported by minLength
			add(httpx.FieldTooShort, "Must not be empty.")
		case strings.TrimSpace(k.Got) != k.Got:
			add(httpx.FieldSurroundingWhitespace, "Value must not start or end with whitespace.")
		default:
			add(httpx.FieldInvalid, "Must match the pattern %s", k.Want)
		}
	case *kind.Format:
		add(httpx.FieldInvalid, "Must be a valid %s.", k.Want)
	case *kind.Schema, *kind.Group, *kind.Reference, *kind.AllOf:
		for _, c := range e.Causes {
			out = collect(c, data, out)
		}
	default:
		// Alternatives (anyOf, oneOf, not) and rare keywords: the errors of
		// the single branches would mislead.
		add(httpx.FieldInvalid, "Value does not match the schema.")
	}
	return out
}

// locate converts a JSON pointer into path segments, using data to tell array
// indexes from object keys.
func locate(data any, pointer []string) []any {
	var at []any
	for _, tok := range pointer {
		switch x := data.(type) {
		case []any:
			i, err := strconv.Atoi(tok)
			if err != nil || i < 0 || i >= len(x) {
				return at
			}
			at, data = append(at, i), x[i]
		case map[string]any:
			at, data = append(at, tok), x[tok]
		default:
			return at
		}
	}
	return at
}

func formatPath(at []any) string {
	if len(at) == 0 {
		return rootField
	}
	var b strings.Builder
	for _, seg := range at {
		switch s := seg.(type) {
		case int:
			fmt.Fprintf(&b, "[%d]", s)
		case string:
			if b.Len() > 0 {
				b.WriteByte('.')
			}
			b.WriteString(s)
		}
	}
	return b.String()
}

func comparePaths(a, b []any) int {
	return slices.CompareFunc(a, b, func(x, y any) int {
		xi, xok := x.(int)
		yi, yok := y.(int)
		if xok && yok {
			return xi - yi
		}
		return strings.Compare(fmt.Sprint(x), fmt.Sprint(y))
	})
}
