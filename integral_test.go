package geta_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/koji-1009/geta"
	"github.com/koji-1009/geta/getatest"
	"github.com/koji-1009/geta/internal/vet"
)

// An integer is any JSON number whose fractional part is zero, as JSON
// Schema counts one, wherever geta reads one: 1.0, 1e2, 1.5e1, 100e-2, and
// -0 (0, for an unsigned type too), at its exact value, within the Go
// type's range.

type igFilter struct {
	Max *uint `form:"max" schema:"maximum=10"`
}

type igParams struct {
	P uint32    `path:"p"`
	Q int16     `query:"q" schema:"minimum=-5,maximum=500"`
	L []int8    `query:"l" schema:"items.multipleOf=2"`
	E *int64    `query:"e" schema:"enum=7|9007199254740993"`
	H *uint8    `header:"X-H"`
	C *int64    `cookie:"c"`
	D *igFilter `query:"d"`
}

// An integer path value, query parameter, header, cookie, or deepObject
// member takes an integer in any form, held to the type's range and the
// keywords by its value. Text that is no JSON number, and a fraction, are
// "expected integer, got string".
func TestIntegerParametersTakeIntegralNumbers(t *testing.T) {
	c := getatest.New(t, echo[igParams]("/i/{p}"))
	g := got(t, c.With("X-H", "2.55e2").With("Cookie", "c=9.007199254740993e15").Get("/i/4.0e0?q=5e2&l=2.0&l=-4e0&e=7.0&d[max]=1e1"))
	if g != `{"P":4,"Q":500,"L":[2,-4],"E":7,"H":255,"C":9007199254740993,"D":{"Max":10}}` {
		t.Fatal(g)
	}
	g = got(t, c.With("X-H", "-0").With("Cookie", "c=-0.0").Get("/i/-0?q=-0.0e3&l=0e5&e=90071992547409930e-1&d[max]=-0"))
	if g != `{"P":0,"Q":0,"L":[0],"E":9007199254740993,"H":0,"C":0,"D":{"Max":0}}` {
		t.Fatal(g)
	}
	for path, want := range map[string]string{
		"/i/4.5?q=1&l=2":                    "path p: expected integer, got string",
		"/i/1e-1?q=1&l=2":                   "path p: expected integer, got string",
		"/i/4.294967296e9?q=1&l=2":          "path p: 4.294967296e9 is out of range for uint32",
		"/i/1?q=7.5&l=2":                    "query q: expected integer, got string",
		"/i/1?q=5.01e2&l=2":                 "query q: 5.01e2 is greater than maximum 500",
		"/i/1?q=1e1000000000&l=2":           "query q: 1e1000000000 is out of range for int16",
		"/i/1?q=1&l=3.0":                    "query l[0]: 3.0 is not a multiple of 2",
		"/i/1?q=1&l=2&e=9007199254740992.0": "query e: 9007199254740992.0 is not one of 7, 9007199254740993",
		"/i/1?q=1&l=2&d[max]=1.1e1":         "query d[max]: 1.1e1 is greater than maximum 10",
		"/i/1?q=1&l=2&d[max]=-1e0":          "query d[max]: -1e0 is out of range for uint",
	} {
		same(t, violations(t, c.Get(path)), want)
	}
	for _, q := range []string{"007", "+7", "1.", ".5", "0x1", "1e", "1_0", "Infinity", "-"} {
		same(t, violations(t, c.Get("/i/1?l=2&q="+url.QueryEscape(q))), "query q: expected integer, got string")
	}
	same(t, violations(t, c.With("X-H", "2.56e2").Get("/i/1?q=1&l=2")), "header X-H: 2.56e2 is out of range for uint8")
	same(t, violations(t, c.With("X-H", "-1e0").Get("/i/1?q=1&l=2")), "header X-H: -1e0 is out of range for uint8")
	same(t, violations(t, c.With("Cookie", "c=1e1000000000").Get("/i/1?q=1&l=2")), "cookie c: 1e1000000000 is out of range for int64")
	same(t, violations(t, c.With("Cookie", "c=0.5").Get("/i/1?q=1&l=2")), "cookie c: expected integer, got string")
}

