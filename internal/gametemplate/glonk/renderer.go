package glonk

import (
	"fmt"
	"strings"

	"github.com/mattn/go-runewidth"
	"github.com/shubhom/arcadeTTY/internal/gametemplate"
	"glonk.dev/engine"
)

var (
	BorderColor = engine.RGB(51, 65, 85)
	PanelColor  = engine.RGB(15, 23, 42)
	TextColor   = engine.RGB(210, 215, 225)
	MutedColor  = engine.RGB(107, 114, 128)
)

func Fill(fb *engine.FrameBuffer, x, y, width, height int, cell engine.Cell) {
	for row := y; row < y+height; row++ {
		for col := x; col < x+width; col++ {
			if col >= 0 && row >= 0 && col < fb.Width() && row < fb.Height() {
				fb.Set(col, row, cell)
			}
		}
	}
}

func Text(fb *engine.FrameBuffer, x, y int, value string, color engine.Color) {
	if x >= fb.Width() || y < 0 || y >= fb.Height() {
		return
	}
	if x < 0 {
		value = gametemplate.Clip(value, gametemplate.Width(value)+x)
		x = 0
	}
	value = gametemplate.Clip(value, fb.Width()-x)
	fb.DrawText(x, y, value, color)
}

func CenterText(fb *engine.FrameBuffer, y int, value string, color engine.Color) {
	value = gametemplate.Clip(value, fb.Width())
	Text(fb, gametemplate.Center(gametemplate.Width(value), fb.Width()), y, value, color)
}

func Panel(fb *engine.FrameBuffer, x, y int, size gametemplate.Size) {
	Fill(fb, x, y, size.Width, size.Height,
		engine.Cell{Character: ' ', Background: PanelColor})
	fb.DrawBox(x, y, size.Width, size.Height, BorderColor)
}

func HUD(fb *engine.FrameBuffer, x, y int, data gametemplate.HUD) gametemplate.Size {
	size := gametemplate.PanelSize(data.Statistics)
	if x+size.Width > fb.Width() {
		x = fb.Width() - size.Width
	}
	if x < 0 {
		x = 0
	}
	Panel(fb, x, y, size)
	labelWidth := 0
	for _, stat := range data.Statistics {
		if width := runewidth.StringWidth(stat.Label); width > labelWidth {
			labelWidth = width
		}
	}
	for i, stat := range data.Statistics {
		label := gametemplate.Clip(stat.Label, size.Width-3)
		value := gametemplate.Clip(stat.Value, size.Width-3-runewidth.StringWidth(label))
		row := label + strings.Repeat(" ", max(0, labelWidth-runewidth.StringWidth(label))) + " " + value
		Text(fb, x+1, y+1+i, row, TextColor)
	}
	return size
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func ControlsFooter(fb *engine.FrameBuffer, controls []gametemplate.Control) {
	parts := make([]string, 0, len(controls)+1)
	for _, control := range controls {
		parts = append(parts, fmt.Sprintf("%s %s", join(control.Keys), control.Action))
	}
	parts = append(parts, "ESC back to arcade")
	CenterText(fb, fb.Height()-2, join(parts), MutedColor)
}

func join(values []string) string {
	result := ""
	for i, value := range values {
		if i > 0 {
			result += " · "
		}
		result += value
	}
	return result
}
