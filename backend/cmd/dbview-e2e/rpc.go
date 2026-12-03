//go:build e2e

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"reflect"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/internal/app/api"
)

// method is one callable service method: func(ctx, Request) (Response, error).
type method struct {
	fn  reflect.Value
	req reflect.Type
}

var (
	ctxType = reflect.TypeFor[context.Context]()
	errType = reflect.TypeFor[error]()
)

// buildTable lists every method of every service that has the contract's shape. A method added to
// a service appears here without any change, which is the point: the adapter cannot drift from Wails.
func buildTable(services map[string]any) map[string]method {
	table := map[string]method{}
	for name, svc := range services {
		v := reflect.ValueOf(svc)
		for i := range v.NumMethod() {
			t := v.Type().Method(i)
			ft := v.Method(i).Type()
			if ft.NumIn() != 2 || ft.NumOut() != 2 || ft.In(0) != ctxType || ft.Out(1) != errType {
				continue
			}
			table[name+"."+t.Name] = method{fn: v.Method(i), req: ft.In(1)}
		}
	}
	return table
}

// dispatch decodes the body strictly (unknown fields are INVALID_ARGUMENT), calls the method and
// returns the response JSON or the wire error.
func dispatch(ctx context.Context, t map[string]method, name string, body io.Reader) ([]byte, *app.ErrorBody) {
	reqID := (domain.UUIDv7{}).New()
	m, ok := t[name]
	if !ok {
		b := app.ToErrorBody(errs.Newf(errs.NotFound, "No method %s.", name), reqID)
		return nil, &b
	}
	raw, err := io.ReadAll(io.LimitReader(body, 16<<20))
	if err != nil {
		b := app.ToErrorBody(errs.Wrap(errs.InvalidArgument, "Could not read the request.", err), reqID)
		return nil, &b
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = []byte("{}")
	}
	arg := reflect.New(m.req)
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(arg.Interface()); err != nil || dec.More() {
		msg := "The request is not valid JSON for " + name + "."
		if err != nil {
			msg += " " + strings.TrimPrefix(err.Error(), "json: ")
		}
		b := app.ToErrorBody(errs.New(errs.InvalidArgument, msg), reqID)
		return nil, &b
	}
	out := m.fn.Call([]reflect.Value{reflect.ValueOf(ctx), arg.Elem()})
	if e, _ := out[1].Interface().(error); e != nil {
		var ae *api.Error
		if x, ok := e.(*api.Error); ok {
			ae = x
		}
		if ae != nil {
			return nil, &ae.ErrorBody
		}
		b := app.ToErrorBody(e, reqID)
		return nil, &b
	}
	resp, err := json.Marshal(out[0].Interface())
	if err != nil {
		b := app.ToErrorBody(errs.Wrap(errs.Internal, "Could not encode the response.", err), reqID)
		return nil, &b
	}
	return resp, nil
}
