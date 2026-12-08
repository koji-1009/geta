package getavet

import "testing"

// A bound only a value the wire never carries meets is reported with
// geta.New's text: maxItems 0 on a required list parameter or form field,
// files included, and maxLength 0 or an empty enum member on a path
// parameter. An optional list's maxItems 0, a required list's other bounds,
// and a path parameter's minLength 0 pass both.
func TestWireBoundsMatchGetaNew(t *testing.T) {
	diagnostics, built := vetAndNew(t, `package lib

import (
	"context"
	"net/http"

	"github.com/koji-1009/geta"
)

type Token string

func (t Token) MarshalText() ([]byte, error)  { return []byte(t), nil }
func (t *Token) UnmarshalText(b []byte) error { *t = Token(b); return nil }

type TagsIn struct {
	Tags []string `+"`query:\"tag\" schema:\"maxItems=0\"`"+`
}

type CodesIn struct {
	Codes []int `+"`header:\"X-Code\" schema:\"maxItems=0\"`"+`
}

type Days struct {
	Days []int `+"`form:\"day\" schema:\"maxItems=0\"`"+`
}

type DaysIn struct {
	Body Days `+"`body:\"form\"`"+`
}

type Files struct {
	Files []geta.File `+"`form:\"file\" schema:\"maxItems=0\"`"+`
}

type FilesIn struct {
	Body Files `+"`body:\"multipart\"`"+`
}

type NameIn struct {
	Name string `+"`path:\"name\" schema:\"maxLength=0\"`"+`
}

type TokenIn struct {
	Token Token `+"`path:\"token\" schema:\"maxLength=0\"`"+`
}

type ModeIn struct {
	Mode string `+"`path:\"mode\" schema:\"enum=|a\"`"+`
}

type Fine struct {
	Extra *[]geta.File `+"`form:\"extra\" schema:\"maxItems=0\"`"+`
	More  []geta.File  `+"`form:\"more\" schema:\"maxItems=1\"`"+`
}

type FineIn struct {
	Maybe *[]string `+"`query:\"maybe\" schema:\"maxItems=0\"`"+`
	Some  []string  `+"`query:\"some\" schema:\"minItems=0,maxItems=1\"`"+`
	Code  string    `+"`path:\"code\" schema:\"minLength=0\"`"+`
	Body  Fine      `+"`body:\"multipart\"`"+`
}

func Build() (*geta.App, error) {
	return geta.New(geta.Table{Routes: []geta.Entry{
		{Path: "/tags", Route: geta.Route{Get: geta.Op(http.StatusOK, func(context.Context, *TagsIn) (*struct{}, error) { return nil, nil }, geta.Doc{})}},
		{Path: "/codes", Route: geta.Route{Get: geta.Op(http.StatusOK, func(context.Context, *CodesIn) (*struct{}, error) { return nil, nil }, geta.Doc{})}},
		{Path: "/days", Route: geta.Route{Post: geta.Op(http.StatusOK, func(context.Context, *DaysIn) (*struct{}, error) { return nil, nil }, geta.Doc{})}},
		{Path: "/files", Route: geta.Route{Post: geta.Op(http.StatusOK, func(context.Context, *FilesIn) (*struct{}, error) { return nil, nil }, geta.Doc{})}},
		{Path: "/name/{name}", Route: geta.Route{Get: geta.Op(http.StatusOK, func(context.Context, *NameIn) (*struct{}, error) { return nil, nil }, geta.Doc{})}},
		{Path: "/token/{token}", Route: geta.Route{Get: geta.Op(http.StatusOK, func(context.Context, *TokenIn) (*struct{}, error) { return nil, nil }, geta.Doc{})}},
		{Path: "/mode/{mode}", Route: geta.Route{Get: geta.Op(http.StatusOK, func(context.Context, *ModeIn) (*struct{}, error) { return nil, nil }, geta.Doc{})}},
		{Path: "/fine/{code}", Route: geta.Route{Post: geta.Op(http.StatusOK, func(context.Context, *FineIn) (*struct{}, error) { return nil, nil }, geta.Doc{})}},
	}})
}
`)
	const list = "maxItems 0 admits only the empty list, which is sent as no value; a required list holds at least one"
	const segment = "maxLength 0 admits only the empty string, and no path segment is empty"
	checkSame(t, diagnostics, built, []string{
		`Tags: query parameter "tag": ` + list,
		`Codes: header parameter "X-Code": ` + list,
		`Days: form field "day": ` + list,
		`Files: form field "file": ` + list,
		`Name: path parameter "name": ` + segment,
		`Token: path parameter "token": ` + segment,
		`"|a" has an empty member`,
	})
}
