package geta_test

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/koji-1009/geta"
	"github.com/koji-1009/geta/getatest"
)

// typedCookies are the values one operation sets as cookies and another
// reads back as cookie parameters of the same types.
type typedCookies struct {
	S   string
	N   int64
	U   uint8
	B   bool
	F   float64
	F32 float32
	D   geta.Date
	T   time.Time
	K   VetToken
}

type typedCookieSetIn struct {
	I int `query:"i"`
}

type typedCookieSetOut struct {
	S    *geta.Cookie[string]    `cookie:"s"`
	N    *geta.Cookie[int64]     `cookie:"n"`
	U    *geta.Cookie[uint8]     `cookie:"u"`
	B    *geta.Cookie[bool]      `cookie:"b"`
	F    *geta.Cookie[float64]   `cookie:"f"`
	F32  *geta.Cookie[float32]   `cookie:"f32"`
	D    *geta.Cookie[geta.Date] `cookie:"d"`
	T    *geta.Cookie[time.Time] `cookie:"t"`
	K    *geta.Cookie[VetToken]  `cookie:"k"`
	Body ok                      `body:"json"`
}

type typedCookieGetIn struct {
	S   string    `cookie:"s"`
	N   int64     `cookie:"n"`
	U   uint8     `cookie:"u"`
	B   bool      `cookie:"b"`
	F   float64   `cookie:"f"`
	F32 float32   `cookie:"f32"`
	D   geta.Date `cookie:"d"`
	T   time.Time `cookie:"t"`
	K   VetToken  `cookie:"k"`
}

// A geta.Cookie[T] is written as a cookie parameter of type T reads it: the
// parameter's text (a number or bool as its JSON, a text type through its
// text methods, a string as is), percent-encoded where a cookie cannot carry
// it. Sent back as a browser sends it, name=value pairs joined by "; ", each
// reads back as the value set.
func TestTypedCookiesReadBackAsSet(t *testing.T) {
	d1, _ := geta.NewDate(2024, time.February, 29)
	d2, _ := geta.NewDate(1, time.January, 1)
	cases := []typedCookies{
		{S: "a%2Fb; Path=/evil, 日本\\\"", N: -42, U: 255, B: true, F: 1.1, F32: 1.1, D: d1,
			T: time.Date(2021, 6, 9, 10, 18, 14, 123, time.UTC), K: "tok en;%"},
		{S: "", N: math.MaxInt64, U: 0, B: false, F: 1e21, F32: -0.5, D: d2,
			T: time.Date(2000, 1, 1, 0, 0, 0, 0, time.FixedZone("", 9*3600)), K: "é"},
		{S: "100%", N: math.MinInt64, B: true, F: 5e-324, F32: math.MaxFloat32, D: d1, T: time.Unix(0, 0).UTC(), K: "plain"},
	}
	var read typedCookieGetIn
	a := accepts(t, geta.Table{Routes: []geta.Entry{
		{Path: "/set", Route: get(func(_ context.Context, in *typedCookieSetIn) (*typedCookieSetOut, error) {
			c := cases[in.I]
			return &typedCookieSetOut{
				S: &geta.Cookie[string]{Value: c.S}, N: &geta.Cookie[int64]{Value: c.N},
				U: &geta.Cookie[uint8]{Value: c.U}, B: &geta.Cookie[bool]{Value: c.B},
				F: &geta.Cookie[float64]{Value: c.F}, F32: &geta.Cookie[float32]{Value: c.F32},
				D: &geta.Cookie[geta.Date]{Value: c.D}, T: &geta.Cookie[time.Time]{Value: c.T},
				K: &geta.Cookie[VetToken]{Value: c.K}, Body: ok{true}}, nil
		})},
		{Path: "/get", Route: get(func(_ context.Context, in *typedCookieGetIn) (*ok, error) {
			read = *in
			return &ok{true}, nil
		})},
	}})
	for i, c := range cases {
		rec := do(t, a, "GET", "/set?i="+itoa(i))
		lines := rec.Header().Values("Set-Cookie")
		if rec.Code != 200 || len(lines) != 9 {
			t.Fatalf("%+v: %d %q", c, rec.Code, lines)
		}
		pairs := make([]string, len(lines))
		for j, l := range lines {
			pairs[j], _, _ = strings.Cut(l, ";")
		}
		read = typedCookieGetIn{}
		rec = do(t, a, "GET", "/get", "Cookie", strings.Join(pairs, "; "))
		got := typedCookies{read.S, read.N, read.U, read.B, read.F, read.F32, read.D, read.T, read.K}
		if rec.Code != 200 || !got.T.Equal(c.T) {
			t.Fatalf("%+v: sent %q, read %d %s", c, pairs, rec.Code, rec.Body)
		}
		got.T = c.T
		if got != c {
			t.Errorf("sent %q:\n got %+v\nwant %+v", pairs, got, c)
		}
	}
}

// oneWayText writes text its UnmarshalText refuses when it is "x".
type oneWayText string

