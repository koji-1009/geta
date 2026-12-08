package geta_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/koji-1009/geta"
	"github.com/koji-1009/geta/getatest"
)

type ncIn struct {
	geta.Conditional
	N *int `query:"n" schema:"maximum=9"`
}

// Content sent to an operation that reads no body is a 415, answered alone,
// before the handler runs, whatever the method: the document defines no
// request body there, so it would otherwise be dropped unread behind a
// success. Zero bytes are no content.
func TestContentToAnOperationWithoutABodyIs415(t *testing.T) {
	var ran atomic.Int32
	h := func(_ context.Context, in *ncIn) (*ok, error) {
		ran.Add(1)
		if err := in.Check("", time.Time{}); err != nil {
			return nil, err
		}
		return &ok{true}, nil
	}
	del := func(_ context.Context, in *ncIn) error {
		ran.Add(1)
		return in.Check("", time.Time{})
	}
	a := accepts(t, one("/r", geta.Route{
		Get:    geta.Op(http.StatusOK, h, geta.Doc{}),
		Post:   geta.Op(http.StatusCreated, h, geta.Doc{}),
		Delete: geta.OpNoBody(http.StatusNoContent, del, geta.Doc{}),
	}))
	send := func(method, path, ct string, body io.Reader, length int64) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, body)
		req.ContentLength = length
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		rec := httptest.NewRecorder()
		a.ServeHTTP(rec, req)
		return rec
	}
	refused := func(name string, rec *httptest.ResponseRecorder, head bool) {
		t.Helper()
		if rec.Code != http.StatusUnsupportedMediaType {
			t.Errorf("%s: %d %s, want 415", name, rec.Code, rec.Body)
			return
		}
		if rec.Header().Get("Accept") != "" || rec.Header().Get("Accept-Encoding") != "" {
			t.Errorf("%s: the 415 names a media type or a coding: %v", name, rec.Header())
		}
		if head {
			return
		}
		var p geta.Problem
		if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil || p.Detail != "the operation takes no request content" || len(p.Errors) != 0 {
			t.Errorf("%s: problem %+v (%v)", name, p, err)
		}
	}
	big := strings.Repeat("x", 2<<20)
	for _, c := range []struct {
		name, method, path, ct, body string
		length                       int64
	}{
		{"JSON to a POST", http.MethodPost, "/r", "application/json", `{"a":1}`, 7},
		{"text to a POST", http.MethodPost, "/r", "text/plain", "hello", 5},
		{"2 MiB with no Content-Type", http.MethodPost, "/r", "", big, int64(len(big))},
		{"JSON to a GET", http.MethodGet, "/r", "application/json", `{"a":1}`, 7},
		{"content to a HEAD", http.MethodHead, "/r", "text/plain", "hello", 5},
		{"content to a DELETE", http.MethodDelete, "/r", "text/plain", "hello", 5},
		{"content to OPTIONS", http.MethodOptions, "/r", "text/plain", "hello", 5},
		{"content of unknown length", http.MethodPost, "/r", "text/plain", "hello", -1},
		{"beside a parameter's violation, alone", http.MethodGet, "/r?n=99", "text/plain", "hello", 5},
	} {
		refused(c.name, send(c.method, c.path, c.ct, strings.NewReader(c.body), c.length), c.method == http.MethodHead)
	}
	if n := ran.Load(); n != 0 {
		t.Fatalf("the handler ran %d times on refused content", n)
	}
	// Zero bytes are no content: a Content-Length of zero, and a body of
	// unknown length that ends at once.
	if rec := send(http.MethodPost, "/r", "application/json", strings.NewReader(""), 0); rec.Code != http.StatusCreated {
		t.Errorf("Content-Length 0: %d %s", rec.Code, rec.Body)
	}
	if rec := send(http.MethodPost, "/r", "application/json", strings.NewReader(""), -1); rec.Code != http.StatusCreated {
		t.Errorf("an empty body of unknown length: %d %s", rec.Code, rec.Body)
	}
	if rec := send(http.MethodGet, "/r", "", nil, 0); rec.Code != http.StatusOK {
		t.Errorf("a GET with no content: %d %s", rec.Code, rec.Body)
	}

	// Over a real connection: a chunked body is judged on its first byte, an
	// empty one served; a declared length is refused before any of it is
	// read, so a client waiting for 100 Continue gets the 415 in its place.
	addr := serve(t, a)
	for _, c := range []struct {
		name, head, body string
		want             int
	}{
		{"an empty chunked body", "POST /r HTTP/1.1\r\nHost: x\r\nTransfer-Encoding: chunked", "0\r\n\r\n", http.StatusCreated},
		{"a chunked body", "POST /r HTTP/1.1\r\nHost: x\r\nContent-Type: text/plain\r\nTransfer-Encoding: chunked", "5\r\nhello\r\n0\r\n\r\n", http.StatusUnsupportedMediaType},
		{"a chunked GET", "GET /r HTTP/1.1\r\nHost: x\r\nTransfer-Encoding: chunked", "1\r\nx\r\n0\r\n\r\n", http.StatusUnsupportedMediaType},
		{"Expect: 100-continue", "POST /r HTTP/1.1\r\nHost: x\r\nContent-Type: application/json\r\nContent-Length: 10\r\nExpect: 100-continue", "", http.StatusUnsupportedMediaType},
	} {
		conn, br := rawRequest(t, addr, c.head, c.body)
		if res := readResponse(t, conn, br, 2*time.Second); res.StatusCode != c.want {
			t.Errorf("%s: %d, want %d", c.name, res.StatusCode, c.want)
		}
	}

	// The document says so: every operation that reads no body, the options
	// operation included, lists the 415, with no headers.
	m := doc(t, a)
	for _, method := range []string{"get", "post", "delete", "options"} {
		r := at(t, m, "paths", "/r", method, "responses", "415").(map[string]any)
		if r["description"] != "The request has content, which the operation does not take" || r["headers"] != nil {
			t.Errorf("%s: the 415 is documented as %v", method, r)
		}
	}
}

