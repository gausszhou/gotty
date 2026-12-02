package terminal

import "fmt"

// Geometry limits for a session terminal.
//
// The screen mirror keeps two cols×rows cell grids per session (main and
// alternate screen) and the history ring keeps up to `scrollback` lines of
// cols cells, so a client-supplied size is a direct memory multiplier: at
// 65535×65535 the two grids alone would ask for ~962 GB. The PTY itself
// narrows the winsize to uint16, which is also why an uncapped value could
// make the PTY and the mirror disagree.
//
// 512 columns × 256 rows stays far below 2^16 (so a validated size can never
// be truncated) while remaining generous for real terminals — tmux on a 4K
// screen is roughly 400 columns. One session's grids are then bounded at
// 512*256*112 B ≈ 14.7 MB per screen, ~29 MB for both.
const (
	MaxColumns = 512
	MaxRows    = 256
)

// ValidateSize reports whether cols×rows is an acceptable terminal geometry.
func ValidateSize(cols, rows int) error {
	if cols < 1 || rows < 1 {
		return fmt.Errorf("terminal size must be positive, got %dx%d", cols, rows)
	}
	if cols > MaxColumns || rows > MaxRows {
		return fmt.Errorf("terminal size %dx%d exceeds the maximum of %dx%d", cols, rows, MaxColumns, MaxRows)
	}
	return nil
}
