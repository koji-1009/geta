package geta

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// An integer is any JSON number whose fractional part is zero, as JSON
// Schema counts one. integerOf reads it exactly from its digits, however it
// is written, and holds it to a Go type's range; an exponent is decided
// without being expanded.
func TestIntegerOfReadsEveryFormExactly(t *testing.T) {
	type result struct {
		n              int64
		u              uint64
		integral, fits bool
	}
	for _, c := range []struct {
		lit    string
		signed bool
		bits   int
		want   result
	}{
		{"7", true, 64, result{7, 0, true, true}},
		{"7.0", true, 64, result{7, 0, true, true}},
		{"0.7e1", true, 64, result{7, 0, true, true}},
		{"700e-2", true, 64, result{7, 0, true, true}},
		{"1e2", false, 64, result{0, 100, true, true}},
		{"1E+2", true, 64, result{100, 0, true, true}},
		{"1.5e1", true, 8, result{15, 0, true, true}},
		{"100e-2", false, 8, result{0, 1, true, true}},
		{"123.4500e2", true, 16, result{12345, 0, true, true}},
		// Zero, however written, an unsigned type's too.
		{"-0", true, 64, result{0, 0, true, true}},
		{"-0", false, 64, result{0, 0, true, true}},
		{"-0.0e-5", false, 8, result{0, 0, true, true}},
		{"0e999999999", true, 8, result{0, 0, true, true}},
		{"-0e99999999999999999999", false, 8, result{0, 0, true, true}},
		// Past 2^53, where a float64 holds 9007199254740993 as 9007199254740992.
		{"9007199254740993.0", true, 64, result{9007199254740993, 0, true, true}},
		{"9.007199254740993e15", true, 64, result{9007199254740993, 0, true, true}},
		{"90071992547409930e-1", false, 64, result{0, 9007199254740993, true, true}},
		// Each end of a range, and one past it.
		{"9.223372036854775807e18", true, 64, result{math.MaxInt64, 0, true, true}},
		{"9223372036854775808.0", true, 64, result{0, 0, true, false}},
		{"-9.223372036854775808e18", true, 64, result{math.MinInt64, 0, true, true}},
		{"-9223372036854775809.0", true, 64, result{0, 0, true, false}},
		{"18446744073709551615.0", false, 64, result{0, math.MaxUint64, true, true}},
		{"1.8446744073709551615e19", false, 64, result{0, math.MaxUint64, true, true}},
		{"18446744073709551616e0", false, 64, result{0, 0, true, false}},
		{"1.8446744073709551616e19", false, 64, result{0, 0, true, false}},
		{"-1.28e2", true, 8, result{-128, 0, true, true}},
		{"1.27e2", true, 8, result{127, 0, true, true}},
		{"1.28e2", true, 8, result{0, 0, true, false}},
		{"-1.29e2", true, 8, result{0, 0, true, false}},
		{"2.55e2", false, 8, result{0, 255, true, true}},
		{"2.56e2", false, 8, result{0, 0, true, false}},
		{"-1e0", false, 8, result{0, 0, true, false}},
		{"-2.147483648e9", true, 32, result{math.MinInt32, 0, true, true}},
		{"2.147483648e9", true, 32, result{0, 0, true, false}},
		{"4.294967295e9", false, 32, result{0, math.MaxUint32, true, true}},
		{"4294967296.0", false, 32, result{0, 0, true, false}},
		// More digits than any Go integer has.
		{"1e20", false, 64, result{0, 0, true, false}},
		{"99999999999999999999.0", false, 64, result{0, 0, true, false}},
		{"1e1000000000", true, 64, result{0, 0, true, false}},
		{"1e99999999999999999999", false, 64, result{0, 0, true, false}},
		{"-1e99999999999999999999", true, 64, result{0, 0, true, false}},
		// A fractional part, however small or far out.
		{"1.5", true, 64, result{}},
		{"-0.5", false, 8, result{}},
		{"1e-1", true, 64, result{}},
		{"1.05e1", true, 64, result{}},
		{"5e-324", true, 64, result{}},
		{"1.0000000000000000000001", true, 64, result{}},
		{"1e-1000000000", true, 64, result{}},
		{"1e-99999999999999999999", false, 64, result{}},
	} {
		n, u, integral, fits := integerOf(c.lit, c.signed, c.bits)
		if got := (result{n, u, integral, fits}); got != c.want {
			t.Errorf("integerOf(%s, signed %v, %d bits) = %+v, want %+v", c.lit, c.signed, c.bits, got, c.want)
		}
		if isIntegral(c.lit) != c.want.integral {
			t.Errorf("isIntegral(%s) = %v", c.lit, !c.want.integral)
		}
	}
}

