package gamestart

import (
	"fmt"

	"glonk.dev/engine"
)

// StartScreenLayout positions the warning immediately above the game's
// content, treating the two as one vertically centered block.
type StartScreenLayout struct {
	ContentY    int
	WarningY    int
	WarningRows int
}

// LayoutStartScreen reserves two warning rows and one blank separator when
// possible. On short terminals, the warning takes priority without covering
// the first row of game content.
func LayoutStartScreen(height, contentRows int, status Status) StartScreenLayout {
	if height <= 0 {
		return StartScreenLayout{}
	}
	contentRows = max(1, contentRows)
	rows, gap := 0, 0
	if status.Phase == Warning {
		switch {
		case height >= 4:
			rows, gap = 2, 1
		case height == 3:
			rows = 2
		default:
			rows = 1
		}
	}
	top := max(0, (height-contentRows-rows-gap)/2)
	return StartScreenLayout{
		ContentY:    top + rows + gap,
		WarningY:    top,
		WarningRows: rows,
	}
}

// DrawWarning paints the warning in the space reserved by LayoutStartScreen.
func DrawWarning(fb *engine.FrameBuffer, status Status, layout StartScreenLayout) {
	if status.Phase != Warning || layout.WarningRows == 0 || fb.Width() <= 0 || fb.Height() <= 0 {
		return
	}

	w, h := fb.Width(), fb.Height()
	seconds := status.RemainingSeconds
	countdown := fmt.Sprintf("%02d:%02d", seconds/60, seconds%60)
	heading := "START GAME WITHIN " + countdown
	if len(heading) > w {
		heading = "START " + countdown
	}
	if len(heading) > w {
		heading = countdown
	}

	lines := []string{heading, "ENTER / SPACE to start or auto-return to arcade"}
	if layout.WarningRows == 1 {
		lines = lines[:1]
	}
	if len(lines) == 2 && len(lines[1]) > w {
		lines[1] = "ENTER / SPACE to start"
	}
	for i, line := range lines {
		y := layout.WarningY + i
		if y < 0 || y >= h {
			continue
		}
		for x := 0; x < w; x++ {
			fb.Set(x, y, engine.Cell{
				Character:  ' ',
				Background: engine.RGB(8, 12, 20),
			})
		}
		runes := []rune(line)
		if len(runes) > w {
			runes = runes[:w]
		}
		fb.DrawText((w-len(runes))/2, y, string(runes), engine.RGB(251, 191, 36))
	}
}