func (t oneWayText) MarshalText() ([]byte, error) { return []byte(t), nil }
func (t *oneWayText) UnmarshalText(b []byte) error {
	if string(b) == "x" {
		return errors.New("x is refused")
	}
	*t = oneWayText(b)
	return nil
}

// A cookie's Value is checked against its field's schema tag, as the cookie
// parameter reading it back checks it: a Value it refuses, which would make
// every request carrying the cookie a 400, is a defect, a 500 without
// Set-Cookie. So is a text type whose text its own UnmarshalText refuses.
func TestCookieSchemaViolationIsADefect(t *testing.T) {
	type out struct {
		N *geta.Cookie[int]        `cookie:"n" schema:"minimum=1,maximum=9"`
		S *geta.Cookie[string]     `cookie:"s" schema:"pattern=^[a-f0-9]+$,maxLength=8"`
		E *geta.Cookie[string]     `cookie:"e" schema:"enum=light|dark"`
		F *geta.Cookie[float64]    `cookie:"f"`
		O *geta.Cookie[oneWayText] `cookie:"o"`
	}
	for name, o := range map[string]*out{
		"text it cannot read": {O: &geta.Cookie[oneWayText]{Value: "x"}},
		"below minimum":       {N: &geta.Cookie[int]{Value: 0}},
		"above maximum":       {N: &geta.Cookie[int]{Value: 10}},
		"pattern":             {S: &geta.Cookie[string]{Value: "xyz"}},
		"maxLength":           {S: &geta.Cookie[string]{Value: "abcdef012"}},
		"enum":                {E: &geta.Cookie[string]{Value: "blue"}},
		"NaN":                 {F: &geta.Cookie[float64]{Value: math.NaN()}},
		"one bad of two":      {N: &geta.Cookie[int]{Value: 3}, E: &geta.Cookie[string]{Value: "blue"}},
	} {
		h := func(context.Context, *empty) (*out, error) { return o, nil }
		res := getatest.New(t, one("/x", geta.Route{Post: geta.Op(http.StatusNoContent, h, geta.Doc{})})).Post("/x", nil)
		if res.Status != 500 || res.Header.Get("Set-Cookie") != "" {
			t.Errorf("%s: %d %q", name, res.Status, res.Header.Values("Set-Cookie"))
		}
	}
	// What the schema admits is written.
	h := func(context.Context, *empty) (*out, error) {
		return &out{N: &geta.Cookie[int]{Value: 9}, S: &geta.Cookie[string]{Value: "beef"}, E: &geta.Cookie[string]{Value: "dark"}}, nil
	}
	res := getatest.New(t, one("/x", geta.Route{Post: geta.Op(http.StatusNoContent, h, geta.Doc{})})).Post("/x", nil)
	if got := res.Header.Values("Set-Cookie"); res.Status != 204 || strings.Join(got, "|") != "n=9|s=beef|e=dark" {
		t.Errorf("%d %q", res.Status, got)
	}
}

type cookieDocOut struct {
	Session *geta.Cookie[string]    `cookie:"sid" schema:"minLength=32,maxLength=64"`
	Count   *geta.Cookie[uint8]     `cookie:"count"`
	Since   *geta.Cookie[geta.Date] `cookie:"since"`
	Theme   *geta.Cookie[string]    `cookie:"theme" schema:"enum=light|dark"`
	Body    ok                      `body:"json"`
}

// OpenAPI 3.2 states each cookie in the Set-Cookie schema as a string: its
// property is the line after "name=", the encoded value with its
// attributes (3.2 section 4.21.3), not the Cookie[T] value, which each
// write checks against the field's schema tag. 3.1, which has no schema per
// cookie, states a string.
func TestSetCookieSchemaStatesEachLine(t *testing.T) {
	tbl := one("/c", get(func(context.Context, *empty) (*cookieDocOut, error) { return nil, nil }))
	a32, err := geta.New(tbl, geta.WithOpenAPI(geta.OpenAPI32))
	if err != nil {
		t.Fatal(err)
	}
	sc := at(t, doc(t, a32), "paths", "/c", "get", "responses", "200", "headers", "Set-Cookie")
	want := `{"description":"Sets sid, count, since, theme","explode":true,"schema":{"properties":{` +
		`"count":{"type":"string"},` +
		`"sid":{"type":"string"},` +
		`"since":{"type":"string"},` +
		`"theme":{"type":"string"}},"type":"object"},"style":"simple"}`
	if g := compact(t, sc); g != want {
		t.Errorf("3.2:\n got %s\nwant %s", g, want)
	}
	a31 := accepts(t, tbl)
	sc = at(t, doc(t, a31), "paths", "/c", "get", "responses", "200", "headers", "Set-Cookie")
	if g, w := compact(t, sc), `{"description":"Sets sid, count, since, theme","schema":{"type":"string"}}`; g != w {
		t.Errorf("3.1:\n got %s\nwant %s", g, w)
	}
}
