package geta_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/koji-1009/geta"
	"github.com/koji-1009/geta/getatest"
	"github.com/koji-1009/geta/internal/vet"
)

// echo answers with whatever it was given, formatted.
type echoed struct {
	Got string `json:"got"`
}

// echo answers GET alone: a write's input embeds geta.Conditional, which
// echo's inputs do not.
func echo[In any](path string) geta.Table {
	h := func(ctx context.Context, in *In) (*echoed, error) {
		b, err := json.Marshal(in)
		return &echoed{Got: string(b)}, err
	}
	return one(path, geta.Route{Get: geta.Op(http.StatusOK, h, geta.Doc{})})
}

// echoBody is echo for an input with a body, which a GET does not take: it
// answers POST alone, its input embedding geta.Conditional, which the
// handler checks.
func echoBody[In any, P interface {
	*In
	Check(string, time.Time) error
}](path string) geta.Table {
	h := func(ctx context.Context, in *In) (*echoed, error) {
		if err := P(in).Check("", time.Time{}); err != nil {
			return nil, err
		}
		b, err := json.Marshal(in)
		return &echoed{Got: string(b)}, err
	}
	return one(path, geta.Route{Post: geta.Op(http.StatusOK, h, geta.Doc{})})
}

func got(t *testing.T, res *getatest.Response) string {
	t.Helper()
	if res.Status != 200 {
		t.Fatalf("%d %s", res.Status, res.Body)
	}
	return res.JSON[echoed]().Got
}

func violations(t *testing.T, res *getatest.Response) []string {
	t.Helper()
	if res.Status != 400 {
		t.Fatalf("want 400, got %d %s", res.Status, res.Body)
	}
	var out []string
	for _, v := range res.Problem().Errors {
		out = append(out, v.In+" "+v.Path+": "+v.Message)
	}
	return out
}

