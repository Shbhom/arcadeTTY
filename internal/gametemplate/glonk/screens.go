package glonk

import (
	"fmt"

	"github.com/shubhom/arcadeTTY/internal/gamestart"
	"github.com/shubhom/arcadeTTY/internal/gametemplate"
	"glonk.dev/engine"
)

var (
	PrimaryColor = engine.RGB(125, 211, 252)
	SuccessColor = engine.RGB(74, 222, 128)
	WarningColor = engine.RGB(251, 191, 36)
	ErrorColor   = engine.RGB(248, 113, 113)
)

func Start(fb *engine.FrameBuffer, data gametemplate.StartScreen, context *gametemplate.StartContext, status gamestart.Status) {
	Fill(fb, 0, 0, fb.Width(), fb.Height(), engine.Cell{Character: ' ', Background: engine.RGB(8, 12, 20)})
	lines := []string{"ARCADE", data.Game.Name, data.Game.Description}
	if context != nil && len(context.Leaderboard) > 0 {
		lines = append(lines, "TOP 10")
		for i, entry := range context.Leaderboard {
			if i == 10 {
				break
			}
			lines = append(lines, fmt.Sprintf("%2d. %-14s %5d", i+1, gametemplate.Clip(entry.Username, 14), entry.Score))
		}
	}
	if context != nil && context.PersonalBest != nil {
		lines = append(lines, fmt.Sprintf("YOUR BEST: %d", *context.PersonalBest))
	}
	lines = append(lines, "")
	lines = append(lines, data.Instructions...)
	for _, control := range data.Controls {
		lines = append(lines, fmt.Sprintf("%s %s", join(control.Keys), control.Action))
	}
	lines = append(lines, "", "ENTER / SPACE to start", "ESC back to arcade")

	available := fb.Height()
	if available <= 0 {
		return
	}
	if len(lines) > available {
		lines = lines[:available]
	}
	y := max(0, (fb.Height()-len(lines))/2)
	if status.Phase == gamestart.Warning {
		seconds := status.RemainingSeconds
		warning := fmt.Sprintf("START GAME WITHIN %02d:%02d", seconds/60, seconds%60)
		if y > 1 {
			y -= 1
		}
		CenterText(fb, y, warning, WarningColor)
		y++
	}
	for i, line := range lines {
		color := TextColor
		if i == 0 {
			color = PrimaryColor
		} else if line == "ENTER / SPACE to start" {
			color = SuccessColor
		}
		CenterText(fb, y+i, line, color)
	}
}

func Result(fb *engine.FrameBuffer, data gametemplate.ResultScreen) {
	Fill(fb, 0, 0, fb.Width(), fb.Height(), engine.Cell{Character: ' ', Background: engine.RGB(8, 12, 20)})
	lines := []string{data.Title}
	if data.Description != "" {
		lines = append(lines, data.Description)
	}
	if data.Score != nil {
		lines = append(lines, fmt.Sprintf("SCORE: %d", data.Score.Value))
		if data.Score.NewBest {
			lines = append(lines, "NEW PERSONAL BEST")
		}
		if data.Score.PersonalBest != nil {
			lines = append(lines, fmt.Sprintf("PERSONAL BEST: %d", *data.Score.PersonalBest))
		}
		if data.Score.EstimatedRank != nil {
			lines = append(lines, fmt.Sprintf("RANK: #%d", *data.Score.EstimatedRank))
		}
	}
	for _, stat := range data.Statistics {
		lines = append(lines, fmt.Sprintf("%s: %s", stat.Label, stat.Value))
	}
	lines = append(lines, "", "R retry · ENTER retry · ESC back to arcade")
	if len(lines) > fb.Height() {
		lines = lines[:max(0, fb.Height())]
	}
	y := max(0, (fb.Height()-len(lines))/2)
	for i, line := range lines {
		color := TextColor
		if i == 0 {
			color = ErrorColor
		}
		CenterText(fb, y+i, line, color)
	}
}
