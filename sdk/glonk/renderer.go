// Package glonk exposes ArcadeTTY's standard screens for Glonk games.
package glonk

import (
	internal "github.com/shubhom/arcadeTTY/internal/gametemplate/glonk"
	"github.com/shubhom/arcadeTTY/sdk"
	"glonk.dev/engine"
)

func Start(fb *engine.FrameBuffer, data sdk.StartScreen, context *sdk.StartContext, status sdk.Status) {
	internal.Start(fb, data, context, status)
}

func HUD(fb *engine.FrameBuffer, x, y int, data sdk.HUD) sdk.Size {
	return internal.HUD(fb, x, y, data)
}

func Result(fb *engine.FrameBuffer, data sdk.ResultScreen) {
	internal.Result(fb, data)
}

func ControlsFooter(fb *engine.FrameBuffer, controls []sdk.Control) {
	internal.ControlsFooter(fb, controls)
}