func same(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

type queryIn struct {
	Limit  *int      `query:"limit" schema:"minimum=1,maximum=100"`
	Q      string    `query:"q"`
	Tags   *[]string `query:"tag" schema:"maxItems=2"`
	Strict *bool     `query:"strict"`
	Ratio  *float64  `query:"ratio"`
}

func TestQueryBinding(t *testing.T) {
	c := getatest.New(t, echo[queryIn]("/x"))
	if g := got(t, c.Get("/x?q=hi&limit=5&tag=a&tag=b&strict=true&ratio=0.5")); g != `{"Limit":5,"Q":"hi","Tags":["a","b"],"Strict":true,"Ratio":0.5}` {
		t.Fatalf("%s", g)
	}
	if g := got(t, c.Get("/x?q=hi")); g != `{"Limit":null,"Q":"hi","Tags":null,"Strict":null,"Ratio":null}` {
		t.Fatalf("%s", g)
	}
	same(t, violations(t, c.Get("/x")), "query q: missing required parameter")
	same(t, violations(t, c.Get("/x?q=a&limit=0")), "query limit: 0 is less than minimum 1")
	same(t, violations(t, c.Get("/x?q=a&limit=x")), "query limit: expected integer, got string")
	same(t, violations(t, c.Get("/x?q=a&limit=1.5")), "query limit: expected integer, got string")
	// 1.0 has no fractional part: an integer, as JSON Schema counts one.
	if g := got(t, c.Get("/x?q=hi&limit=1.0")); g != `{"Limit":1,"Q":"hi","Tags":null,"Strict":null,"Ratio":null}` {
		t.Fatalf("%s", g)
	}
	same(t, violations(t, c.Get("/x?q=a&q=b")), "query q: given 2 times, but takes one value")
	same(t, violations(t, c.Get("/x?q=a&tag=1&tag=2&tag=3")), "query tag: array length 3 exceeds maxItems 2")
	same(t, violations(t, c.Get("/x?q=a&strict=yes")), "query strict: expected boolean, got string")
	same(t, violations(t, c.Get("/x?q=a&ratio=NaN")), "query ratio: expected number, got string")
	// Every violation is reported at once.
	same(t, violations(t, c.Get("/x?limit=500&strict=1")),
		"query limit: 500 is greater than maximum 100",
		"query q: missing required parameter",
		"query strict: expected boolean, got string")
	if res := c.Get("/x?q=%zz"); res.Status != 400 || res.Problem().Detail != "the query string is malformed" {
		t.Fatalf("%d %s", res.Status, res.Body)
	}
}

type headerIn struct {
	Request uuid.UUID  `header:"x-request-id"`
	Since   *time.Time `header:"If-Modified-Since-Iso"`
	Session *string    `cookie:"sid"`
}

func TestHeaderAndCookieBinding(t *testing.T) {
	c := getatest.New(t, echo[headerIn]("/x"))
	id := "123e4567-e89b-12d3-a456-426614174000"
	g := got(t, c.With("X-Request-Id", id).With("Cookie", "a=1; sid=s1; sid=s2").Get("/x"))
	if g != `{"Request":"`+id+`","Since":null,"Session":"s1"}` {
		t.Fatalf("%s", g)
	}
	same(t, violations(t, c.Get("/x")), "header x-request-id: missing required parameter")
	same(t, violations(t, c.With("X-Request-Id", "nope").Get("/x")), `header x-request-id: "nope" is not a valid uuid`)
	same(t, violations(t, c.With("X-Request-Id", id).With("If-Modified-Since-Iso", "yesterday").Get("/x")),
		`header If-Modified-Since-Iso: "yesterday" is not a valid date-time`)
}

// level is an application type with its own text form: the parsing lives in
// one place, UnmarshalText.
type level int

func (l level) MarshalText() ([]byte, error) { return []byte([]string{"low", "high"}[l]), nil }
func (l *level) UnmarshalText(b []byte) error {
	switch string(b) {
	case "low":
		*l = 0
	case "high":
		*l = 1
	default:
		return fmt.Errorf("bad level")
	}
	return nil
}

type pathIn struct {
	ID    uuid.UUID `path:"id"`
	Level level     `path:"level"`
}

func TestPathBindingWithTextTypes(t *testing.T) {
	c := getatest.New(t, echo[pathIn]("/things/{id}/{level}"))
	got(t, c.Get("/things/123e4567-e89b-12d3-a456-426614174000/high"))
	same(t, violations(t, c.Get("/things/123e4567-e89b-12d3-a456-426614174000/mid")), `path level: "mid" is not a valid level`)
	same(t, violations(t, c.Get("/things/x/low")), `path id: "x" is not a valid uuid`)
}

type item struct {
	Name  string `json:"name" schema:"minLength=1"`
	Price int    `json:"price" schema:"minimum=0"`
}

type bodyIn struct {
	Body item `body:"json"`
}

type optionalBodyIn struct {
	Body *item `body:"json"`
}

// writeBodyIn and writeOptionalBodyIn are bodyIn and optionalBodyIn as a
// write's input: it embeds geta.Conditional.
type writeBodyIn struct {
	geta.Conditional
	Body item `body:"json"`
}

type writeOptionalBodyIn struct {
	geta.Conditional
	Body *item `body:"json"`
}

func TestBodyBinding(t *testing.T) {
	c := getatest.New(t, echoBody[writeBodyIn]("/x"))
	got(t, c.Post("/x", `{"name":"a","price":1}`))
	same(t, violations(t, c.Post("/x", "")), "body $: missing required request body")
	same(t, violations(t, c.Post("/x", `{"name":"","price":-1}`)),
		"body $.name: string length 0 is shorter than minLength 1",
		"body $.price: -1 is less than minimum 0")
	same(t, violations(t, c.Post("/x", `{"name":"a","price":1,"extra":true}`)), "body $.extra: unknown member")
	same(t, violations(t, c.Post("/x", `{"name":"a","price":1,"name":"b"}`)), "body $.name: duplicate object key")
	same(t, violations(t, c.Post("/x", `{"name":"a"`)), "body $: unexpected end of JSON input")
	same(t, violations(t, c.Post("/x", `nope`)), "body $: malformed JSON at byte 1: invalid character 'o' in literal null (expecting 'u')")
	got(t, c.With("Content-Type", "application/json; charset=utf-8").Post("/x", `{"name":"a","price":1}`))
	// Another JSON media type is another format: the body takes only its own.
	if res := c.With("Content-Type", "application/merge-patch+json").Post("/x", `{"name":"a","price":1}`); res.Status != http.StatusUnsupportedMediaType {
		t.Fatal(res.Status, res.Text())
	}

	o := getatest.New(t, echoBody[writeOptionalBodyIn]("/x"))
	if g := got(t, o.Post("/x", "")); g != `{"IfMatch":null,"IfNoneMatch":null,"IfModifiedSince":null,"IfUnmodifiedSince":null,"Body":null}` {
		t.Fatalf("%s", g)
	}
}

type vendorBodyIn struct {
	geta.Conditional
	Body item `body:"json" mediatype:"application/vnd.x+json"`
}

type plainPatchIn struct {
	geta.Conditional
	Body item `body:"json" mediatype:"application/json"`
}

// A JSON body is taken as one media type: application/json, or on PATCH
// application/merge-patch+json (RFC 5789 §2, RFC 7396), or the one its
// mediatype tag declares. Another is a 415 naming it, and the document's
// content key is it.
func TestABodyTakesItsOneMediaType(t *testing.T) {
	patch := func(h func(context.Context, *writeBodyIn) (*item, error)) geta.Route {
		return geta.Route{Patch: geta.Op(http.StatusOK, h, geta.Doc{})}
	}
	echo := func(_ context.Context, in *writeBodyIn) (*item, error) { return &in.Body, in.Check("", time.Time{}) }
	vendor := func(_ context.Context, in *vendorBodyIn) (*item, error) { return &in.Body, in.Check("", time.Time{}) }
	plain := func(_ context.Context, in *plainPatchIn) (*item, error) { return &in.Body, in.Check("", time.Time{}) }
	tbl := geta.Table{Routes: []geta.Entry{
		{Path: "/p", Route: patch(echo)},
		{Path: "/v", Route: geta.Route{Post: geta.Op(http.StatusOK, vendor, geta.Doc{})}},
		{Path: "/j", Route: geta.Route{Patch: geta.Op(http.StatusOK, plain, geta.Doc{})}},
	}}
	c := getatest.New(t, tbl)
	const body = `{"name":"a","price":1}`
	for _, tc := range []struct {
		method, path, ct string
		status           int
		accept           string
	}{
		{http.MethodPatch, "/p", "application/merge-patch+json", 200, ""},
		{http.MethodPatch, "/p", "application/json", 415, "application/merge-patch+json"},
		{http.MethodPost, "/v", "application/vnd.x+json; v=2", 200, ""},
		{http.MethodPost, "/v", "application/json", 415, "application/vnd.x+json"},
		{http.MethodPatch, "/j", "application/json", 200, ""},
		{http.MethodPatch, "/j", "application/merge-patch+json", 415, "application/json"},
	} {
		res := c.Content(tc.method, tc.path, tc.ct, []byte(body))
		if res.Status != tc.status || res.Header.Get("Accept") != tc.accept {
			t.Errorf("%s %s %s: %d Accept %q", tc.method, tc.path, tc.ct, res.Status, res.Header.Get("Accept"))
		}
		if tc.method == http.MethodPatch && tc.status == 415 && res.Header.Get("Accept-Patch") != tc.accept {
			t.Errorf("%s %s: Accept-Patch %q", tc.path, tc.ct, res.Header.Get("Accept-Patch"))
		}
	}
	m := doc(t, c.App())
	for path, want := range map[string]string{"/p": "patch", "/v": "post", "/j": "patch"} {
		content := at(t, m, "paths", path, want, "requestBody", "content").(map[string]any)
		if len(content) != 1 {
			t.Errorf("%s: %v", path, content)
		}
	}
	at(t, m, "paths", "/p", "patch", "requestBody", "content", "application/merge-patch+json")
	at(t, m, "paths", "/v", "post", "requestBody", "content", "application/vnd.x+json")
	at(t, m, "paths", "/j", "patch", "requestBody", "content", "application/json")
}

// A mediatype tag names one JSON media type, canonical and without
// parameters, and goes only on a body:"json" field.
func TestMediaTypeTagMistakes(t *testing.T) {
	rejects(t, posting[struct {
		Body item `body:"json" mediatype:"text/plain"`
	}](), `mediatype "text/plain" is not JSON`)
	rejects(t, posting[struct {
		Body item `body:"json" mediatype:"application/vnd.x+json; v=2"`
	}](), "has parameters")
	rejects(t, posting[struct {
		Body item `body:"json" mediatype:"Application/JSON"`
	}](), "is not canonical")
	rejects(t, posting[struct {
		Body struct {
			A string `form:"a"`
		} `body:"form" mediatype:"application/json"`
	}](), `a mediatype tag goes only with body:"json"`)
	rejects(t, posting[struct {
		Q string `query:"q" mediatype:"application/json"`
	}](), `a mediatype tag goes only with body:"json"`)
}

func TestBodyLimitIs413AtTheExactBoundary(t *testing.T) {
	limits := geta.DefaultLimits
	limits.MaxBodyBytes = 64
	app, err := geta.New(echoBody[writeBodyIn]("/x"), geta.WithLimits(limits))
	if err != nil {
		t.Fatal(err)
	}
	c := getatest.Serve(t, app)
	body := func(n int) string {
		s := `{"name":"","price":1}`
		return strings.Replace(s, `""`, `"`+strings.Repeat("a", n-len(s))+`"`, 1)
	}
	if b := body(64); len(b) != 64 {
		t.Fatal(len(b))
	}
	got(t, c.Post("/x", body(64)))
	res := c.Post("/x", body(65))
	if res.Status != 413 || !strings.Contains(res.Problem().Detail, "exceeds 64 bytes") {
		t.Fatalf("%d %s", res.Status, res.Body)
	}
}

type limitFormIn struct {
	geta.Conditional
	Body struct {
		Name string `form:"name"`
	} `body:"form"`
}

type limitRawIn struct {
	geta.Conditional
	Body []byte `body:"text/plain"`
}

// MaxBodyBytes holds at its bound for every encoding, the body's length
// declared or not: a body of 64 bytes is read, one of 65 is a 413.
func TestBodyLimitHoldsAtTheBoundForEveryBody(t *testing.T) {
	limits := geta.DefaultLimits
	limits.MaxBodyBytes = 64
	tbl := geta.Table{Routes: []geta.Entry{
		{Path: "/j", Route: post(checkedOK[writeBodyIn])},
		{Path: "/f", Route: post(checkedOK[limitFormIn])},
		{Path: "/r", Route: post(checkedOK[limitRawIn])},
	}}
	app, err := geta.New(tbl, geta.WithLimits(limits))
	if err != nil {
		t.Fatal(err)
	}
	of := map[string]func(n int) string{
		"/j": func(n int) string {
			s := `{"name":"","price":1}`
			return strings.Replace(s, `""`, `"`+strings.Repeat("a", n-len(s))+`"`, 1)
		},
		"/f": func(n int) string { return "name=" + strings.Repeat("a", n-len("name=")) },
		"/r": func(n int) string { return strings.Repeat("a", n) },
	}
	ct := map[string]string{"/j": "application/json", "/f": "application/x-www-form-urlencoded", "/r": "text/plain"}
	for path, body := range of {
		for _, declared := range []bool{true, false} {
			for n, want := range map[int]int{64: 200, 65: 413} {
				req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body(n)))
				req.Header.Set("Content-Type", ct[path])
				if !declared {
					req.Body = io.NopCloser(strings.NewReader(body(n)))
					req.ContentLength = -1
				}
				rec := httptest.NewRecorder()
				app.ServeHTTP(rec, req)
				if rec.Code != want {
					t.Errorf("%s, %d bytes, length declared %v: %d %s", path, n, declared, rec.Code, rec.Body)
				}
			}
		}
	}
}