type igForm struct {
	N  int8     `form:"n"`
	Ns []uint16 `form:"ns" schema:"maxItems=3"`
	F  float32  `form:"f"`
}

type igFormIn struct {
	geta.Conditional
	Body igForm `body:"form"`
}

type igMultipartIn struct {
	geta.Conditional
	Body igForm `body:"multipart"`
}

// A form's and a multipart body's integer fields are read as parameters
// are.
func TestIntegerFormFieldsTakeIntegralNumbers(t *testing.T) {
	form := getatest.New(t, echoBody[igFormIn]("/f"))
	multi := getatest.New(t, echoBody[igMultipartIn]("/f"))
	for name, send := range map[string]func(url.Values) *getatest.Response{
		"form":      func(v url.Values) *getatest.Response { return form.Form(http.MethodPost, "/f", v) },
		"multipart": func(v url.Values) *getatest.Response { return multi.Multipart(http.MethodPost, "/f", v) },
	} {
		if g := got(t, send(url.Values{"n": {"-1.28e2"}, "ns": {"6.5535e4", "0.0", "-0"}, "f": {"1.5"}})); g != `{"IfMatch":null,"IfNoneMatch":null,"IfModifiedSince":null,"IfUnmodifiedSince":null,"Body":{"N":-128,"Ns":[65535,0,0],"F":1.5}}` {
			t.Fatal(name, g)
		}
		for v, want := range map[string]string{
			"n=1.28e2&ns=1&f=0":      "body $.n: 1.28e2 is out of range for int8",
			"n=0.5&ns=1&f=0":         "body $.n: expected integer, got string",
			"n=1&ns=6.5536e4&f=0":    "body $.ns[0]: 6.5536e4 is out of range for uint16",
			"n=1&ns=1&ns=-1e0&f=1e0": "body $.ns[1]: -1e0 is out of range for uint16",
		} {
			vals, _ := url.ParseQuery(v)
			same(t, violations(t, send(vals)), want)
		}
	}
}

type igInner struct {
	E int64 `json:"e" schema:"enum=1|9007199254740993"`
}

type igBody struct {
	A  int                 `json:"a" schema:"minimum=1"`
	B  *uint8              `json:"b,omitzero"`
	C  []int64             `json:"c" schema:"uniqueItems=true,items.multipleOf=3"`
	M  map[string]int32    `json:"m"`
	N  geta.Nullable[uint] `json:"n,omitzero"`
	In igInner             `json:"in"`
	D  int16               `json:"d" schema:"default=7"`
}

type igBodyIn struct {
	Body igBody `body:"json"`
}

