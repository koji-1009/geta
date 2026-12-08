package geta

import (
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"time"
	"unicode/utf8"
)

// Cookie is a cookie an output envelope sets: a field of type *Cookie[T]
// tagged cookie:"name" sends one Set-Cookie line, and a nil field sends
// none. Its Value is typed as a cookie parameter is, and the attributes are
// those of [http.Cookie]:
//
//	type LoggedIn struct {
//		Session *geta.Cookie[string] `cookie:"sid" schema:"minLength=32"`
//		Body    User                 `body:"json"`
//	}
//
//	return &LoggedIn{Session: &geta.Cookie[string]{Value: sid, Path: "/", HttpOnly: true,
//		SameSite: http.SameSiteLaxMode, MaxAge: 3600}, Body: u}, nil
//
// T is a type a cookie parameter takes: a string, bool, integer, or float, or
// a text type (time.Time, geta.Date, a type with MarshalText and
// UnmarshalText). geta writes Value as a cookie parameter of type T reads it
// back: as a parameter's text (a number or bool as its JSON, a text type
// through AppendText or MarshalText, a string as is), percent-encoded where a
// cookie cannot carry it (cookieEscape), so a cookie parameter of type T
// reads back exactly the Value set. A schema tag on the field takes the
// keywords a cookie parameter of type T takes, but no default.
//
// A Value its schema refuses, a string or text that is not UTF-8, a float
// NaN or infinity, or attributes [http.Cookie.Valid] refuses, is a defect
// and answers 500 without Set-Cookie. The document states T's schema for the
// cookie in Set-Cookie's schema (OpenAPI 3.2; 3.1 has no schema per cookie).
//
// A MaxAge below zero removes the cookie (Max-Age=0): its value is written
// empty and not checked, since the client keeps none.
type Cookie[T any] struct {
	Value    T
	Path     string
	Domain   string
	Expires  time.Time
	MaxAge   int // 0: no Max-Age; below 0: remove the cookie
	Secure   bool
	HttpOnly bool
	SameSite http.SameSite
	// Partitioned sets the Partitioned attribute (CHIPS).
	Partitioned bool
}

// outCookie is how geta writes a Cookie of any T.
type outCookie interface {
	cookieOf() reflect.Type
	value() reflect.Value
	attributes() http.Cookie
}

func (*Cookie[T]) cookieOf() reflect.Type { return reflect.TypeFor[T]() }
func (c *Cookie[T]) value() reflect.Value { return reflect.ValueOf(&c.Value).Elem() }
func (c *Cookie[T]) attributes() http.Cookie {
	return http.Cookie{Path: c.Path, Domain: c.Domain, Expires: c.Expires, MaxAge: c.MaxAge,
		Secure: c.Secure, HttpOnly: c.HttpOnly, SameSite: c.SameSite, Partitioned: c.Partitioned}
}

var outCookieType = reflect.TypeFor[outCookie]()

// cookieOf returns T when t, after one pointer, is a Cookie[T].
func cookieOf(t reflect.Type) (reflect.Type, bool) {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || !reflect.PointerTo(t).Implements(outCookieType) {
		return nil, false
	}
	return reflect.New(t).Interface().(outCookie).cookieOf(), true
}

// validCookieName reports whether name is a cookie name net/http accepts.
func validCookieName(name string) bool {
	return (&http.Cookie{Name: name}).Valid() == nil
}

// setCookie is the Set-Cookie header value for oc, written by co.
func (co *cookieOut) setCookie(oc outCookie) (string, error) {
	named := oc.attributes()
	named.Name = co.name
	if named.MaxAge >= 0 {
		s, err := scalarText(co.c, oc.value())
		if err != nil {
			return "", err
		}
		// A cookie parameter refuses decoded text that is not UTF-8, so such a
		// Value would be a 400 on every request while the client holds it.
		if !utf8.ValidString(s) {
			return "", errors.New("the Value is not valid UTF-8")
		}
		// Checked as a cookie parameter of its type reads it back.
		d := &decoder{limits: unbounded, in: "cookie", written: true}
		d.check(co.c, co.use, paramValue(co.c, s), co.name)
		if err := d.mismatch("the Value"); err != nil {
			return "", err
		}
		named.Value = cookieEscape(s)
	}
	if err := named.Valid(); err != nil {
		return "", err
	}
	return named.String(), nil
}

// cookieEscape is the inverse of cookieValue, so a cookie parameter reads
// back the Value a handler set: "%" and each byte outside RFC 6265's
// cookie-octet (§4.1.1) become %XX, which a server storing arbitrary data in
// a cookie SHOULD do. A value of cookie-octets with no "%", such as a session
// token, is returned as is, without allocating.
func cookieEscape(s string) string {
	i := 0
	for i < len(s) && cookieOctet(s[i]) && s[i] != '%' {
		i++
	}
	if i == len(s) {
		return s
	}
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	b.Grow(len(s) + 2*(len(s)-i))
	b.WriteString(s[:i])
	for ; i < len(s); i++ {
		if c := s[i]; cookieOctet(c) && c != '%' {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
		}
	}
	return b.String()
}

// cookieOctet reports whether c is a cookie-octet: %x21 / %x23-2B /
// %x2D-3A / %x3C-5B / %x5D-7E (RFC 6265 §4.1.1), that is, visible ASCII
// but DQUOTE, comma, semicolon, and backslash.
func cookieOctet(c byte) bool {
	return 0x20 < c && c < 0x7f && c != '"' && c != ',' && c != ';' && c != '\\'
}

// cookieFieldType refuses a cookie field whose type is not a *Cookie[T].
func cookieFieldType(field, typ string) error {
	return fmt.Errorf("%s: a cookie field has type *geta.Cookie[T], T a cookie parameter's type, not %s", field, typ)
}