// A Limits built field by field leaves the caps it does not name zero; New
// refuses each rather than serve an app that refuses every body.
func TestWithLimitsRefusesAZeroCap(t *testing.T) {
	_, err := geta.New(echoBody[writeBodyIn]("/x"), geta.WithLimits(geta.Limits{MaxBodyBytes: 64 << 10}))
	if err == nil {
		t.Fatal("New accepted Limits with zero caps")
	}
	for _, f := range []string{"MaxStringLength is 0", "MaxItems is 0", "MaxDepth is 0"} {
		if !strings.Contains(err.Error(), f) {
			t.Errorf("%v: no %q", err, f)
		}
	}
	if strings.Contains(err.Error(), "MaxBodyBytes") || strings.Contains(err.Error(), "MaxResponseBuffer") {
		t.Errorf("%v", err)
	}
	lim := geta.DefaultLimits
	lim.MaxBodyBytes = -1
	if _, err := geta.New(echoBody[writeBodyIn]("/x"), geta.WithLimits(lim)); err == nil || !strings.Contains(err.Error(), "MaxBodyBytes is -1") {
		t.Errorf("%v", err)
	}
	lim = geta.DefaultLimits
	lim.MaxMultipartMemory, lim.MaxResponseBuffer = 0, 0
	if _, err := geta.New(echoBody[writeBodyIn]("/x"), geta.WithLimits(lim)); err != nil {
		t.Error(err)
	}
}

