package gamestart

import "testing"

func TestStartScreenLayout(t *testing.T) {
	for _, tc := range []struct {
		name    string
		height  int
		content int
		phase   Phase
		want    StartScreenLayout
	}{
		{"normal", 58, 18, Waiting, StartScreenLayout{ContentY: 20, WarningY: 20}},
		{"dino with scores", 58, 18, Warning, StartScreenLayout{ContentY: 21, WarningY: 18, WarningRows: 2}},
		{"sharpshooter", 58, 16, Warning, StartScreenLayout{ContentY: 22, WarningY: 19, WarningRows: 2}},
		{"full leaderboard", 40, 27, Warning, StartScreenLayout{ContentY: 8, WarningY: 5, WarningRows: 2}},
		{"short terminal", 16, 27, Warning, StartScreenLayout{ContentY: 3, WarningRows: 2}},
		{"three rows", 3, 16, Warning, StartScreenLayout{ContentY: 2, WarningRows: 2}},
		{"two rows", 2, 16, Warning, StartScreenLayout{ContentY: 1, WarningRows: 1}},
		{"one row", 1, 16, Warning, StartScreenLayout{ContentY: 1, WarningRows: 1}},
		{"empty", 0, 16, Warning, StartScreenLayout{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := LayoutStartScreen(tc.height, tc.content, Status{Phase: tc.phase})
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
			if got.WarningRows > 0 && got.WarningY+got.WarningRows > got.ContentY {
				t.Fatal("warning overlaps game content")
			}
		})
	}
}