// A number is decided in one reading of its digits, whatever its exponent,
// and with no allocation, so a body of hostile numbers costs its length.
func TestIntegerOfIsBoundedByTheLiteral(t *testing.T) {
	zeros := strings.Repeat("0", 100000)
	for _, c := range []struct {
		lit            string
		n              int64
		integral, fits bool
	}{
		{"1" + zeros + "e-99999", 10, true, true},
		{"1" + zeros + "e-100001", 0, false, false},
		{"0." + zeros[1:] + "1e100001", 10, true, true},
		{"0." + zeros + "e100000", 0, true, true},
		{strings.Repeat("1234567890", 10000) + "e-99990", 0, false, false},
		{strings.Repeat("9", 100000) + ".0", 0, true, false},
		{"1" + zeros + "e999999999999", 0, true, false},
	} {
		n, _, integral, fits := integerOf(c.lit, true, 64)
		if n != c.n || integral != c.integral || fits != c.fits {
			t.Errorf("%.12s… (%d bytes): %d %v %v", c.lit, len(c.lit), n, integral, fits)
		}
	}
	for _, lit := range []string{"9.007199254740993e15", "18446744073709551615.0", "-0", "1e1000000000", "1e-1000000000", "1" + zeros + "e-99999"} {
		if a := testing.AllocsPerRun(10, func() { integerOf(lit, false, 64) }); a != 0 {
			t.Errorf("%.12s…: %v allocations", lit, a)
		}
	}
}

// literalRaw keeps the JSON text it is given.
type literalRaw string

func (r literalRaw) MarshalJSON() ([]byte, error)  { return []byte(r), nil }
func (r *literalRaw) UnmarshalJSON(b []byte) error { *r = literalRaw(b); return nil }

type literalInner struct {
	N int8 `json:"n"`
}

type literalBody struct {
	I   int              `json:"i"`
	U   uint16           `json:"u"`
	S   int64            `json:"s"`
	F   float64          `json:"f"`
	Str string           `json:"str"`
	M   map[string]uint8 `json:"m"`
	L   []int32          `json:"l"`
	P   *int             `json:"p,omitzero"`
	Nl  Nullable[int16]  `json:"nl,omitzero"`
	Nn  Nullable[int16]  `json:"nn,omitzero"`
	In  literalInner     `json:"in"`
	Raw literalRaw       `json:"raw"`
	Op  fastOpaque       `json:"op"`
}