// An envelope carries headers and cookies beside its body.
type created struct {
	Location string               `header:"Location"`
	Version  *int                 `header:"X-Version"`
	Session  *geta.Cookie[string] `cookie:"sid"`
	Theme    *geta.Cookie[string] `cookie:"theme"`
	Body     item                 `body:"json"`
}

func TestEnvelope(t *testing.T) {
	h := func(ctx context.Context, in *write) (*created, error) {
		if err := in.Check("", time.Time{}); err != nil {
			return nil, err
		}
		sid := &geta.Cookie[string]{Value: "abc", Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: 3600}
		return &created{Location: "/items/1", Session: sid, Body: item{Name: "a", Price: 1}}, nil
	}
	c := getatest.New(t, one("/x", geta.Route{Post: geta.Op(http.StatusCreated, h, geta.Doc{})}))
	res := c.Post("/x", nil)
	if res.Status != 201 || res.Header.Get("Location") != "/items/1" || res.Header.Get("X-Version") != "" {
		t.Fatalf("%d %v", res.Status, res.Header)
	}
	if sc := res.Header.Values("Set-Cookie"); len(sc) != 1 || sc[0] != "sid=abc; Path=/; Max-Age=3600; HttpOnly; SameSite=Lax" {
		t.Fatalf("%q", sc)
	}
	if res.Text() != `{"name":"a","price":1}` {
		t.Fatalf("%s", res.Body)
	}
}

