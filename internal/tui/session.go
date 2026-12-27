package tui

import (
	tea "charm.land/bubbletea/v2"
	dbstore "github.com/shubhom/arcadeTTY/internal/store"
)

// GameLauncher prepares a game execution command.
// GameLauncher creates a game admission request.
type GameLauncher func(
	user dbstore.User,
	slug string,
	gameName string,
) (*GameRequest, error)

// GameFinishedMsg reports the result of a game execution.
type GameFinishedMsg struct {
	Err      error
	GameSlug string
	Score    int
}

func NewError(msg string) tea.Model {
	return errorModel{
		msg: msg,
	}
}

func NewOnboarding(
	store *dbstore.Store,
	fingerprint string,
	publicKey string,
	launch GameLauncher,
) tea.Model {
	return newOnboardingModel(
		store,
		fingerprint,
		publicKey,
		launch,
	)
}

func NewMenu(
	store *dbstore.Store,
	user *dbstore.User,
	launch GameLauncher,
) tea.Model {
	return newMenuModel(
		store,
		user,
		launch,
	)
}
