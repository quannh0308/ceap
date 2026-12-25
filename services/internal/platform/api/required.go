package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

// maxCheckedBody is the largest JSON body whose required fields are checked; a larger one goes on unread, as before.
const maxCheckedBody = 1 << 20

type rawBodyKey struct{}

// withRawBody keeps a JSON request body's bytes beside the request, so the required-field check can tell a field that
// is missing from one sent as its zero value; the generated decoder cannot.
func withRawBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body == nil || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") || r.ContentLength > maxCheckedBody {
			next.ServeHTTP(w, r)
			return
		}
		raw, err := io.ReadAll(io.LimitReader(r.Body, maxCheckedBody+1))
		r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(raw), r.Body))
		if err == nil && len(raw) <= maxCheckedBody {
			r = r.WithContext(context.WithValue(r.Context(), rawBodyKey{}, raw))
		}
		next.ServeHTTP(w, r)
	})
}

// checkRequired refuses a request whose JSON body leaves out a field the API marks required, with 400 and the field's
// name, before any handler reads a zero value in its place. The generated body type says which fields are required:
// oapi-codegen gives a required field no omitempty.
func checkRequired(f gen.StrictHandlerFunc, _ string) gen.StrictHandlerFunc {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (any, error) {
		raw, _ := ctx.Value(rawBodyKey{}).([]byte)
		if missing := missingRequired(request, raw); missing != "" {
			return nil, &dataset.FieldError{Field: missing, Reason: "is required: send it in the request body"}
		}
		if field, value := badEnum(request); field != "" {
			return nil, &dataset.FieldError{Field: field, Reason: fmt.Sprintf("%q is not one of the values this field takes", value)}
		}
		return f(ctx, w, r, request)
	}
}

// missingRequired is the first required top-level field of the request's body that the raw JSON does not hold, or "".
// shortcut: top-level fields only; nested objects are checked by their handlers, upgrade when a nested gap is found.
func missingRequired(request any, raw []byte) string {
	v := reflect.ValueOf(request)
	if v.Kind() != reflect.Struct || len(raw) == 0 {
		return ""
	}
	body := v.FieldByName("Body")
	if !body.IsValid() || body.Kind() != reflect.Pointer || body.IsNil() || body.Elem().Kind() != reflect.Struct {
		return ""
	}
	var sent map[string]json.RawMessage
	if json.Unmarshal(raw, &sent) != nil {
		return ""
	}
	t := body.Elem().Type()
	for i := range t.NumField() {
		name, opts, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		if name == "" || name == "-" || strings.Contains(opts, "omitempty") {
			continue
		}
		if _, ok := sent[name]; !ok {
			return name
		}
	}
	return ""
}

type enumValue interface{ Valid() bool }

// badEnum is the first top-level field of the request's body whose generated enum type says its value is not one of
// the API's values, and that value; "" when every enum field holds an allowed value or is left out. The generated
// decoder accepts any string into an enum type, so without this a wrong value reaches the handler.
func badEnum(request any) (field string, value any) {
	v := reflect.ValueOf(request)
	if v.Kind() != reflect.Struct {
		return "", nil
	}
	body := v.FieldByName("Body")
	if !body.IsValid() || body.Kind() != reflect.Pointer || body.IsNil() || body.Elem().Kind() != reflect.Struct {
		return "", nil
	}
	b := body.Elem()
	for i := range b.NumField() {
		f := b.Field(i)
		if f.Kind() == reflect.Pointer {
			if f.IsNil() {
				continue
			}
			f = f.Elem()
		}
		if e, ok := f.Interface().(enumValue); ok && !e.Valid() {
			name, _, _ := strings.Cut(b.Type().Field(i).Tag.Get("json"), ",")
			return name, f.Interface()
		}
	}
	return "", nil
}