// A cookie net/http's Cookie.Valid refuses, once its Value is
// percent-encoded, is never written: the response is a 500, so no attribute
// can be smuggled into the header. Nor is a Value that is not UTF-8, which a
// cookie parameter would refuse on every request.
func TestInvalidCookieIsADefect(t *testing.T) {
	type out struct {
		C *geta.Cookie[string] `cookie:"sid"`
	}
	for _, ck := range []*geta.Cookie[string]{
		{Value: "a\xffb"},
		{Value: "v", Domain: "x;y"},
		{Value: "v", Path: "/x\r\n"},
		{Value: "v", Partitioned: true},
	} {
		h := func(ctx context.Context, in *write) (*out, error) {
			if err := in.Check("", time.Time{}); err != nil {
				return nil, err
			}
			return &out{C: ck}, nil
		}
		res := getatest.New(t, one("/x", geta.Route{Post: geta.Op(http.StatusNoContent, h, geta.Doc{})})).Post("/x", nil)
		if res.Status != 500 || res.Header.Get("Set-Cookie") != "" {
			t.Errorf("%+v: %d %q", ck, res.Status, res.Header.Values("Set-Cookie"))
		}
	}
}

func TestRejectsInvalidCookieField(t *testing.T) {
	type badName struct {
		C *geta.Cookie[string] `cookie:"a b"`
	}
	rejects(t, one("/x", get(func(context.Context, *empty) (*badName, error) { return nil, nil })), `"a b" is not a valid cookie name`)
	type notPointer struct {
		C geta.Cookie[string] `cookie:"sid"`
	}
	rejects(t, one("/x", get(func(context.Context, *empty) (*notPointer, error) { return nil, nil })),
		"notPointer.C: a cookie field has type *geta.Cookie[T], T a cookie parameter's type, not geta.Cookie[string]")
	type sliceValue struct {
		C *geta.Cookie[[]string] `cookie:"sid"`
	}
	rejects(t, one("/x", get(func(context.Context, *empty) (*sliceValue, error) { return nil, nil })),
		`sliceValue.C: cookie "sid" has unsupported type []string`)
	type pointerValue struct {
		C *geta.Cookie[*string] `cookie:"sid"`
	}
	rejects(t, one("/x", get(func(context.Context, *empty) (*pointerValue, error) { return nil, nil })),
		"pointerValue.C: type *string has no JSON form geta can derive (ptr)")
	type withDefault struct {
		C *geta.Cookie[string] `cookie:"sid" schema:"default=a"`
	}
	rejects(t, one("/x", get(func(context.Context, *empty) (*withDefault, error) { return nil, nil })),
		"withDefault.C: an output cookie takes no default")
	type badTag struct {
		C *geta.Cookie[int] `cookie:"sid" schema:"minLength=1"`
	}
	rejects(t, one("/x", get(func(context.Context, *empty) (*badTag, error) { return nil, nil })),
		"badTag.C: schema keyword minLength applies to string, not integer")
}

