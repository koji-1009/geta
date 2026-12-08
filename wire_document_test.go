package geta_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/koji-1009/geta"
	"github.com/koji-1009/geta/getatest"
)

// The document states of a parameter or a sealed value what arrives on the
// wire: a cookie as sent, a required list or deepObject as one value at
// least, a path segment as never empty, and a sealed member as its tag.

type wireCookieIn struct {
	Greeting *string           `cookie:"greeting"`
	Path     *geta.JSONPointer `cookie:"path"`
}

type wireCookieOut struct {
	Greeting string `json:"greeting"`
	Path     string `json:"path"`
}

func wireCookieTable() geta.Table {
	return one("/c", get(func(_ context.Context, in *wireCookieIn) (*wireCookieOut, error) {
		out := &wireCookieOut{}
		if in.Greeting != nil {
			out.Greeting = *in.Greeting
		}
		if in.Path != nil {
			out.Path = in.Path.String()
		}
		return out, nil
	}))
}

// A cookie parameter is read as OpenAPI's default style for a cookie, form,
// sends a primitive value: percent-encoded as RFC 6570 encodes it (OpenAPI
// 3.2.0 section 4.12.2.2, appendix D.1; its example sends
// greeting=Hello%2C%20world%21). geta decodes %XX and keeps "+" as itself;
// malformed percent-encoding, or decoded text that is not UTF-8, is a 400
// naming the cookie. The document states a plain schema, of the decoded
// value, and no style, in 3.1 and 3.2 alike.
func TestCookieParametersArePercentDecoded(t *testing.T) {
	a := accepts(t, wireCookieTable())
	for _, c := range []struct{ cookie, greeting, path string }{
		{"greeting=Hello%2C%20world%21; path=%2Fa~1b", "Hello, world!", "/a~1b"},
		{"greeting=a+b%2Bc", "a+b+c", ""},
		{"greeting=Hello, world!; path=/a", "Hello, world!", "/a"},
		{`greeting="%22q%22"`, `"q"`, ""},
		{"greeting=%E6%97%A5", "日", ""},
		{"greeting=", "", ""},
	} {
		rec := do(t, a, "GET", "/c", "Cookie", c.cookie)
		var got wireCookieOut
		if err := json.Unmarshal(rec.Body.Bytes(), &got); rec.Code != 200 || err != nil || got != (wireCookieOut{c.greeting, c.path}) {
			t.Errorf("%s: %d %s %v", c.cookie, rec.Code, rec.Body, err)
		}
	}
	for _, c := range []struct{ cookie, want string }{
		{"greeting=%zz", "cookie greeting: malformed percent-encoding"},
		{"greeting=100%", "cookie greeting: malformed percent-encoding"},
		{"greeting=%2", "cookie greeting: malformed percent-encoding"},
		{"greeting=a%FFb", "cookie greeting: the text is not valid UTF-8"},
		// The pointer is judged decoded: a~2b is no pointer.
		{"path=%2Fa~2b", "cookie path: "},
	} {
		got := violations(t, getatest.New(t, wireCookieTable()).With("Cookie", c.cookie).Get("/c"))
		if len(got) != 1 || !strings.HasPrefix(got[0], c.want) {
			t.Errorf("%s: %v, want %s", c.cookie, got, c.want)
		}
	}
	// Both are judged, and each is named.
	got := violations(t, getatest.New(t, wireCookieTable()).With("Cookie", "greeting=%zz; path=%G0").Get("/c"))
	slices.Sort(got)
	same(t, got, "cookie greeting: malformed percent-encoding", "cookie path: malformed percent-encoding")

	greeting := map[string]any{"type": "string", "maxLength": 4096}
	pointer := map[string]any{"type": "string", "format": "json-pointer", "maxLength": 4096}
	for _, v := range []geta.OpenAPIVersion{geta.OpenAPI31, geta.OpenAPI32} {
		a, err := geta.New(wireCookieTable(), geta.WithOpenAPI(v))
		if err != nil {
			t.Fatal(err)
		}
		want := []any{
			map[string]any{"in": "cookie", "name": "greeting", "required": false, "schema": greeting},
			map[string]any{"in": "cookie", "name": "path", "required": false, "schema": pointer},
		}
		// The GET's If-Match and If-None-Match are documented too; only the
		// cookies are judged here.
		var cookies []any
		for _, p := range at(t, doc(t, a), "paths", "/c", "get", "parameters").([]any) {
			if p.(map[string]any)["in"] == "cookie" {
				cookies = append(cookies, p)
			}
		}
		if g, w := compact(t, cookies), compact(t, want); g != w {
			t.Errorf("%s:\n got %s\nwant %s", v, g, w)
		}
	}
}

