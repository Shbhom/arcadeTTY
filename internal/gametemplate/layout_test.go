package gametemplate

import "testing"

func TestSchemaRepresentsBothGames(t *testing.T) {
	dino := StartScreen{
		Game:         GameInfo{Name: "Dino Run", Description: "Endless cardboard desert"},
		Instructions: []string{"Dodge birds"},
		Controls:     []Control{{Keys: []string{"SPACE", "↑"}, Action: "Jump"}},
	}
	shooter := HUD{Statistics: []Statistic{
		{Label: "SCORE", Value: "452"},
		{Label: "ACCURACY", Value: "38%"},
	}}
	if dino.Game.Name == "" || len(shooter.Statistics) != 2 {
		t.Fatal("schemas must represent game-specific data")
	}
}

func TestPanelSizeHandlesEmptyAndLongStatistics(t *testing.T) {
	empty := PanelSize(nil)
	if empty.Width < 2 || empty.Height < 2 {
		t.Fatalf("empty panel = %+v", empty)
	}
	long := PanelSize([]Statistic{{Label: "A VERY LONG LABEL", Value: "A VERY LONG VALUE"}})
	if long.Width <= empty.Width || long.Height != 3 {
		t.Fatalf("long panel = %+v", long)
	}
}

func TestClipAndCenterStayWithinBounds(t *testing.T) {
	if got := Clip("abcdef", 3); got != "abc" {
		t.Fatalf("Clip = %q", got)
	}
	if got := Clip("abcdef", 0); got != "" {
		t.Fatalf("Clip zero = %q", got)
	}
	if got := Center(3, 10); got != 3 {
		t.Fatalf("Center = %d", got)
	}
	if got := Center(10, 3); got != 0 {
		t.Fatalf("Center constrained = %d", got)
	}
}

func TestPersonalBestPresenceDistinguishesZero(t *testing.T) {
	zero := 0
	if (&StartContext{PersonalBest: &zero}).PersonalBest == nil {
		t.Fatal("zero personal best must be present")
	}
	if (&StartContext{}).PersonalBest != nil {
		t.Fatal("missing personal best must remain absent")
	}
}

func TestLayoutBounds(t *testing.T) {
	got := Centered(Size{Width: 80, Height: 24}, Size{Width: 20, Height: 8})
	if got != (Rect{X: 30, Y: 8, Width: 20, Height: 8}) {
		t.Fatalf("Centered = %+v", got)
	}
	if got := Fit(Size{Width: 5, Height: 3}, Size{Width: 20, Height: 8}); got != (Size{Width: 5, Height: 3}) {
		t.Fatalf("Fit = %+v", got)
	}
	if got := Width("界"); got != 2 {
		t.Fatalf("Width = %d", got)
	}
}