// An envelope's cookie field is a *geta.Cookie[T]; a *http.Cookie, whose
// Value is untyped text, is refused, and the message names the type to use.
func TestHTTPCookieFieldIsRefused(t *testing.T) {
	type out struct {
		C *http.Cookie `cookie:"sid"`
	}
	rejects(t, one("/x", get(func(context.Context, *empty) (*out, error) { return nil, nil })),
		"out.C: a cookie field has type *geta.Cookie[T], T a cookie parameter's type, not *http.Cookie")
}

// Every attribute set on a geta.Cookie is written; a MaxAge below zero
// removes the cookie, with an empty value.
func TestCookieAttributesRender(t *testing.T) {
	type out struct {
		C *geta.Cookie[string] `cookie:"sid" schema:"minLength=3"`
	}
	exp := time.Date(2021, 6, 9, 10, 18, 14, 0, time.UTC)
	for _, c := range []struct {
		ck   *geta.Cookie[string]
		want string
	}{
		{&geta.Cookie[string]{Value: "abc", MaxAge: 3600, Expires: exp, Domain: "example.com",
			Path: "/app", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode},
			"sid=abc; Path=/app; Domain=example.com; Expires=Wed, 09 Jun 2021 10:18:14 GMT; Max-Age=3600; HttpOnly; Secure; SameSite=Strict"},
		{&geta.Cookie[string]{Value: "abc", Path: "/", Secure: true, SameSite: http.SameSiteNoneMode, Partitioned: true},
			"sid=abc; Path=/; Secure; SameSite=None; Partitioned"},
		{&geta.Cookie[string]{Value: "abc", SameSite: http.SameSiteLaxMode},
			"sid=abc; SameSite=Lax"},
		// The removal's empty value is not held to minLength.
		{&geta.Cookie[string]{Path: "/", MaxAge: -1}, "sid=; Path=/; Max-Age=0"},
		{&geta.Cookie[string]{Value: "ignored", Path: "/", MaxAge: -1}, "sid=; Path=/; Max-Age=0"},
	} {
		h := func(ctx context.Context, in *write) (*out, error) {
			if err := in.Check("", time.Time{}); err != nil {
				return nil, err
			}
			return &out{C: c.ck}, nil
		}
		res := getatest.New(t, one("/x", geta.Route{Post: geta.Op(http.StatusNoContent, h, geta.Doc{})})).Post("/x", nil)
		if got := res.Header.Values("Set-Cookie"); res.Status != 204 || len(got) != 1 || got[0] != c.want {
			t.Errorf("%+v: %d %q, want %q", c.ck, res.Status, got, c.want)
		}
	}
}

