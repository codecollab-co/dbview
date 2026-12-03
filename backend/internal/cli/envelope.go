package cli

import (
	"encoding/json"
	"io"
	"os"

	"github.com/codecollab-co/dbview/core/errs"
)

// Envelope is the single JSON document printed with --json.
// Fields are only ever added within one contract version.
type Envelope struct {
	OK    bool       `json:"ok"`
	Data  any        `json:"data,omitempty"`
	Error *ErrorBody `json:"error,omitempty"`
	Meta  Meta       `json:"meta"`
}

// ErrorBody mirrors errs.Error without the in-process cause.
type ErrorBody struct {
	Code       string `json:"code"`
	Message    string `json:"message"`
	Detail     string `json:"detail,omitempty"`
	Hint       string `json:"hint,omitempty"`
	NextAction string `json:"nextAction,omitempty"`
	Risk       string `json:"risk,omitempty"`
	Retryable  bool   `json:"retryable"`
}

// Meta carries per-call facts for logs and support.
type Meta struct {
	RequestID  string `json:"requestId"`
	DurationMs int64  `json:"durationMs"`
	Page       *Page  `json:"page,omitempty"`
}

func errorBody(e *errs.Error) *ErrorBody {
	return &ErrorBody{
		Code: string(e.Code), Message: e.Message, Detail: e.Detail, Hint: e.Hint,
		NextAction: e.NextAction, Risk: e.Risk, Retryable: e.Retryable,
	}
}

// indentJSON is the one rule for the layout of the envelope: --pretty indents, --compact prints one line,
// and with neither it indents on a terminal and prints one line otherwise (a pipe, a file, an agent reading
// the output costs about 40 % fewer tokens). Only whitespace differs; the data never does.
func indentJSON(args []string, out io.Writer) bool {
	switch {
	case wantsFlag(args, "--pretty"):
		return true
	case wantsFlag(args, "--compact"):
		return false
	}
	f, ok := out.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

func writeJSON(w io.Writer, env Envelope, indent bool) error {
	enc := json.NewEncoder(w)
	if indent {
		enc.SetIndent("", "  ")
	}
	enc.SetEscapeHTML(false)
	return enc.Encode(env)
}

// writeJSONValue writes any value as indented JSON without HTML escaping (`sql query --format json`, which is always indented).
func writeJSONValue(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}