// The reference path writes, for encoding/json/v2, which reads an integer
// only from an integer literal, each integer v2 reads by its kind that v2
// would refuse as sent (1.0, 1e2, -0 for an unsigned type) as the literal of
// its value. Nothing else changes: a float, a string, a key, a signed -0,
// and the values of types that read themselves stay as sent, whitespace
// too. The check marks a body that needs it, and only such a body is
// written again.
func TestIntegerLiteralsWritesOnlyWhatV2ReadsByKind(t *testing.T) {
	r := newRegistry()
	c, err := r.codecFor(reflect.TypeFor[literalBody]())
	if err != nil {
		t.Fatal(err)
	}
	marked := func(data string) bool {
		tree, err := parseJSON([]byte(data), DefaultLimits.MaxDepth)
		if err != nil {
			t.Fatal(err)
		}
		d := &decoder{limits: DefaultLimits, in: "body"}
		d.check(c, c.use(), tree, "$")
		if len(d.errs) > 0 {
			t.Fatalf("%s: %v", data, d.errs)
		}
		return d.literals
	}
	const sent = `{"i":1.0, "u":-0,"s":-0,"f":1.0,"str":"1.0","m":{"1.0":2e0},"l":[1e0,-2.50e1,3],"p":4.0,` +
		`"nl":5e0,"nn":null,"in":{"n":-1.28e2},"raw":1.0,"op":{"a":7}}`
	const written = `{"i":1, "u":0,"s":-0,"f":1.0,"str":"1.0","m":{"1.0":2},"l":[1,-25,3],"p":4,` +
		`"nl":5,"nn":null,"in":{"n":-128},"raw":1.0,"op":{"a":7}}`
	tree, _ := parseJSON([]byte(sent), DefaultLimits.MaxDepth)
	if got := string(integerLiterals(c, tree, []byte(sent))); got != written {
		t.Fatalf("written as\n%s\nwant\n%s", got, written)
	}
	if !marked(sent) || marked(written) {
		t.Fatal("marked wrongly")
	}
	if ok, _ := agreeValue(t, r, c.t, []byte(sent), DefaultLimits); !ok {
		t.Fatal("refused")
	}
	var got literalBody
	if errs := reference(r, c, c.use(), []byte(sent), DefaultLimits, reflect.ValueOf(&got).Elem()); len(errs) > 0 {
		t.Fatal(errs)
	}
	nl, _ := got.Nl.Get()
	if got.I != 1 || got.U != 0 || got.S != 0 || got.F != 1 || got.Str != "1.0" || got.M["1.0"] != 2 ||
		!slices.Equal(got.L, []int32{1, -25, 3}) || *got.P != 4 || nl != 5 || !got.Nn.IsNull() || got.In.N != -128 ||
		got.Raw != "1.0" || got.Op.A != 7 {
		t.Fatalf("%+v", got)
	}

	// A type v2 reads as a struct for itself takes only what v2 takes; its
	// refusal is placed at its path in the body as sent.
	opaque := []byte(`{"i":1.0,"u":0,"s":0,"f":0,"str":"","m":{},"l":[],"in":{"n":0},"raw":0,"op":{"a":1.0}}`)
	tree, _ = parseJSON(opaque, DefaultLimits.MaxDepth)
	if got := string(integerLiterals(c, tree, opaque)); !strings.HasSuffix(got, `"op":{"a":1.0}}`) || !strings.HasPrefix(got, `{"i":1,`) {
		t.Fatal(got)
	}
	ok, errs := agreeValue(t, r, c.t, opaque, DefaultLimits)
	if ok || len(errs) != 1 || errs[0].Path != "$.op.a" {
		t.Fatal(ok, errs)
	}
}

// literalCount is read by an unmarshaler in the body options.
type literalCount int

type literalCounted struct {
	C literalCount `json:"c"`
	I int          `json:"i"`
}

// An integer type an unmarshaler in the options reads is read by it from
// the number as sent, on both paths, beside an integer the reference path
// writes as a literal.
func TestAnIntegerAnUnmarshalerReadsGetsTheNumberAsSent(t *testing.T) {
	r := newRegistry()
	var seen []string
	r.decOpts = json.JoinOptions(r.decOpts, json.WithUnmarshalers(json.UnmarshalFromFunc(func(dec *jsontext.Decoder, v *literalCount) error {
		raw, err := dec.ReadValue()
		seen = append(seen, string(raw))
		*v = literalCount(len(raw))
		return err
	})))
	r.unmarshaled = append(r.unmarshaled, reflect.TypeFor[*literalCount]())
	c, err := r.codecFor(reflect.TypeFor[literalCounted]())
	if err != nil {
		t.Fatal(err)
	}
	if c.fields[0].c.direct || !c.fields[1].c.direct {
		t.Fatal("direct", c.fields[0].c.direct, c.fields[1].c.direct)
	}
	data := []byte(`{"c":1.0e0,"i":2.0}`)
	if ok, _ := agreeValue(t, r, c.t, data, DefaultLimits); !ok {
		t.Fatal("refused")
	}
	var got literalCounted
	if errs := reference(r, c, c.use(), data, DefaultLimits, reflect.ValueOf(&got).Elem()); len(errs) > 0 || got != (literalCounted{C: 5, I: 2}) {
		t.Fatal(errs, got)
	}
	for _, s := range seen {
		if s != "1.0e0" {
			t.Fatalf("the unmarshaler read %q", s)
		}
	}
}

