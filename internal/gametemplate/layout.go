package gametemplate

import "github.com/mattn/go-runewidth"

type Rect struct {
	X, Y          int
	Width, Height int
}

type Size struct {
	Width  int
	Height int
}

func PanelSize(stats []Statistic) Size {
	width := 2
	for _, stat := range stats {
		n := runewidth.StringWidth(stat.Label) + runewidth.StringWidth(stat.Value) + 3
		if n > width {
			width = n
		}
	}
	return Size{Width: width, Height: len(stats) + 2}
}

func Clip(value string, width int) string {
	if width <= 0 {
		return ""
	}
	if runewidth.StringWidth(value) <= width {
		return value
	}
	return runewidth.Truncate(value, width, "")
}

func Center(content, width int) int {
	if width <= content {
		return 0
	}
	return (width - content) / 2
}

func Width(value string) int {
	return runewidth.StringWidth(value)
}

func Fit(value, bounds Size) Size {
	if value.Width < 0 {
		value.Width = 0
	}
	if value.Height < 0 {
		value.Height = 0
	}
	if bounds.Width < 0 {
		bounds.Width = 0
	}
	if bounds.Height < 0 {
		bounds.Height = 0
	}
	if value.Width > bounds.Width {
		value.Width = bounds.Width
	}
	if value.Height > bounds.Height {
		value.Height = bounds.Height
	}
	return value
}

func Centered(bounds, content Size) Rect {
	content = Fit(content, bounds)
	return Rect{
		X:      Center(content.Width, max(0, bounds.Width)),
		Y:      Center(content.Height, max(0, bounds.Height)),
		Width:  content.Width,
		Height: content.Height,
	}
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
