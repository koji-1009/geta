package geta

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"strconv"
	"strings"

	"encoding/json/jsontext"
)

// number is a JSON number as it was written.
type number string

// parseJSON reads exactly one JSON value into a tree of map[string]any, []any,
// string, number, bool, and nil, so the schema can be checked against what
// was sent. It refuses duplicate names, invalid UTF-8, trailing data, and
// nesting past maxDepth.
func parseJSON(data []byte, maxDepth int) (any, error) {
	return parseJSONFrom(jsontext.NewDecoder(bytes.NewReader(data)), data, maxDepth, nil)
}

// parseJSONFrom is parseJSON reading data from dec, a decoder with default
// options at its start. A non-nil sp records the member names written with
// an escape.
func parseJSONFrom(dec *jsontext.Decoder, data []byte, maxDepth int, sp *spellings) (any, error) {
	v, err := parseValue(dec, maxDepth, sp)
	if err != nil {
		if de, ok := err.(*duplicateKeyError); ok {
			de.path = pointerPath(data, de.ptr)
		}
		return nil, err
	}
	if _, err := dec.ReadToken(); err != io.EOF {
		return nil, errors.New("trailing data after the JSON value")
	}
	return v, nil
}

// spellings holds, per object, the member names written with an escape, as
// written with their quotes. The tree holds names unescaped, but
// encoding/json/v2 hands a map key type's UnmarshalJSON the name as written,
// so applyDefaults reads such a key from its spelling.
type spellings struct {
	data  []byte
	names map[uintptr]map[string][]byte // by the object's map (reflect's Pointer)
}

// add records that m's member name was written raw.
func (sp *spellings) add(m map[string]any, name string, raw []byte) {
	if sp.names == nil {
		sp.names = map[uintptr]map[string][]byte{}
	}
	id := reflect.ValueOf(m).Pointer()
	if sp.names[id] == nil {
		sp.names[id] = map[string][]byte{}
	}
	sp.names[id][name] = raw
}

// spelling returns m's member name as written: the recorded spelling, or
// quote(name) when it had no escape.
func (sp *spellings) spelling(m map[string]any, name string) []byte {
	if raw, ok := sp.names[reflect.ValueOf(m).Pointer()][name]; ok {
		return raw
	}
	return quote(name)
}

// parseValue reads one value. Reading the '}' or ']' that PeekKind just
// reported cannot fail, so its error is ignored.
func parseValue(dec *jsontext.Decoder, maxDepth int, sp *spellings) (any, error) {
	tok, err := dec.ReadToken()
	if err != nil {
		return nil, syntaxError(err)
	}
	switch tok.Kind() {
	case jsontext.KindNull:
		return nil, nil
	case jsontext.KindTrue, jsontext.KindFalse:
		return tok.Bool(), nil
	case jsontext.KindString:
		return tok.String(), nil
	case jsontext.KindNumber:
		return number(tok.String()), nil
	case jsontext.KindBeginObject:
		if dec.StackDepth() > maxDepth {
			return nil, fmt.Errorf("JSON nesting exceeds the ceiling of %d", maxDepth)
		}
		m := map[string]any{}
		for dec.PeekKind() != jsontext.KindEndObject {
			before := dec.InputOffset()
			name, err := dec.ReadToken()
			if err != nil {
				return nil, syntaxError(err)
			}
			k := name.String()
			if sp != nil {
				// The raw name follows the previous token, whitespace, and a
				// comma.
				if raw := bytes.TrimLeft(sp.data[before:dec.InputOffset()], " \t\r\n,"); bytes.IndexByte(raw, '\\') >= 0 {
					sp.add(m, k, raw)
				}
			}
			v, err := parseValue(dec, maxDepth, sp)
			if err != nil {
				return nil, err
			}
			m[k] = v
		}
		dec.ReadToken() // '}'
		return m, nil
	case jsontext.KindBeginArray:
		if dec.StackDepth() > maxDepth {
			return nil, fmt.Errorf("JSON nesting exceeds the ceiling of %d", maxDepth)
		}
		a := []any{}
		for dec.PeekKind() != jsontext.KindEndArray {
			v, err := parseValue(dec, maxDepth, sp)
			if err != nil {
				return nil, err
			}
			a = append(a, v)
		}
		dec.ReadToken() // ']'
		return a, nil
	}
	// Unreachable: ReadToken returns '}' or ']' only where a container ends.
	return nil, errors.New("malformed JSON")
}

