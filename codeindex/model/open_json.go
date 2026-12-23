package model

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
)

// strictObject also applies inside custom unmarshallers, where Decoder's
// DisallowUnknownFields would otherwise stop at the custom method boundary.
func strictObject(b []byte, dst any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	var walk func() error
	walk = func() error {
		t, e := d.Token()
		if e != nil {
			return e
		}
		if t == nil {
			return fmt.Errorf("null is not supported")
		}
		if delim, ok := t.(json.Delim); ok {
			seen := map[string]bool{}
			for d.More() {
				if delim == '{' {
					k, e := d.Token()
					if e != nil {
						return e
					}
					s := k.(string)
					if seen[s] {
						return fmt.Errorf("duplicate field: %s", s)
					}
					seen[s] = true
				}
				if e := walk(); e != nil {
					return e
				}
			}
			_, e = d.Token()
			return e
		}
		return nil
	}
	if e := walk(); e != nil {
		return e
	}
	if _, e := d.Token(); e != io.EOF {
		return fmt.Errorf("expected one JSON object")
	}
	var object map[string]json.RawMessage
	if e := json.Unmarshal(b, &object); e != nil {
		return e
	}
	if object == nil {
		return fmt.Errorf("expected object")
	}
	fields := map[string]bool{}
	var collect func(reflect.Type)
	collect = func(t reflect.Type) {
		if t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if f.Anonymous {
				collect(f.Type)
			} else {
				fields[strings.Split(f.Tag.Get("json"), ",")[0]] = true
			}
		}
	}
	collect(reflect.TypeOf(dst))
	for k := range object {
		if !fields[k] {
			return fmt.Errorf("unknown field: %s", k)
		}
	}
	d = json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	return d.Decode(dst)
}
func directoryPath(p Path) error {
	if p == "." {
		return nil
	}
	return p.Validate()
}
func (r OpenRequest) Validate() error {
	if (r.ID == "") == (r.Directory == nil) {
		return &APIError{Code: InvalidArgument, Message: "open requires exactly one of id or directory"}
	}
	if r.Directory != nil {
		if e := directoryPath(*r.Directory); e != nil {
			return &APIError{Code: InvalidArgument, Message: e.Error()}
		}
	}
	return nil
}
func (r OpenRequest) MarshalJSON() ([]byte, error) {
	if e := r.Validate(); e != nil {
		return nil, e
	}
	var directory json.RawMessage
	if r.Directory != nil {
		directory, _ = marshalText([]byte(*r.Directory))
	}
	return json.Marshal(struct {
		Query
		ID        ID              `json:"id,omitempty"`
		Directory json.RawMessage `json:"directory,omitempty"`
	}{r.Query, r.ID, directory})
}
func (r *OpenRequest) UnmarshalJSON(b []byte) error {
	var w struct {
		Root      string          `json:"root"`
		Revision  Revision        `json:"revision,omitempty"`
		ID        *ID             `json:"id,omitempty"`
		Directory json.RawMessage `json:"directory,omitempty"`
	}
	if e := strictObject(b, &w); e != nil {
		return e
	}
	v := OpenRequest{Query: Query{Root: w.Root, Revision: w.Revision}}
	if w.ID != nil {
		v.ID = *w.ID
		if v.ID == "" || w.Directory != nil {
			return &APIError{Code: InvalidArgument, Message: "open requires exactly one nonempty id or directory"}
		}
	}
	if w.Directory != nil {
		raw, e := unmarshalText(w.Directory)
		if e != nil {
			return e
		}
		p := Path(raw)
		v.Directory = &p
	}
	if e := v.Validate(); e != nil {
		return e
	}
	*r = v
	return nil
}
func (l Location) validatePath() error {
	if l.Kind != "" && l.Kind != Regular && l.Kind != Directory {
		return fmt.Errorf("invalid location kind")
	}
	if l.Kind == Directory {
		return directoryPath(l.Path)
	}
	return l.Path.Validate()
}
func (l Location) MarshalJSON() ([]byte, error) {
	if e := l.validatePath(); e != nil {
		return nil, e
	}
	type alias Location
	p, e := marshalText([]byte(l.Path))
	if e != nil {
		return nil, e
	}
	return json.Marshal(struct {
		*alias
		Path json.RawMessage `json:"path"`
	}{(*alias)(&l), p})
}
func (l *Location) UnmarshalJSON(b []byte) error {
	type alias Location
	var v Location
	w := struct {
		*alias
		Path json.RawMessage `json:"path"`
	}{alias: (*alias)(&v)}
	if e := strictObject(b, &w); e != nil {
		return e
	}
	raw, e := unmarshalText(w.Path)
	if e != nil {
		return e
	}
	v.Path = Path(raw)
	if e := v.validatePath(); e != nil {
		return e
	}
	*l = v
	return nil
}