// An input's untagged embedded pointer is refused, exported or not: binding
// its fields would allocate it, and a skipped one would leave its tags
// unread and the document without its parameters.
func TestRejectsEmbeddedPointerInInput(t *testing.T) {
	type hidden struct {
		*vetAuth
	}
	rejects(t, one("/x", get(func(context.Context, *hidden) (*ok, error) { return nil, nil })),
		"hidden.vetAuth", "embedded pointer types are not supported in an input; embed geta_test.vetAuth")
	type shown struct {
		*VetPaging
	}
	rejects(t, one("/x", get(func(context.Context, *shown) (*ok, error) { return nil, nil })),
		"shown.VetPaging", "embedded pointer types are not supported in an input; embed geta_test.VetPaging")
	// A tagged one is a parameter like any other.
	type tagged struct {
		*VetToken `header:"X-Token"`
	}
	accepts(t, one("/x", get(func(context.Context, *tagged) (*ok, error) { return nil, nil })))
}

// An input's untagged embedded text type has no fields to bind; it is
// refused, exported or not, rather than skipped.
func TestRejectsEmbeddedTextTypeInInput(t *testing.T) {
	type exported struct {
		time.Time
		ID string `query:"id"`
	}
	rejects(t, one("/x", get(func(context.Context, *exported) (*ok, error) { return nil, nil })),
		"exported.Time: embedded time.Time is a text type with no fields; tag it path, query, header, or cookie")
	type hidden struct {
		stampText
	}
	rejects(t, one("/x", get(func(context.Context, *hidden) (*ok, error) { return nil, nil })),
		"hidden.stampText: embedded geta_test.stampText is a text type with no fields")
	// Tagged, it is a parameter.
	type tagged struct {
		time.Time `query:"at"`
	}
	accepts(t, one("/x", get(func(context.Context, *tagged) (*ok, error) { return nil, nil })))
}

// net/http reads no cookie under a name that is not a token, so an input's
// cookie name is checked as an output's is.
func TestRejectsInvalidInputCookieName(t *testing.T) {
	type in struct {
		S string `cookie:"a b"`
	}
	rejects(t, one("/x", get(func(context.Context, *in) (*ok, error) { return nil, nil })), `in.S: "a b" is not a valid cookie name`)
	type fine struct {
		S string `cookie:"a_b"`
	}
	accepts(t, one("/x", get(func(context.Context, *fine) (*ok, error) { return nil, nil })))
}

// No request carries a header field under a name that is not a token, so an
// input's header name is checked as an output's is.
func TestRejectsInvalidInputHeaderName(t *testing.T) {
	for _, name := range []string{"X Name", "X:Name", "Ä-Name", "X(Name)"} {
		_, err := vet.CheckInputField(vet.Field{Name: "S", Exported: true, Type: "string", Kind: "string", Tag: reflect.StructTag(`header:"` + name + `"`)}, map[string]string{})
		want := fmt.Sprintf(`S: %q is not a valid header name`, name)
		if err == nil || err.Error() != want {
			t.Errorf("%s: CheckInputField: %v", name, err)
		}
	}
	type in struct {
		S string `header:"X Name"`
	}
	rejects(t, one("/x", get(func(context.Context, *in) (*ok, error) { return nil, nil })),
		`in.S: "X Name" is not a valid header name`)
	type fine struct {
		S string `header:"X-Name_1.~"`
	}
	accepts(t, one("/x", get(func(context.Context, *fine) (*ok, error) { return nil, nil })))
}
