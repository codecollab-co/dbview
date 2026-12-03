package errs_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/codecollab-co/dbview/core/errs"
)

func TestExitCode(t *testing.T) {
	cases := []struct {
		code errs.Code
		want int
	}{
		{errs.InvalidArgument, 2},
		{errs.ConnFailed, 3},
		{errs.AuthFailed, 3},
		{errs.TunnelFailed, 3},
		{errs.DriverMissing, 3},
		{errs.JavaMissing, 3},
		{errs.ReadonlyBlocked, 4},
		{errs.PermissionDenied, 4},
		{errs.NeedsApproval, 4},
		{errs.NotFound, 5},
		{errs.Cancelled, 6},
		{errs.Timeout, 6},
		{errs.Internal, 1},
		{errs.SyntaxError, 1},
		{errs.Code("SOMETHING_NEW"), 1},
	}
	for _, tc := range cases {
		if got := tc.code.ExitCode(); got != tc.want {
			t.Errorf("%s: exit code %d, want %d", tc.code, got, tc.want)
		}
	}
}

func TestCodeOf(t *testing.T) {
	cause := errors.New("driver exploded")
	wrapped := fmt.Errorf("while opening: %w", errs.Wrap(errs.ConnFailed, "cannot connect", cause))

	cases := []struct {
		name string
		err  error
		want errs.Code
	}{
		{"nil", nil, ""},
		{"typed", errs.New(errs.NotFound, "no such connection"), errs.NotFound},
		{"wrapped typed", wrapped, errs.ConnFailed},
		{"context cancelled", context.Canceled, errs.Cancelled},
		{"context deadline", fmt.Errorf("x: %w", context.DeadlineExceeded), errs.Timeout},
		{"unknown", errors.New("boom"), errs.Internal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := errs.CodeOf(tc.err); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFromHidesUnknownCause(t *testing.T) {
	secret := errors.New("password=hunter2 rejected")
	e := errs.From(secret)
	if e.Code != errs.Internal {
		t.Fatalf("code %q", e.Code)
	}
	if e.Message == "" || e.Message == secret.Error() {
		t.Fatalf("message must be generic, got %q", e.Message)
	}
	if !errors.Is(e, secret) {
		t.Fatal("cause must stay available inside the process")
	}
}

func TestBuildersReturnCopies(t *testing.T) {
	base := errs.New(errs.ReadonlyBlocked, "This connection is read-only.")
	hinted := base.WithHint("Change the connection mode.").WithNextAction("change_mode").WithRisk("write")
	if base.Hint != "" || base.NextAction != "" || base.Risk != "" {
		t.Fatal("builder methods must not modify the receiver")
	}
	if hinted.Hint == "" || hinted.NextAction != "change_mode" || hinted.Risk != "write" {
		t.Fatalf("fields not set: %+v", hinted)
	}
	if base.Retryable || !base.AsRetryable().Retryable {
		t.Fatal("AsRetryable must set the flag on the copy only")
	}
}

func TestFromTranslatesContextErrors(t *testing.T) {
	if e := errs.From(context.Canceled); e.Code != errs.Cancelled || e.Retryable {
		t.Fatalf("cancelled: %+v", e)
	}
	if e := errs.From(context.DeadlineExceeded); e.Code != errs.Timeout || !e.Retryable {
		t.Fatalf("timeout: %+v", e)
	}
	if errs.From(nil) != nil {
		t.Fatal("From(nil) must be nil")
	}
}
