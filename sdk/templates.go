package sdk

import "github.com/shubhom/arcadeTTY/internal/gametemplate"

type Size = gametemplate.Size
type Rect = gametemplate.Rect

func PanelSize(stats []Statistic) Size    { return gametemplate.PanelSize(stats) }
func Clip(value string, width int) string { return gametemplate.Clip(value, width) }
func Width(value string) int              { return gametemplate.Width(value) }
func Center(content, width int) int       { return gametemplate.Center(content, width) }
func Centered(bounds, content Size) Rect  { return gametemplate.Centered(bounds, content) }