// integralSealedSeeds send a sealed variant's integer with a fraction or an
// exponent, wherever a sealed value is, each with whether it is valid.
var integralSealedSeeds = map[string]bool{
	`{"main":{"kind":"square","side":-3.0e0,"many":[{"kind":"square","side":1e0},{"kind":"döt"}]},"others":[{"side":2.0,"kind":"square"}],"nul":{"kind":"square","side":-0}}`: true,
	`{"main":{"side":1.27e2,"kind":"square","inner":{"kind":"square","side":-1.28e2}},"others":[],"by":{"a":{"side":0.0,"kind":"square"}}}`:                                   true,
	`{"main":{"kind":"square","side":1.28e2},"others":[]}`:       false,
	`{"main":{"kind":"square","side":0.5},"others":[]}`:          false,
	`{"main":{"side":1e1000000000,"kind":"square"},"others":[]}`: false,
	`{"main":{"kind":"circle","r":1,"leaf":{"s":"abc","i8":-2.0,"u":-0}},"others":[],"set":[{"kind":"square","side":1},{"kind":"square","side":1.0}]}`: false,
	`{"main":{"kind":"circle","r":1,"leaf":{"s":"abc","i8":-2.0,"u":-0}},"others":[],"set":[{"kind":"square","side":1},{"kind":"square","side":2.0}]}`: true,
}

// A sealed variant's integer in any form with no fractional part is read on
// both paths, the reference path writing it as a literal for the variant's
// unmarshaler, which reads from the same decoder.
func TestSealedVariantsTakeIntegralNumbers(t *testing.T) {
	r := sealedRegistry(t)
	for s, valid := range integralSealedSeeds {
		if agreeIn[fastScene](t, r, []byte(s), DefaultLimits) != valid {
			t.Errorf("%s: want accepted %v", s, valid)
		}
	}
	c, _ := r.codecFor(reflect.TypeFor[fastScene]())
	data := []byte(`{"main":{"kind":"square","side":-3.0e0,"many":[{"kind":"square","side":1e0},{"kind":"döt"}]},"others":[{"side":2.0,"kind":"square"}],"nul":{"kind":"square","side":-0}}`)
	tree, _ := parseJSON(data, DefaultLimits.MaxDepth)
	const want = `{"main":{"kind":"square","side":-3,"many":[{"kind":"square","side":1},{"kind":"döt"}]},"others":[{"side":2,"kind":"square"}],"nul":{"kind":"square","side":-0}}`
	if got := string(integerLiterals(c, tree, data)); got != want {
		t.Fatalf("written as\n%s\nwant\n%s", got, want)
	}
	var got fastScene
	if errs := reference(r, c, c.use(), data, DefaultLimits, reflect.ValueOf(&got).Elem()); len(errs) > 0 {
		t.Fatal(errs)
	}
	main := got.Main.(fastSquare)
	nul, _ := got.Nul.Get()
	if main.Side != -3 || (*main.Many)[0].(fastSquare).Side != 1 || got.Others[0].(fastSquare).Side != 2 || nul.(fastSquare).Side != 0 {
		t.Fatalf("%#v", got)
	}
}