var cookieRoundTripValues = []string{
	"a%2Fb", "100%", "a b", "a,b", `q"q`, "a;b", `a\b`, "日本", "a+b", "",
	"b; Path=/evil", "b\r\nSet-Cookie: c=d", "a\tb\x7f\x00", "s3ss10n-T0k3n_ok.~!#$&'()*/:<=>?@[]^`{|}",
}

type cookieSetIn struct {
	I int `query:"i"`
}

type cookieSetOut struct {
	Session *geta.Cookie[string] `cookie:"sid"`
	Body    ok                   `body:"json"`
}

type cookieGetIn struct {
	Session *string `cookie:"sid"`
}

// An envelope's cookie reads back through a cookie parameter as the Value
// the handler set: geta percent-encodes "%" and every byte outside RFC
// 6265's cookie-octet, the inverse of how a cookie parameter is decoded. The
// Set-Cookie value goes back as a browser sends it: name=value, as written.
// The handler's cookie is not changed.
func TestEnvelopeCookiesReadBackAsSet(t *testing.T) {
	set := make([]*geta.Cookie[string], len(cookieRoundTripValues))
	a := accepts(t, geta.Table{Routes: []geta.Entry{
		{Path: "/set", Route: get(func(_ context.Context, in *cookieSetIn) (*cookieSetOut, error) {
			set[in.I] = &geta.Cookie[string]{Value: cookieRoundTripValues[in.I], Path: "/"}
			return &cookieSetOut{Session: set[in.I], Body: ok{true}}, nil
		})},
		{Path: "/get", Route: get(func(_ context.Context, in *cookieGetIn) (*text, error) {
			if in.Session == nil {
				return &text{"<none>"}, nil
			}
			return &text{*in.Session}, nil
		})},
	}})
	for i, v := range cookieRoundTripValues {
		rec := do(t, a, "GET", "/set?i="+itoa(i))
		lines := rec.Header().Values("Set-Cookie")
		if rec.Code != 200 || len(lines) != 1 {
			t.Errorf("%q: %d %q", v, rec.Code, lines)
			continue
		}
		pair, attrs, _ := strings.Cut(lines[0], ";")
		if attrs != " Path=/" {
			t.Errorf("%q: attributes %q", v, attrs)
		}
		if set[i].Value != v {
			t.Errorf("%q: the handler's cookie became %+v", v, set[i])
		}
		rec = do(t, a, "GET", "/get", "Cookie", pair)
		var got text
		if err := json.Unmarshal(rec.Body.Bytes(), &got); rec.Code != 200 || err != nil || got.Text != v {
			t.Errorf("%q: sent %q, read %d %s", v, pair, rec.Code, rec.Body)
		}
	}
}

