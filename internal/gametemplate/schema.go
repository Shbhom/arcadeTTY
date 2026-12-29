package gametemplate

type Control struct {
	Keys   []string
	Action string
}

type Statistic struct {
	Label    string
	Value    string
	Emphasis bool
}

type GameInfo struct {
	Name        string
	Description string
}

type StartScreen struct {
	Game         GameInfo
	Instructions []string
	Controls     []Control
}

type LeaderboardEntry struct {
	Username string
	Score    int
}

type StartContext struct {
	Player       string
	Leaderboard  []LeaderboardEntry
	PersonalBest *int
}

type HUD struct {
	Statistics []Statistic
}

type ScoreSummary struct {
	Value         int
	PersonalBest  *int
	EstimatedRank *int
	NewBest       bool
}

type ResultScreen struct {
	Title       string
	Description string
	Score       *ScoreSummary
	Statistics  []Statistic
}