// syntaxError describes what jsontext refused, with its offset. errors.Is
// catches a truncated value whether or not it is wrapped in a
// *jsontext.SyntacticError.
func syntaxError(err error) error {
	if err == io.EOF || errors.Is(err, io.ErrUnexpectedEOF) {
		return errors.New("unexpected end of JSON input")
	}
	if se, ok := errors.AsType[*jsontext.SyntacticError](err); ok {
		if errors.Is(se.Err, jsontext.ErrDuplicateName) {
			return &duplicateKeyError{ptr: se.JSONPointer}
		}
		return fmt.Errorf("malformed JSON at byte %d: %v", se.ByteOffset, se.Err)
	}
	// Unreachable: the underlying reader is a bytes.Reader, which fails only
	// with io.EOF.
	return errors.New("malformed JSON")
}

// A duplicateKeyError is a member name an object repeats, at ptr, whose
// path parseJSONFrom renders. A request's violation names the path as its
// path (capPath), since the path is as long as the body chooses.
type duplicateKeyError struct {
	ptr  jsontext.Pointer
	path string
}

func (e *duplicateKeyError) Error() string { return "duplicate object key at " + e.path }

// pointerPath renders p, a JSON Pointer into data, the way violations name
// paths, as check names them (vpath): a token is an element's index, [0],
// where it steps into an array in data, and a member's name, .0, where it
// steps into an object, whatever its characters. A pointer reads alike for
// both. It is built in one buffer, since a pointer can have as many tokens
// as the body has nesting and be as long as the body; data is read once, up
// to the value p names.
func pointerPath(data []byte, p jsontext.Pointer) string {
	var b strings.Builder
	b.Grow(1 + len(p))
	b.WriteByte('$')
	// Whatever data holds: an error's data may repeat a name or hold
	// invalid UTF-8 where the reader allowed it.
	dec := jsontext.NewDecoder(bytes.NewReader(data), jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))
	at := true // dec is before the value the tokens so far name
	for tok := range p.Tokens() {
		if at && dec.PeekKind() == '[' {
			b.WriteByte('[')
			b.WriteString(tok)
			b.WriteByte(']')
			at = seekElement(dec, tok)
			continue
		}
		// A member, or, past where data matches p, taken as one.
		writeMember(&b, tok)
		at = at && seekMember(dec, tok)
	}
	return b.String()
}

// seekElement reads the array dec is before up to its element tok, and
// reports whether it is there.
func seekElement(dec *jsontext.Decoder, tok string) bool {
	if len(tok) > len("9223372036854775807") {
		return false // no index; Atoi's error would copy it
	}
	i, err := strconv.Atoi(tok)
	if err != nil || i < 0 {
		return false
	}
	if _, err := dec.ReadToken(); err != nil {
		return false
	}
	for ; i > 0; i-- {
		if dec.PeekKind() == ']' || dec.SkipValue() != nil {
			return false
		}
	}
	return dec.PeekKind() != ']'
}

// seekMember reads the object dec is before up to the value of its member
// tok, and reports whether it is there.
func seekMember(dec *jsontext.Decoder, tok string) bool {
	if dec.PeekKind() != '{' {
		return false
	}
	if _, err := dec.ReadToken(); err != nil {
		return false
	}
	for dec.PeekKind() == '"' {
		name, err := dec.ReadToken()
		if err != nil {
			return false
		}
		if name.String() == tok {
			return true
		}
		if dec.SkipValue() != nil {
			return false
		}
	}
	return false
}

func jsonType(v any) string {
	switch v := v.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case bool:
		return "boolean"
	case number:
		if isIntegerLiteral(string(v)) {
			return "integer"
		}
		return "number"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	}
	// Unreachable: the cases cover every type parseJSON and paramValue make.
	return fmt.Sprintf("%T", v)
}

// isIntegerLiteral reports whether a JSON number is written without a
// fraction or exponent: 1, not 1.0, though both are integers (isIntegral).
func isIntegerLiteral(s string) bool {
	for i, c := range s {
		if c == '-' && i == 0 {
			continue
		}
		if c < '0' || c > '9' {
			return false
		}
	}
	return s != "" && s != "-"
}

// isJSONInteger reports whether s is a JSON integer: an optional minus and
// digits with no leading zero.
func isJSONInteger(s string) bool {
	d := s
	if d != "" && d[0] == '-' {
		d = d[1:]
	}
	return isIntegerLiteral(s) && (len(d) == 1 || d[0] != '0')
}

// appendFloat formats like encoding/json: shortest representation, with an
// exponent only for very large or very small magnitudes.
func appendFloat(b []byte, f float64) []byte {
	abs := math.Abs(f)
	format := byte('f')
	if abs != 0 && (abs < 1e-6 || abs >= 1e21) {
		format = 'e'
	}
	b = strconv.AppendFloat(b, f, format, -1, 64)
	if format == 'e' {
		n := len(b)
		if n >= 4 && b[n-4] == 'e' && b[n-3] == '-' && b[n-2] == '0' {
			b[n-2] = b[n-1]
			b = b[:n-1]
		}
	}
	return b
}
