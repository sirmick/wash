// Package clitest contains adapter test support; it is not a production engine.
package clitest

import (
	"context"
	"encoding/json"
	"github.com/sirmick/wash/codeindex/model"
)

type Fake struct {
	Call func(context.Context, string, any) (any, error)
}

func invoke[T any](f *Fake, c context.Context, n string, r any) (T, error) {
	v, e := f.Call(c, n, r)
	if v == nil {
		var z T
		return z, e
	}
	return v.(T), e
}
func (f *Fake) Scan(c context.Context, r model.ScanRequest) (model.ScanResult, error) {
	return invoke[model.ScanResult](f, c, "scan", r)
}
func (f *Fake) Status(c context.Context, r model.StatusRequest) (model.StatusResult, error) {
	return invoke[model.StatusResult](f, c, "status", r)
}
func (f *Fake) Overview(c context.Context, r model.OverviewRequest) (model.OverviewResult, error) {
	return invoke[model.OverviewResult](f, c, "overview", r)
}
func (f *Fake) Inspect(c context.Context, r model.InspectRequest) (model.InspectResult, error) {
	return invoke[model.InspectResult](f, c, "inspect", r)
}
func (f *Fake) Search(c context.Context, r model.SearchRequest) (model.SearchResult, error) {
	return invoke[model.SearchResult](f, c, "search", r)
}
func (f *Fake) Related(c context.Context, r model.RelatedRequest) (model.RelatedResult, error) {
	return invoke[model.RelatedResult](f, c, "related", r)
}
func (f *Fake) History(c context.Context, r model.HistoryRequest) (model.HistoryResult, error) {
	return invoke[model.HistoryResult](f, c, "history", r)
}
func (f *Fake) Open(c context.Context, r model.OpenRequest) (model.OpenResult, error) {
	return invoke[model.OpenResult](f, c, "open", r)
}

// Inspect builds wire-valid locations without depending on pointer/value evolution.
func Inspect(text model.Text) model.InspectResult {
	var r model.InspectResult
	if err := json.Unmarshal([]byte(`{"location":{"path":"file"}}`), &r); err != nil {
		panic(err)
	}
	r.Excerpt = text
	return r
}
