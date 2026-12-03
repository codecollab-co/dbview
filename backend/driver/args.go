package driver

import (
	"encoding/hex"
	"math"
	"strconv"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// HexBytes decodes the \x hex form that bytes cells use.
func HexBytes(c domain.Cell) ([]byte, error) {
	h, ok := strings.CutPrefix(c.Text, `\x`)
	if !ok || c.Truncated {
		return nil, errs.New(errs.InvalidArgument, "A bytes value must be written as \\x followed by hex digits.")
	}
	b, err := hex.DecodeString(h)
	if err != nil {
		return nil, errs.New(errs.InvalidArgument, "A bytes value must be written as \\x followed by hex digits.")
	}
	return b, nil
}

// TextArg returns a cell as the text a server parses for any column type (PostgreSQL sends every argument as text
// and lets the server infer the type from the statement).
func TextArg(c domain.Cell) any {
	switch c.Kind {
	case domain.CellNull:
		return nil
	case domain.CellBool:
		return strconv.FormatBool(c.Bool)
	case domain.CellInt:
		return strconv.FormatInt(c.Int, 10)
	case domain.CellFloat:
		switch {
		case math.IsNaN(c.Float):
			return "NaN"
		case math.IsInf(c.Float, 1):
			return "Infinity"
		case math.IsInf(c.Float, -1):
			return "-Infinity"
		}
		return strconv.FormatFloat(c.Float, 'g', -1, 64)
	}
	return c.Text
}
