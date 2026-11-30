package version

import "testing"

func TestShort(t *testing.T) {
	tests := []struct {
		name    string
		version string
		commit  string
		want    string
	}{
		{"no commit", "v1.2.3", "none", "v1.2.3"},
		{"empty commit", "v1.2.3", "", "v1.2.3"},
		{"with commit", "v1.2.3", "abc1234", "v1.2.3-abc1234"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			oldV, oldC := Version, Commit
			defer func() { Version, Commit = oldV, oldC }()
			Version, Commit = tt.version, tt.commit
			if got := Short(); got != tt.want {
				t.Errorf("Short() = %q, want %q", got, tt.want)
			}
		})
	}
}
