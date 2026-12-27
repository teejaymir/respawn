package keycloak

import (
	"context"
	"fmt"
	"slices"
	"testing"
)

// fixedProbe is a UserCounter with a fixed answer.
type fixedProbe struct{ err error }

// CountUsers is the check whether Keycloak answers at all.
func (probe fixedProbe) CountUsers(context.Context) (int, error) { return 0, probe.err }

// TestOutageCheck checks which failures of a run mean that Keycloak as a whole has failed.
func TestOutageCheck(t *testing.T) {
	refused := fmt.Errorf("%w: admin API answered 500", ErrUnavailable)
	timedOut := fmt.Errorf("%w: PUT admin API: %w", ErrUnavailable, context.DeadlineExceeded)
	for name, testCase := range map[string]struct {
		errs       []error // one after the other in the same run
		probeError error
		want       []bool
	}{
		"keycloak answers":               {[]error{refused, refused, refused, refused}, nil, []bool{false, false, false, false}},
		"keycloak does not answer":       {[]error{refused}, ErrUnavailable, []bool{true}},
		"service account without rights": {[]error{ErrForbidden}, ErrForbidden, []bool{true}},
		"third timeout, not in a row":    {[]error{timedOut, refused, timedOut, timedOut}, nil, []bool{false, false, false, true}},
		"error that is not of keycloak":  {[]error{context.Canceled}, nil, []bool{false}},
	} {
		var check OutageCheck
		var got []bool
		for _, err := range testCase.errs {
			got = append(got, check.IsOutage(context.Background(), fixedProbe{testCase.probeError}, err))
		}
		if !slices.Equal(got, testCase.want) {
			t.Errorf("%s: %v, want %v", name, got, testCase.want)
		}
	}
}