// erNote is a form whose every field is optional or defaulted: the empty
// form is one.
type erNote struct {
	Note  *string `form:"note"`
	Limit int     `form:"limit" schema:"default=20"`
}

type erNoteIn struct {
	geta.Conditional
	Body erNote `body:"form"`
}

type erMaybeNoteIn struct {
	geta.Conditional
	Body *erNote `body:"form"`
}

// Zero bytes whose Content-Type names a form's or a raw body's media type,
// in no content coding, are that media type's empty representation (RFC
// 9110 section 8.6: "Content-Length: 0 (indicating empty content)"), which
// the document admits and a client sends for {} as a form or for an empty
// file: the empty form, which an HTML form of no fields submits (WHATWG
// URL's parser reads an empty list), each field absent, or zero bytes. JSON
// (RFC 8259) and multipart/form-data (RFC 2046) have none. Other zero bytes
// are no content, as before: a required body is missing and an optional one
// nil, never a 415. The empty representation is bound and validated before
// the handler, as any content is, so a precondition the handler checks comes
// after its violations; a missing body comes first too.
func TestZeroBytesOfTheMediaTypeAreItsEmptyRepresentation(t *testing.T) {
	var ran atomic.Int32
	note := func(n *erNote) (*echoed, error) {
		ran.Add(1)
		if n == nil {
			return &echoed{Got: "none"}, nil
		}
		s := "nil"
		if n.Note != nil {
			s = *n.Note
		}
		return &echoed{Got: fmt.Sprintf("note=%s limit=%d", s, n.Limit)}, nil
	}
	apply := func(a *applicant) (*echoed, error) {
		ran.Add(1)
		if a == nil {
			return &echoed{Got: "none"}, nil
		}
		return &echoed{Got: show(*a)}, nil
	}
	raw := func(b *[]byte) (*echoed, error) {
		ran.Add(1)
		switch {
		case b == nil:
			return &echoed{Got: "none"}, nil
		case *b == nil:
			return &echoed{Got: "a nil slice"}, nil
		}
		return &echoed{Got: fmt.Sprintf("%q", *b)}, nil
	}
	// checked has the handler check the target, which has no validators,
	// before it answers.
	checked := func(c interface{ Check(string, time.Time) error }, answer func() (*echoed, error)) (*echoed, error) {
		if err := c.Check("", time.Time{}); err != nil {
			return nil, err
		}
		return answer()
	}
	c := getatest.New(t, geta.Table{Routes: []geta.Entry{
		{Path: "/note", Route: geta.Route{
			Post: geta.Op(http.StatusOK, func(_ context.Context, in *erNoteIn) (*echoed, error) {
				return checked(in, func() (*echoed, error) { return note(&in.Body) })
			}, geta.Doc{}),
			Put: geta.Op(http.StatusOK, func(_ context.Context, in *erMaybeNoteIn) (*echoed, error) {
				return checked(in, func() (*echoed, error) { return note(in.Body) })
			}, geta.Doc{}),
		}},
		{Path: "/apply", Route: geta.Route{
			Post: geta.Op(http.StatusOK, func(_ context.Context, in *formIn) (*echoed, error) {
				return checked(in, func() (*echoed, error) { return apply(&in.Body) })
			}, geta.Doc{}),
			Put: geta.Op(http.StatusOK, func(_ context.Context, in *optionalFormIn) (*echoed, error) {
				return checked(in, func() (*echoed, error) { return apply(in.Body) })
			}, geta.Doc{}),
		}},
		{Path: "/csv", Route: geta.Route{
			Post: geta.Op(http.StatusOK, func(_ context.Context, in *csvIn) (*echoed, error) {
				return checked(in, func() (*echoed, error) { return raw(&in.Body) })
			}, geta.Doc{}),
			Put: geta.Op(http.StatusOK, func(_ context.Context, in *maybeCSVIn) (*echoed, error) {
				return checked(in, func() (*echoed, error) { return raw(in.Body) })
			}, geta.Doc{}),
		}},
		{Path: "/reader", Route: geta.Route{Post: geta.Op(http.StatusOK, func(_ context.Context, in *rqRawReaderIn) (*echoed, error) {
			if err := in.Check("", time.Time{}); err != nil {
				return nil, err
			}
			ran.Add(1)
			b, err := io.ReadAll(in.Body)
			return &echoed{Got: fmt.Sprintf("read %q", b)}, err
		}, geta.Doc{})}},
		{Path: "/json", Route: geta.Route{Post: geta.Op(http.StatusOK, func(_ context.Context, in *bodyIn) (*echoed, error) {
			ran.Add(1)
			return &echoed{}, nil
		}, geta.Doc{})}},
		{Path: "/multipart", Route: geta.Route{Post: geta.Op(http.StatusOK, func(_ context.Context, in *uploadIn) (*echoed, error) {
			ran.Add(1)
			return &echoed{}, nil
		}, geta.Doc{})}},
	}})
	const form, csv = "application/x-www-form-urlencoded", "text/csv"
	// send sends zero bytes with Content-Length: 0, as fetch sends an empty
	// string, and renders the answer.
	send := func(method, path string, headers ...string) string {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, c.URL()+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i+1 < len(headers); i += 2 {
			req.Header.Add(headers[i], headers[i+1])
		}
		res := c.Send(req)
		switch res.Status {
		case http.StatusOK:
			return "200 " + res.JSON[echoed]().Got
		case http.StatusBadRequest:
			return "400 " + strings.Join(listed(res.Problem()), "; ")
		}
		return fmt.Sprint(res.Status)
	}
	const (
		missing = "400 body $: missing required request body"
		fields  = "body $.name: missing required field; body $.agree: missing required field"
	)
	for _, tc := range []struct {
		method, path string
		headers      []string
		want         string
	}{
		// The empty form: every field absent, so a default is bound and a
		// required field missing, and an optional body is there.
		{"POST", "/note", header("Content-Type", form), "200 note=nil limit=20"},
		{"PUT", "/note", header("Content-Type", form), "200 note=nil limit=20"},
		{"POST", "/apply?id=1", header("Content-Type", form), "400 " + fields},
		{"PUT", "/apply", header("Content-Type", form), "400 " + fields},
		{"POST", "/apply", header("Content-Type", form), "400 query id: missing required parameter; " + fields},
		// The media type in any case, its parameters aside; identity is no
		// coding.
		{"POST", "/note", []string{"Content-Type", "Application/X-WWW-Form-URLEncoded; charset=utf-8", "Content-Encoding", "identity"}, "200 note=nil limit=20"},
		// An empty file: an empty slice, not nil, or a reader at its end.
		{"POST", "/csv", header("Content-Type", csv), `200 ""`},
		{"PUT", "/csv", header("Content-Type", csv), `200 ""`},
		{"POST", "/reader", header("Content-Type", "TEXT/CSV; charset=utf-8"), `200 read ""`},
		// No content: no Content-Type, another, or a coding; JSON and
		// multipart have no empty representation.
		{"POST", "/note", nil, missing},
		{"PUT", "/note", nil, "200 none"},
		{"PUT", "/apply", nil, "200 none"},
		{"POST", "/note", header("Content-Type", "text/plain"), missing},
		{"POST", "/note", []string{"Content-Type", form, "Content-Encoding", "gzip"}, missing},
		{"POST", "/csv", nil, missing},
		{"PUT", "/csv", nil, "200 none"},
		{"POST", "/csv", header("Content-Type", "application/octet-stream"), missing},
		{"POST", "/csv", []string{"Content-Type", csv, "Content-Encoding", "gzip"}, missing},
		{"POST", "/reader", nil, missing},
		{"POST", "/json", header("Content-Type", "application/json"), missing},
		{"POST", "/multipart", header("Content-Type", "multipart/form-data; boundary=b"), missing},
		// A precondition the handler checks: after the empty representation
		// is bound and validated, a missing body, and a parameter's violation.
		{"POST", "/note", []string{"Content-Type", form, "If-Match", `"x"`}, "412"},
		{"POST", "/apply?id=1", []string{"Content-Type", form, "If-Match", `"x"`}, "400 " + fields},
		{"POST", "/csv", []string{"Content-Type", csv, "If-Match", `"x"`}, "412"},
		{"POST", "/reader", []string{"Content-Type", csv, "If-Match", `"x"`}, "412"},
		{"PUT", "/note", header("If-Match", `"x"`), "412"},
		{"POST", "/note", header("If-Match", `"x"`), missing},
		{"POST", "/apply", []string{"Content-Type", form, "If-Match", `"x"`}, "400 query id: missing required parameter; " + fields},
	} {
		before := ran.Load()
		if g := send(tc.method, tc.path, tc.headers...); g != tc.want {
			t.Errorf("%s %s %q: %s, want %s", tc.method, tc.path, tc.headers, g, tc.want)
		}
		if runs := ran.Load() > before; runs != strings.HasPrefix(tc.want, "200") {
			t.Errorf("%s %s %q: the handler ran: %v", tc.method, tc.path, tc.headers, runs)
		}
	}

	// So are zero bytes of unknown length: a chunked body of no chunk.
	addr := serve(t, c.App())
	for _, tc := range []struct {
		head string
		want int
	}{
		{"POST /note HTTP/1.1\r\nHost: x\r\nContent-Type: " + form + "\r\nTransfer-Encoding: chunked", http.StatusOK},
		{"POST /csv HTTP/1.1\r\nHost: x\r\nContent-Type: " + csv + "\r\nTransfer-Encoding: chunked", http.StatusOK},
		{"POST /csv HTTP/1.1\r\nHost: x\r\nTransfer-Encoding: chunked", http.StatusBadRequest},
	} {
		conn, br := rawRequest(t, addr, tc.head, "0\r\n\r\n")
		if res := readResponse(t, conn, br, 2*time.Second); res.StatusCode != tc.want {
			t.Errorf("%q: %d, want %d", tc.head, res.StatusCode, tc.want)
		}
	}
}
