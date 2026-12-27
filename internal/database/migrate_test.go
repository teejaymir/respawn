package database

import (
	"slices"
	"testing"
)

// TestFindUnknownVersions checks the detection of a foreign migration state.
func TestFindUnknownVersions(t *testing.T) {
	available := []string{"0001_accounts", "0002_site_settings", "0003_media"}
	tests := []struct {
		name    string
		applied []string
		want    []string
	}{
		{"leere Datenbank", nil, nil},
		{"teilweise eingespielt", []string{"0001_accounts"}, nil},
		{"alles eingespielt", available, nil},
		{"alter Stand", []string{"0001_auth", "0002_site_settings", "0025_sponsors"}, []string{"0001_auth", "0025_sponsors"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := findUnknownVersions(test.applied, available); !slices.Equal(got, test.want) {
				t.Errorf("findUnknownVersions(%v) = %v, want %v", test.applied, got, test.want)
			}
		})
	}
}
