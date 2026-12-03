package terminal

import "testing"

func TestValidateSize(t *testing.T) {
	cases := []struct {
		name       string
		cols, rows int
		wantErr    bool
	}{
		{"typical", 80, 24, false},
		{"at the limit", MaxColumns, MaxRows, false},
		{"too wide", MaxColumns + 1, 24, true},
		{"too tall", 80, MaxRows + 1, true},
		{"zero", 0, 24, true},
		{"negative", -1, 24, true},
		{"uint16 wrap", 65537, 2, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateSize(tc.cols, tc.rows)
			if (err != nil) != tc.wantErr {
				t.Fatalf("ValidateSize(%d, %d) = %v, want error=%v", tc.cols, tc.rows, err, tc.wantErr)
			}
		})
	}
}

// The option must not accept a size the PTY layer would reject: otherwise the
// mirror would be built from a request the validator never saw.
func TestWithInitialSizeRejectsOversized(t *testing.T) {
	term := &Terminal{}
	WithInitialSize(MaxColumns+1, MaxRows)(term)
	if cols, rows := term.Size(); cols != 0 || rows != 0 {
		t.Fatalf("oversized size was applied: %dx%d", cols, rows)
	}
	WithInitialSize(100, 40)(term)
	if cols, rows := term.Size(); cols != 100 || rows != 40 {
		t.Fatalf("valid size = %dx%d, want 100x40", cols, rows)
	}
}
