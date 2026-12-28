package gamestart

import (
	"fmt"

	"glonk.dev/engine"
)

// DrawWarning overlays a two-line footer on the start screen. Its position
// depends on the actual terminal height, rather than a particular game's
// layout, so the warning also remains visible on short terminals.
func DrawWarning(fb *engine.FrameBuffer, status Status) {
	if status.Phase != Warning || fb.Width() <= 0 || fb.Height() <= 0 {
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
	if h == 1 {
		lines = lines[:1]
	}
	if len(lines) == 2 && len(lines[1]) > w {
		lines[1] = "ENTER / SPACE to start"
	}
	for i, line := range lines {
		y := h - len(lines) + i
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