// A Value of cookie-octets with no "%", such as a session token, is written
// unchanged; any other is percent-encoded byte by byte.
func TestEnvelopeCookieValuesOnTheWire(t *testing.T) {
	type out struct {
		C *geta.Cookie[string] `cookie:"sid"`
	}
	for v, want := range map[string]string{
		"s3ss10n-T0k3n_ok.~!#$&'()*/:<=>?@[]^`{|}": "sid=s3ss10n-T0k3n_ok.~!#$&'()*/:<=>?@[]^`{|}",
		"dGVzdA==":             "sid=dGVzdA==",
		"a+b":                  "sid=a+b",
		"":                     "sid=",
		"100%":                 "sid=100%25",
		"a%2Fb":                "sid=a%252Fb",
		`a b,c;d"e\f`:          "sid=a%20b%2Cc%3Bd%22e%5Cf",
		"\x00\x1f\x7f":         "sid=%00%1F%7F",
		"日":                    "sid=%E6%97%A5",
		"b; Path=/evil":        "sid=b%3B%20Path=/evil",
		"b\r\nSet-Cookie: c=d": "sid=b%0D%0ASet-Cookie:%20c=d",
	} {
		h := func(context.Context, *empty) (*out, error) { return &out{C: &geta.Cookie[string]{Value: v}}, nil }
		res := getatest.New(t, one("/x", geta.Route{Post: geta.Op(http.StatusNoContent, h, geta.Doc{})})).Post("/x", nil)
		if got := res.Header.Values("Set-Cookie"); res.Status != 204 || len(got) != 1 || got[0] != want {
			t.Errorf("%q: %d %q, want %q", v, res.Status, got, want)
		}
	}
}

type wireCookieAnyText struct {
	Mode  string `cookie:"mode" schema:"enum=a b|c;d|é|\"q\\"`
	Lang  string `cookie:"lang" schema:"default=en us;x,examples=a b"`
	Count *int   `cookie:"count"`
}

