package jdbc

import (
	"errors"
	"fmt"
	"strings"

	"github.com/codecollab-co/dbview/core/errs"
)

// mapRPCErr turns an error from a call into an errs.Error. password is removed from any message.
func (s *session) mapRPCErr(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := errs.As(err); ok {
		return err
	}
	var re *rpcError
	if !errors.As(err, &re) {
		if be := bridgeErr(err, s.p); be != nil {
			s.markDead()
			return be
		}
		return errs.From(err)
	}
	return mapSQL(s.spec, re, s.password)
}

func mapSQL(spec Spec, re *rpcError, password string) error {
	msg := re.Message
	if password != "" {
		msg = strings.ReplaceAll(msg, password, "***")
	}
	detail := fmt.Sprintf("sqlstate %s, vendor code %d: %s", re.SQLState, re.VendorCode, msg)
	switch re.Kind {
	case "cancelled":
		return errs.New(errs.Cancelled, "The statement was cancelled.")
	case "closed":
		return errs.New(errs.SessionClosed, "The connection is closed.")
	case "driver":
		return errs.New(errs.DriverMissing, "The JDBC driver could not be used.").WithDetail(msg).
			WithHint("Check the driver jar for " + spec.Type.Name + " in the drivers folder.")
	case "bad_request", "internal":
		return errs.New(errs.Internal, "The Java bridge reported an internal error.").WithDetail(re.Class + ": " + msg)
	}
	code := codeFor(spec, re)
	text := map[errs.Code]string{
		errs.ConnFailed:          "The database connection failed.",
		errs.AuthFailed:          "The database refused the user name or password.",
		errs.NotFound:            "That table, column or schema does not exist.",
		errs.SyntaxError:         "The SQL has a syntax error.",
		errs.ConstraintViolation: "The change breaks a constraint.",
		errs.PermissionDenied:    "The database user lacks the right for this.",
		errs.ReadonlyBlocked:     "The database refused the change because this connection is read-only.",
		errs.Cancelled:           "The statement was cancelled.",
		errs.Timeout:             "The statement timed out.",
		errs.NotSupported:        "The database does not support this.",
		errs.Conflict:            "That object already exists.",
		errs.DatabaseError:       "The database reported an error.",
	}[code]
	e := errs.New(code, text).WithDetail(detail)
	if code == errs.AuthFailed {
		e = e.WithHint("Check the user name and password.")
	}
	return e
}

// codeFor applies the spec's vendor codes first, then the SQL standard SQLState classes.
func codeFor(spec Spec, re *rpcError) errs.Code {
	if c, ok := spec.Errors[re.VendorCode]; ok {
		return c
	}
	st := re.SQLState
	switch {
	case st == "HY008":
		return errs.Cancelled
	case st == "HYT00" || st == "HYT01":
		return errs.Timeout
	case st == "25006":
		return errs.ReadonlyBlocked
	case st == "42S01":
		return errs.Conflict
	case st == "42S02" || st == "42S12" || st == "42S22" || st == "42P01" || st == "42703" || st == "3D000" || st == "3F000":
		return errs.NotFound
	case st == "42501":
		return errs.PermissionDenied
	case st == "0A000" || st == "HYC00":
		return errs.NotSupported
	case strings.HasPrefix(st, "08"):
		return errs.ConnFailed
	case strings.HasPrefix(st, "28"):
		return errs.AuthFailed
	case strings.HasPrefix(st, "23"):
		return errs.ConstraintViolation
	case strings.HasPrefix(st, "42") || strings.HasPrefix(st, "37"):
		return errs.SyntaxError
	}
	return errs.DatabaseError
}
