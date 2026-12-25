package executor

import "testing"

// TestParseID: an id that is not an unsigned 32-bit number, or is -1 (which chown leaves
// unchanged), is refused rather than wrapped into another user.
func TestParseID(t *testing.T) {
	tests := []struct {
		in      string
		want    int64
		wantErr bool
	}{
		{in: "0", want: 0},
		{in: "1000", want: 1000},
		{in: "2147483647", want: 2147483647},
		{in: "2147483648", want: 2147483648},
		{in: "4294967294", want: 4294967294}, // nobody on macOS
		{in: "4294967295", wantErr: true},
		{in: "4294967296", wantErr: true},
		{in: "-1", wantErr: true},
		{in: "abc", wantErr: true},
		{in: "", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := parseID(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseID(%q) error = %v, wantErr %v", tt.in, err, tt.wantErr)
			}
			if int64(got) != tt.want {
				t.Errorf("parseID(%q) = %d, want %d", tt.in, got, tt.want)
			}
		})
	}
}