// A JSON body's integers, at any depth (a pointer, a slice element, a map
// value, a Nullable, a nested struct), take an integer in any form, at its
// exact value, held to the keywords by it.
func TestIntegerBodyMembersTakeIntegralNumbers(t *testing.T) {
	var in igBody
	c := getatest.New(t, one("/b", post(func(_ context.Context, b *igBodyIn) (*ok, error) {
		in = b.Body
		return &ok{true}, nil
	})))
	res := c.Post("/b", `{"a":1.0,"b":2.55e2,"c":[3.0,-6e0,9007199254740993e0],"m":{"k":-2.147483648e9},"n":-0,"in":{"e":9.007199254740993e15}}`)
	if res.Status != 200 {
		t.Fatal(res.Status, res.Text())
	}
	n, _ := in.N.Get()
	if in.A != 1 || *in.B != 255 || len(in.C) != 3 || in.C[1] != -6 || in.C[2] != 9007199254740993 || in.M["k"] != -2147483648 ||
		n != 0 || in.N.IsNull() || in.In.E != 9007199254740993 || in.D != 7 {
		t.Fatalf("%+v", in)
	}
	const rest = `"c":[],"m":{},"in":{"e":1}`
	for body, want := range map[string]string{
		`{"a":0.0,` + rest + `}`:                                                    "body $.a: 0.0 is less than minimum 1",
		`{"a":1.5,` + rest + `}`:                                                    "body $.a: expected integer, got number",
		`{"a":1e-1,` + rest + `}`:                                                   "body $.a: expected integer, got number",
		`{"a":1,"b":2.56e2,` + rest + `}`:                                           "body $.b: 2.56e2 is out of range for uint8",
		`{"a":1,"c":[3,3.0],"m":{},"in":{"e":1}}`:                                   "body $.c: array items at [0] and [1] are equal (uniqueItems)",
		`{"a":1,"c":[4.0],"m":{},"in":{"e":1}}`:                                     "body $.c[0]: 4.0 is not a multiple of 3",
		`{"a":1,"c":[],"m":{"k":2.147483648e9},"in":{"e":1}}`:                       "body $.m.k: 2.147483648e9 is out of range for int32",
		`{"a":1,"n":-1e0,` + rest + `}`:                                             "body $.n: -1e0 is out of range for uint",
		`{"a":1,"c":[],"m":{},"in":{"e":9007199254740992.0}}`:                       "body $.in.e: 9007199254740992.0 is not one of 1, 9007199254740993",
		`{"a":1,"d":3.2768e4,` + rest + `}`:                                         "body $.d: 3.2768e4 is out of range for int16",
		`{"a":1e1000000000,` + rest + `}`:                                           "body $.a: 1e1000000000 is out of range for int",
		`{"a":1,"c":[1e-1000000000],"m":{},"in":{"e":1}}`:                           "body $.c[0]: expected integer, got number",
		`{"a":1,"c":[],"m":{},"in":{"e":1},"n":` + strings.Repeat("9", 300) + `.0}`: "body $.n: " + strings.Repeat("9", 128) + "… is out of range for uint",
	} {
		same(t, violations(t, c.Post("/b", body)), want)
	}
}

type igOwn struct {
	N rqOwnNum `json:"n"`
}

type igOwnIn struct {
	Body igOwn `body:"json"`
}

// A type with its own JSON methods declared integer is checked as an integer
// is, and reads the number itself as sent.
func TestADeclaredIntegerTakesIntegralNumbers(t *testing.T) {
	var n rqOwnNum
	c := getatest.New(t, one("/o", post(func(_ context.Context, in *igOwnIn) (*ok, error) {
		n = in.Body.N
		return &ok{true}, nil
	})), geta.WithSchema[rqOwnNum]("integer", "minimum=0,maximum=100"))
	for _, sent := range []string{"1.0e1", "-0", "100.000", "1e2"} {
		if res := c.Post("/o", `{"n":`+sent+`}`); res.Status != 200 || n.v != sent {
			t.Fatal(sent, res.Status, res.Text(), n.v)
		}
	}
	for sent, want := range map[string]string{
		"1.5":    "body $.n: expected integer, got number",
		"1.01e2": "body $.n: 1.01e2 is greater than maximum 100",
		"-1e0":   "body $.n: -1e0 is less than minimum 0",
		"1e400":  "body $.n: 1e400 is greater than maximum 100",
	} {
		same(t, violations(t, c.Post("/o", `{"n":`+sent+`}`)), want)
	}
}

