// Reading a request's JSON body: bounded, one object, no unknown field.

package reqctx

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"

	"github.com/gin-gonic/gin"
)

const maxBody = 1 << 20

// ReadBody returns the request body, limited to 1 MiB.
func ReadBody(c *gin.Context) ([]byte, error) {
	b, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, maxBody))
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return nil, Invalid("request body too large")
		}
		return nil, err
	}
	return b, nil
}

// DecodeObject reads the body as one JSON object, rejecting trailing data.
func DecodeObject(c *gin.Context) (map[string]json.RawMessage, error) {
	b, err := ReadBody(c)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	dec := json.NewDecoder(bytes.NewReader(b))
	if err := dec.Decode(&fields); err != nil || fields == nil {
		return nil, Invalid("invalid request body: expected a JSON object")
	}
	if dec.More() {
		return nil, Invalid("invalid request body: trailing data")
	}
	return fields, nil
}

// Bind decodes the body into the struct pointed to by v; every key must
// exactly match one of its json tags.
func Bind(c *gin.Context, v any) error {
	fields, err := DecodeObject(c)
	if err != nil {
		return err
	}
	return bindFields(fields, v)
}

// BindJSON is Bind for an object inside a body.
func BindJSON(raw []byte, v any) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	return bindFields(fields, v)
}

func bindFields(fields map[string]json.RawMessage, v any) error {
	allowed := map[string]reflect.StructField{}
	t := reflect.TypeOf(v).Elem()
	for i := range t.NumField() {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		allowed[name] = f
	}
	rv := reflect.ValueOf(v).Elem()
	for name, raw := range fields {
		f, ok := allowed[name]
		if !ok {
			return Invalid("unknown field " + name)
		}
		if err := json.Unmarshal(raw, rv.FieldByIndex(f.Index).Addr().Interface()); err != nil {
			return Invalid("invalid " + name + ": " + err.Error())
		}
	}
	return nil
}
