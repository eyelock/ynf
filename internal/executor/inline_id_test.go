package executor

import "testing"

func TestParseID(t *testing.T) {
	tests := []struct {
		in      string
		want    uint32
		wantErr bool
	}{
		{in: "1000", want: 1000},
		{in: "0", want: 0},
		{in: "4294967295", want: 4294967295},
		{in: "-1", wantErr: true},         // would wrap to 4294967295 through uint32(int)
		{in: "4294967296", wantErr: true}, // would wrap to 0, root
		{in: "abc", wantErr: true},        // Atoi's ignored error used to make this 0, root
		{in: "", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := parseID(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseID(%q) error = %v, wantErr %v", tt.in, err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("parseID(%q) = %d, want %d", tt.in, got, tt.want)
			}
		})
	}
}