// The document gives a default, an example, and an enum member as written,
// so an integer's are integer literals, though a request may send 2e1 for
// 20; -0 is 0, which an unsigned type holds. getavet gives the same verdict
// (CheckSchemaTag).
func TestAnIntegersDeclaredValuesAreIntegerLiterals(t *testing.T) {
	for _, c := range []struct{ tag, kind, want string }{
		{"default=2e1", "int", `default "2e1": expected integer, got string`},
		{"examples=1|2.0", "int8", `example "2.0": expected integer, got string`},
		{"enum=1.0", "uint", `member "1.0" is not an integer literal`},
	} {
		if err := vet.CheckSchemaTag(c.tag, c.kind); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s on %s: %v; want %q", c.tag, c.kind, err, c.want)
		}
	}
	for _, c := range []struct{ tag, kind string }{
		{"default=-0", "uint"}, {"default=20,examples=-0|7", "uint8"}, {"enum=-0|1", "uint16"},
	} {
		if err := vet.CheckSchemaTag(c.tag, c.kind); err != nil {
			t.Errorf("%s on %s: %v", c.tag, c.kind, err)
		}
	}
}

type igOut struct {
	N int8    `json:"n"`
	U uint64  `json:"u"`
	L []int16 `json:"l"`
}

// App.Conforms holds a response's integers, a typed header's, and a
// problem's status and omitted, as a JSON Schema validator does: an integer
// in any form is an integer.
func TestConformsTakesIntegralNumbers(t *testing.T) {
	h := func(context.Context, *empty) (*igOut, error) { return &igOut{}, nil }
	m := geta.Use(noop).Answers(http.StatusTooManyRequests, "Limited").
		Header(http.StatusTooManyRequests, "X-Retry", "", geta.HeaderOf[uint32]("maximum=3600"))
	a := accepts(t, withRoot(one("/o", geta.Route{Get: geta.Op(http.StatusOK, h, geta.Doc{Failures: []geta.Failure{
		geta.OnAsProblem(http.StatusConflict, "", func(*quotaError) countProblem { return countProblem{} }),
	}})}), m))
	x := geta.Match{Template: "/o", Method: http.MethodGet}
	check := func(status int, header http.Header, body, want string) {
		t.Helper()
		err := a.Conforms(x, status, header, []byte(body))
		switch {
		case want == "" && err != nil:
			t.Errorf("%d %v %s: %v", status, header, body, err)
		case want != "" && (err == nil || !strings.Contains(err.Error(), want)):
			t.Errorf("%d %v %s: %v; want %q", status, header, body, err, want)
		}
	}
	for body, want := range map[string]string{
		`{"n":-1.28e2,"u":1.8446744073709551615e19,"l":[1.0,-0,3e0]}`: "",
		`{"n":1.5,"u":0,"l":[]}`:           "$.n: expected integer, got number",
		`{"n":1.28e2,"u":0,"l":[]}`:        "$.n: 1.28e2 is out of range for int8",
		`{"n":0,"u":-1e0,"l":[]}`:          "$.u: -1e0 is out of range for uint64",
		`{"n":0,"u":0,"l":[1e1000000000]}`: "$.l[0]: 1e1000000000 is out of range for int16",
	} {
		check(http.StatusOK, nil, body, want)
	}
	for v, want := range map[string]string{
		"3.6e3": "", "-0": "", "1.0": "",
		"3.601e3":       "3.601e3 is greater than maximum 3600",
		"1.5":           "expected integer, got string",
		"4.294967296e9": "4.294967296e9 is out of range for uint32",
	} {
		check(http.StatusTooManyRequests, http.Header{"X-Retry": {v}}, "", want)
	}
	const head = `{"type":"about:blank","title":"t","n":1`
	for body, want := range map[string]string{
		head + `,"status":409.0}`:                              "",
		head + `,"status":4.09e2,"omitted":1.0e1,"errors":[]}`: "",
		head + `,"status":409.5}`:                              "$.status: expected integer, got number",
		head + `,"status":409,"omitted":0.5}`:                  "$.omitted: expected integer, got number",
		head + `,"status":409,"omitted":0.0}`:                  "$.omitted: 0.0 is less than minimum 1",
	} {
		check(http.StatusConflict, nil, body, want)
	}
}