// Any text is sent percent-encoded, so a cookie's schema is held to nothing
// net/http's cookie syntax forbids: an enum member, a default, or an example
// with a space, a semicolon, a quote, a backslash, or a byte past ASCII is
// declared, documented, and read.
func TestCookieParametersCarryAnyText(t *testing.T) {
	var got *wireCookieAnyText
	tbl := one("/m", get(func(_ context.Context, in *wireCookieAnyText) (*ok, error) {
		got = in
		return &ok{true}, nil
	}))
	c := getatest.New(t, tbl)
	for _, w := range []struct {
		cookie, mode, lang string
		count              int
	}{
		{"mode=a%20b; count=%31%32", "a b", "en us;x", 12},
		{"mode=c%3Bd; lang=fr%3Bca", "c;d", "fr;ca", 0},
		{"mode=%C3%A9", "é", "en us;x", 0},
		{"mode=%22q%5C", `"q\`, "en us;x", 0},
	} {
		res := c.With("Cookie", w.cookie).Get("/m")
		if res.Status != 200 || got.Mode != w.mode || got.Lang != w.lang || (got.Count == nil) != (w.count == 0) || got.Count != nil && *got.Count != w.count {
			t.Errorf("%s: %d %s %+v", w.cookie, res.Status, res.Text(), got)
		}
	}
	params := map[string]string{}
	for _, p := range at(t, doc(t, accepts(t, tbl)), "paths", "/m", "get", "parameters").([]any) {
		params[p.(map[string]any)["name"].(string)] = compact(t, p.(map[string]any)["schema"])
	}
	for name, want := range map[string]string{
		"mode":  `{"enum":["a b","c;d","é","\"q\\"],"type":"string"}`,
		"lang":  `{"default":"en us;x","examples":["a b"],"maxLength":4096,"type":"string"}`,
		"count": `{"format":"int64","type":"integer"}`,
	} {
		if params[name] != want {
			t.Errorf("%s:\n got %s\nwant %s", name, params[name], want)
		}
	}
}

type wireCookieList struct {
	Tags []string `cookie:"tag"`
}

type wireCookieListOpt struct {
	Tags *[]int `cookie:"tag"`
}

// Form style with explode, the default, joins a cookie list's values with
// "&", which is no cookie delimiter (OpenAPI 3.2.0 appendix D.1), so geta
// cannot read what the document would state: a list cookie is refused
// (getavet too, with the same text: TestEnvelopeAndInputFieldRefusals).
func TestCookieListsAreRefused(t *testing.T) {
	rejects(t, one("/x", get(func(context.Context, *wireCookieList) (*ok, error) { return nil, nil })),
		`wireCookieList.Tags: cookie parameter "tag" has unsupported type []string`)
	rejects(t, one("/x", get(func(context.Context, *wireCookieListOpt) (*ok, error) { return nil, nil })),
		`wireCookieListOpt.Tags: cookie parameter "tag" has unsupported type []int`)
}

type wireNeed struct {
	ID string `form:"id"`
}

type wireListForm struct {
	Days  []int        `form:"day"`
	Maybe *[]int       `form:"maybe"`
	Files []geta.File  `form:"file"`
	Extra *[]geta.File `form:"extra"`
}

type wireListIn struct {
	Tags   []string     `query:"tag"`
	More   *[]string    `query:"more"`
	Two    []int        `query:"two" schema:"minItems=2"`
	Codes  []string     `header:"X-Code"`
	Page   deepPage     `query:"page"`
	Filter *deepPage    `query:"filter"`
	Need   wireNeed     `query:"need"`
	Body   wireListForm `body:"multipart"`
}

// An empty list is sent as no value (RFC 6570 section 2.3; a form writes no
// pair for it), and an empty deepObject as no key: geta reads either as
// absent, so a required one is missing. The document says so: a required
// list states minItems 1 unless it declares more, and a required deepObject
// whose members are all optional (a pointer, a default) minProperties 1. A
// list or deepObject that is optional, or one with a required member, needs
// neither.
func TestRequiredListsAndDeepObjectsHoldOneValue(t *testing.T) {
	tbl := one("/l", post(func(context.Context, *wireListIn) (*ok, error) { return &ok{true}, nil }))
	d := doc(t, accepts(t, tbl))
	params := map[string]any{}
	for _, p := range at(t, d, "paths", "/l", "post", "parameters").([]any) {
		params[p.(map[string]any)["name"].(string)] = p.(map[string]any)["schema"]
	}
	props := at(t, d, "paths", "/l", "post", "requestBody", "content", "multipart/form-data", "schema", "properties").(map[string]any)
	for _, c := range []struct {
		name    string
		schema  any
		keyword string
		want    string
	}{
		{"tag", params["tag"], "minItems", "1"},
		{"more", params["more"], "minItems", "null"},
		{"two", params["two"], "minItems", "2"},
		{"X-Code", params["X-Code"], "minItems", "1"},
		{"page", params["page"], "minProperties", "1"},
		{"filter", params["filter"], "minProperties", "null"},
		{"need", params["need"], "minProperties", "null"},
		{"day", props["day"], "minItems", "1"},
		{"maybe", props["maybe"], "minItems", "null"},
		{"file", props["file"], "minItems", "1"},
		{"extra", props["extra"], "minItems", "null"},
	} {
		if g := compact(t, c.schema.(map[string]any)[c.keyword]); g != c.want {
			t.Errorf("%s: %s %s, want %s", c.name, c.keyword, g, c.want)
		}
	}
	if g := compact(t, at(t, params["need"], "required")); g != `["id"]` {
		t.Error("need:", g)
	}

	// With none of them, each required one is missing; one value each, two of
	// two, is taken.
	c := getatest.New(t, tbl)
	got := violations(t, c.Multipart(http.MethodPost, "/l", nil))
	want := []string{
		"query tag: missing required parameter", "query two: missing required parameter",
		"header X-Code: missing required parameter", "query page: missing required parameter",
		"query need: missing required parameter", "body $.day: missing required field", "body $.file: missing required field",
	}
	slices.Sort(got)
	slices.Sort(want)
	same(t, got, want...)
	res := c.With("X-Code", "a").Multipart(http.MethodPost, "/l?tag=a&two=1&two=2&page[size]=1&need[id]=x",
		url.Values{"day": {"1"}}, getatest.FilePart{Field: "file", Filename: "a.txt", ContentType: "text/plain", Content: []byte("a")})
	if res.Status != http.StatusOK {
		t.Fatal(res.Status, res.Text())
	}
}

type wirePathIn struct {
	Name  string           `path:"name"`
	Code  string           `path:"code" schema:"minLength=3"`
	Mode  string           `path:"mode" schema:"enum=a|b"`
	Day   geta.Date        `path:"day"`
	Ptr   geta.JSONPointer `path:"ptr"`
	Token carryToken       `path:"token"`
	N     int              `path:"n"`
}

// A path parameter is one whole segment, and an empty segment matches no
// template, so "" never reaches the operation. A string or text type's
// schema says so with minLength 1, unless it declares a minLength of 1 or
// more, an enum (no member is empty), or a format geta checks that has no
// empty string; a number states nothing more.
func TestPathParametersAreNeverEmpty(t *testing.T) {
	tbl := one("/p/{name}/{code}/{mode}/{day}/{ptr}/{token}/{n}", get(func(context.Context, *wirePathIn) (*ok, error) { return &ok{true}, nil }))
	a := accepts(t, tbl)
	schemas := map[string]any{}
	for _, p := range at(t, doc(t, a), "paths", "/p/{name}/{code}/{mode}/{day}/{ptr}/{token}/{n}", "get", "parameters").([]any) {
		schemas[p.(map[string]any)["name"].(string)] = p.(map[string]any)["schema"]
	}
	for name, want := range map[string]string{
		"name":  `{"maxLength":4096,"minLength":1,"type":"string"}`,
		"code":  `{"maxLength":4096,"minLength":3,"type":"string"}`,
		"mode":  `{"enum":["a","b"],"type":"string"}`,
		"day":   `{"format":"date","type":"string"}`,
		"ptr":   `{"format":"json-pointer","maxLength":4096,"minLength":1,"type":"string"}`,
		"token": `{"maxLength":4096,"minLength":1,"type":"string"}`,
		"n":     `{"format":"int64","type":"integer"}`,
	} {
		if g := compact(t, schemas[name]); g != want {
			t.Errorf("%s: %s, want %s", name, g, want)
		}
	}
	if r := do(t, a, "GET", "/p/x/abc/a/2026-01-01/%2Fa/t/1"); r.Code != http.StatusOK {
		t.Fatal(r.Code, r.Body)
	}
	// The empty JSON Pointer is a pointer, but no segment carries it.
	for _, path := range []string{"/p//abc/a/2026-01-01/%2Fa/t/1", "/p/x/abc/a/2026-01-01//t/1"} {
		if r := do(t, a, "GET", path); r.Code != http.StatusNotFound {
			t.Errorf("%s: %d %s", path, r.Code, r.Body)
		}
	}
}

type wireTagsMaxItems struct {
	Tags []string `query:"tag" schema:"maxItems=0"`
}

type wireCodesMaxItems struct {
	Codes []int `header:"X-Code" schema:"maxItems=0"`
}

type wireDaysForm struct {
	Days []int `form:"day" schema:"maxItems=0"`
}

type wireDaysMaxItems struct {
	Body wireDaysForm `body:"form"`
}

type wireFilesForm struct {
	Files []geta.File `form:"file" schema:"maxItems=0"`
}

type wireFilesMaxItems struct {
	Body wireFilesForm `body:"multipart"`
}

type wireNameMaxLength struct {
	Name string `path:"name" schema:"maxLength=0"`
}

type wireTokenMaxLength struct {
	Token carryToken `path:"name" schema:"maxLength=0"`
}

type wireNameEmptyEnum struct {
	Name string `path:"name" schema:"enum=|a"`
}

type wireOptionalMaxItems struct {
	Tags *[]string `query:"tag" schema:"maxItems=0"`
}

// A bound only a value the wire never carries meets would document an
// operation no request could reach: maxItems 0 on a required list, which
// admits only the empty list, sent as no value; maxLength 0 or an empty enum
// member on a path parameter, which admit only "". geta.New refuses them
// (getavet too, TestWireBoundsMatchGetaNew). An optional list may be left
// out, so maxItems 0 there is the author's to declare.
func TestBoundsNoRequestCanSendAreRefused(t *testing.T) {
	const list = "maxItems 0 admits only the empty list, which is sent as no value; a required list holds at least one"
	const segment = "maxLength 0 admits only the empty string, and no path segment is empty"
	h := func(context.Context, *wireTagsMaxItems) (*ok, error) { return nil, nil }
	rejects(t, one("/x", get(h)), `wireTagsMaxItems.Tags: query parameter "tag": `+list)
	rejects(t, one("/x", get(func(context.Context, *wireCodesMaxItems) (*ok, error) { return nil, nil })),
		`wireCodesMaxItems.Codes: header parameter "X-Code": `+list)
	rejects(t, one("/x", post(func(context.Context, *wireDaysMaxItems) (*ok, error) { return nil, nil })),
		`form field "day": `+list)
	rejects(t, one("/x", post(func(context.Context, *wireFilesMaxItems) (*ok, error) { return nil, nil })),
		`form field "file": `+list)
	rejects(t, one("/x/{name}", get(func(context.Context, *wireNameMaxLength) (*ok, error) { return nil, nil })),
		`wireNameMaxLength.Name: path parameter "name": `+segment)
	rejects(t, one("/x/{name}", get(func(context.Context, *wireTokenMaxLength) (*ok, error) { return nil, nil })),
		`wireTokenMaxLength.Token: path parameter "name": `+segment)
	rejects(t, one("/x/{name}", get(func(context.Context, *wireNameEmptyEnum) (*ok, error) { return nil, nil })),
		`"|a" has an empty member`)
	accepts(t, one("/x", get(func(context.Context, *wireOptionalMaxItems) (*ok, error) { return nil, nil })))
}

// Each oneOf member fixes the discriminator to its tag, so a value matches
// the one member its tag selects, as geta reads it: the discriminator object
// changes no validation outcome (OpenAPI 3.2 section 4.25). That holds in the
// response's and the request's (-Input) components alike, in 3.1 and 3.2;
// the variant's own component states no const, since a value of the variant
// type alone is read without the tag check.
func TestSealedMembersFixTheirTag(t *testing.T) {
	for _, v := range []geta.OpenAPIVersion{geta.OpenAPI31, geta.OpenAPI32} {
		a, err := geta.New(one("/d", geta.Route{Post: geta.Op(http.StatusOK, echoDrawing, geta.Doc{})}), geta.WithUnion(shapes), geta.WithOpenAPI(v))
		if err != nil {
			t.Fatal(err)
		}
		schemas := at(t, doc(t, a), "components", "schemas").(map[string]any)
		for _, side := range []string{"", "-Input"} {
			want := `[{"$ref":"#/components/schemas/circle` + side + `","properties":{"kind":{"const":"circle"}}},` +
				`{"$ref":"#/components/schemas/square` + side + `","properties":{"kind":{"const":"square"}}}]`
			if g := compact(t, at(t, schemas, "shape"+side, "oneOf")); g != want {
				t.Errorf("%s shape%s:\n got %s\nwant %s", v, side, g, want)
			}
			for _, variant := range []string{"circle", "square"} {
				if g := compact(t, at(t, schemas, variant+side, "properties", "kind")); strings.Contains(g, "const") {
					t.Errorf("%s %s%s: %s", v, variant, side, g)
				}
			}
		}
	}
}
