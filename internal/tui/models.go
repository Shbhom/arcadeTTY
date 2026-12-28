package tui

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/shubhom/arcadeTTY/internal/gamestart"
	"github.com/shubhom/arcadeTTY/internal/lifecycle"
	dbstore "github.com/shubhom/arcadeTTY/internal/store"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

type windowSized struct {
	width  int
	height int
}

// resize only accepts valid dimensions. Bubble Tea can send a zero-sized
// WindowSizeMsg when returning from tea.Exec or during terminal handoff,
// and blindly assigning that would zero out our centering dimensions.
func (w *windowSized) resize(msg tea.WindowSizeMsg) {
	if msg.Width > 0 {
		w.width = msg.Width
	}
	if msg.Height > 0 {
		w.height = msg.Height
	}
}

func (w windowSized) center(content string) string {
	if w.width <= 0 || w.height <= 0 {
		return content
	}
	return lipgloss.Place(
		w.width, w.height,
		lipgloss.Center, lipgloss.Center,
		content,
	)
}

type cursorBlinkMsg struct{}

func blinkCmd() tea.Cmd {
	return tea.Tick(530*time.Millisecond, func(time.Time) tea.Msg {
		return cursorBlinkMsg{}
	})
}

// requestWindowSizeCmd wraps tea.RequestWindowSize (which is a tea.Msg in
// Bubble Tea v2) into a tea.Cmd so it can be returned from Init/Update.
func requestWindowSizeCmd() tea.Cmd {
	return func() tea.Msg {
		return tea.RequestWindowSize()
	}
}

func renderView(content string) tea.View {
	v := tea.NewView(content)
	v.AltScreen = true
	return v
}

//
// Error screen
//

type errorModel struct {
	windowSized
	msg string
}

func (m errorModel) Init() tea.Cmd { return requestWindowSizeCmd() }

func (m errorModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.resize(msg)
		return m, nil
	case tea.KeyPressMsg:
		switch msg.String() {
		case "ctrl+c", "q", "enter":
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m errorModel) View() tea.View {
	var b strings.Builder
	b.WriteString(errorStyle.Render("✗ " + m.msg))
	b.WriteString("\n\n")
	b.WriteString(keyHints("q", "quit"))
	return renderView(m.center(b.String()))
}

//
// Onboarding
//

type onboardingModel struct {
	windowSized
	store         *dbstore.Store
	launch        GameLauncher
	fingerprint   string
	publicKey     string
	username      string
	errMsg        string
	cursorVisible bool
}

func newOnboardingModel(
	store *dbstore.Store,
	fingerprint string,
	publicKey string,
	launch GameLauncher,
	ws ...windowSized,
) *onboardingModel {
	var size windowSized
	if len(ws) > 0 {
		size = ws[0]
	}
	return &onboardingModel{
		windowSized:   size,
		store:         store,
		launch:        launch,
		fingerprint:   fingerprint,
		publicKey:     publicKey,
		cursorVisible: true,
	}
}

func (m *onboardingModel) Init() tea.Cmd {
	return tea.Batch(blinkCmd(), requestWindowSizeCmd())
}

func (m *onboardingModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.resize(msg)
		return m, nil
	case cursorBlinkMsg:
		m.cursorVisible = !m.cursorVisible
		return m, blinkCmd()
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m *onboardingModel) handleKey(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "ctrl+c", "esc":
		return m, tea.Quit

	case "enter":
		username := m.username
		if err := dbstore.ValidateUsername(username); err != nil {
			m.errMsg = err.Error()
			return m, nil
		}
		user, err := m.store.CreateUser(
			context.Background(),
			m.fingerprint,
			m.publicKey,
			username,
		)
		if err != nil {
			if errors.Is(err, dbstore.ErrUsernameTaken) {
				m.errMsg = "That username is already taken"
			} else if errors.Is(err, dbstore.ErrIdentityRegistered) {
				m.errMsg = "This SSH key is already registered. Reconnect to continue."
			} else if errors.Is(err, dbstore.ErrInvalidUsername) {
				m.errMsg = dbstore.ErrInvalidUsername.Error()
			} else {
				log.Printf("[store] account creation failed: %q", err.Error())
				m.errMsg = "Could not create account"
			}
			return m, nil
		}
		return newMenuModel(m.store, user, m.launch, m.windowSized), nil

	case "backspace", "ctrl+h":
		if len(m.username) > 0 {
			m.username = m.username[:len(m.username)-1]
			m.errMsg = ""
		}

	default:
		if key.Text != "" {
			username, err := appendUsernameText(m.username, key.Text)
			if err != nil {
				m.errMsg = dbstore.ErrInvalidUsername.Error()
				return m, nil
			}
			m.username = username
			m.errMsg = ""
		}
	}
	return m, nil
}

func (m *onboardingModel) View() tea.View {
	var b strings.Builder

	b.WriteString(renderBanner())
	b.WriteString("\n")
	b.WriteString(bannerSubtitleStyle.Render("  games · high scores · terminal vibes"))
	b.WriteString("\n\n")
	b.WriteString(divider())
	b.WriteString("\n\n")

	b.WriteString(headingStyle.Render("Welcome, traveler"))
	b.WriteString("\n\n")
	b.WriteString(subheadingStyle.Render("This SSH key isn't registered yet."))
	b.WriteString("\n")
	b.WriteString(subheadingStyle.Render("Pick a display name — it doesn't need to match your SSH login."))
	b.WriteString("\n\n")

	boxStyle := inputBoxStyle
	if m.errMsg != "" {
		boxStyle = inputBoxErrorStyle
	}

	input := ""
	if m.username == "" {
		input = placeholderStyle.Render("choose a username")
	} else {
		input = m.username
	}

	cur := " "
	if m.cursorVisible {
		cur = cursorStyle.Render("▌")
	}

	b.WriteString(boxStyle.Render(input + cur))

	if m.errMsg != "" {
		b.WriteString("\n")
		b.WriteString(errorStyle.Render("✗ " + m.errMsg))
	}

	b.WriteString("\n\n")
	b.WriteString(keyHints("enter", "create account", "ctrl+c", "quit"))

	return renderView(m.center(b.String()))
}

//
// Main menu
//

type menuItemKind int

const (
	itemGame menuItemKind = iota
	itemScores
	itemRename
	itemQuit
)

type menuItem struct {
	label string
	kind  menuItemKind
	slug  string
}

type menuModel struct {
	windowSized
	pendingGame *GameRequest
	gameRunning bool
	store       *dbstore.Store
	launch      GameLauncher
	user        *dbstore.User
	items       []menuItem
	cursor      int
	gameCount   int
	notice      string
}

func newMenuModel(store *dbstore.Store, user *dbstore.User, launch GameLauncher, ws ...windowSized) *menuModel {
	var size windowSized
	if len(ws) > 0 {
		size = ws[0]
	}
	m := &menuModel{
		windowSized: size,
		store:       store,
		user:        user,
		launch:      launch,
	}
	m.reload()
	return m
}

func (m *menuModel) reload() {
	m.items = nil
	m.gameCount = 0
	m.notice = ""

	games, err := m.store.ListGames(context.Background())
	if err != nil {
		m.notice = "Could not load games"
	} else {
		for _, g := range games {
			m.items = append(m.items, menuItem{
				label: g.Name,
				kind:  itemGame,
				slug:  g.Slug,
			})
			m.gameCount++
		}
	}

	m.items = append(m.items,
		menuItem{label: "High Scores", kind: itemScores},
		menuItem{label: "Change Username", kind: itemRename},
		menuItem{label: "Quit", kind: itemQuit},
	)

	if m.cursor >= len(m.items) {
		m.cursor = len(m.items) - 1
	}
}

func (m *menuModel) Init() tea.Cmd {
	return requestWindowSizeCmd()
}

func (m *menuModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.resize(msg)
		return m, nil

	case GameFinishedMsg:
		m.gameRunning = false

		if errors.Is(msg.Err, gamestart.ErrStartTimeout) {
			log.Printf("[game] start-screen time limit reached: %q", msg.Err.Error())
			m.notice = "Game did not start in time. Please select a game to play again."
			return m, requestWindowSizeCmd()
		}

		if errors.Is(msg.Err, lifecycle.ErrGameExecutionTimeout) {
			log.Printf("[game] execution time limit reached: %q", msg.Err.Error())
			m.notice = "Game time limit reached. Please select a game to play again."
			return m, requestWindowSizeCmd()
		}

		if msg.Err != nil {
			log.Printf("[game] game execution failed: %q", msg.Err.Error())
			m.notice = "Game exited unexpectedly. Please try again."
			return m, requestWindowSizeCmd()
		}
		if msg.Score <= 0 || msg.GameSlug == "" {
			m.notice = ""
			return m, requestWindowSizeCmd()
		}

		submission, serr := m.store.SubmitScore(
			context.Background(),
			m.user.ID,
			msg.GameSlug,
			msg.Score,
		)
		if serr != nil {
			log.Printf("[store] score submission failed: %q", serr.Error())
			m.notice = "Could not save score. Please try again."
			return m, requestWindowSizeCmd()
		}
		if submission.NewPersonalBest {
			m.notice = fmt.Sprintf("✓ Personal best saved: %d points (#%d)", submission.PersonalBest, submission.Rank)
		} else {
			m.notice = fmt.Sprintf("Score %d · Personal best %d", msg.Score, submission.PersonalBest)
		}
		return m, requestWindowSizeCmd()

	case tea.KeyPressMsg:
		return m.handleKey(msg)

	case gameQueueReadyMsg:
		return m, m.acceptGameRequest(msg.request)

	case gameQueueTickMsg:
		if m.pendingGame != msg.request {
			return m, nil
		}

		return m, tickGameQueue(msg.request)
	}
	return m, nil
}

func (m *menuModel) handleKey(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.pendingGame != nil {
		return m, m.handleGameQueueKey(key.String())
	}

	if m.gameRunning {
		if key.String() == "ctrl+c" {
			return m, tea.Quit
		}

		return m, nil
	}
	switch key.String() {
	case "ctrl+c", "q":
		return m, tea.Quit

	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}

	case "down", "j":
		if m.cursor < len(m.items)-1 {
			m.cursor++
		}

	case "enter":
		item := m.items[m.cursor]
		switch item.kind {
		case itemGame:
			return m, m.beginGameQueue(item.slug, item.label)

		case itemScores:
			return newScoresModel(m.store, m.user, m.launch, m.windowSized), nil

		case itemRename:
			return newRenameModel(m.store, m.user, m.launch, m.windowSized), nil

		case itemQuit:
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m *menuModel) View() tea.View {
	if m.pendingGame != nil {
		return m.gameQueueView()
	}
	var b strings.Builder

	header := lipgloss.JoinHorizontal(
		lipgloss.Bottom,
		renderBanner(),
		"  ",
		userBadgeStyle.Render("@"+m.user.Username),
	)
	b.WriteString(header)
	b.WriteString("\n\n")
	b.WriteString(divider())
	b.WriteString("\n\n")

	if m.gameCount == 0 {
		b.WriteString(mutedStyle.Render("No games registered yet."))
		b.WriteString("\n\n")
	}

	for i, item := range m.items {
		if i > 0 && m.items[i-1].kind == itemGame && item.kind != itemGame {
			b.WriteString("\n")
		}

		style := menuItemStyle
		prefix := "  "
		if i == m.cursor {
			style = menuItemSelectedStyle
			prefix = "▸ "
		}

		b.WriteString(style.Render(prefix + item.label))
		b.WriteString("\n")
	}

	if m.notice != "" {
		b.WriteString("\n")
		b.WriteString(warningStyle.Render("! " + m.notice))
		b.WriteString("\n")
	}

	b.WriteString("\n")
	b.WriteString(divider())
	b.WriteString("\n")
	b.WriteString(keyHints("↑↓", "navigate", "enter", "select", "q", "quit"))

	return renderView(m.center(b.String()))
}

//
// High scores (tabbed leaderboard)
//

type scoresModel struct {
	windowSized
	store  *dbstore.Store
	launch GameLauncher
	user   *dbstore.User

	games     []dbstore.GameRow
	activeTab int
	scores    map[string][]dbstore.ScoreWithName
	userBests map[string]int
	errMsg    string
}

func newScoresModel(store *dbstore.Store, user *dbstore.User, launch GameLauncher, ws ...windowSized) *scoresModel {
	var size windowSized
	if len(ws) > 0 {
		size = ws[0]
	}

	m := &scoresModel{
		windowSized: size,
		store:       store,
		launch:      launch,
		user:        user,
		scores:      make(map[string][]dbstore.ScoreWithName),
		userBests:   make(map[string]int),
	}

	games, err := store.ListGames(context.Background())
	if err != nil {
		log.Printf("[store] high-score lookup failed: %q", err.Error())
		m.errMsg = "Could not load high scores"
		return m
	}
	m.games = games

	for _, g := range games {
		rows, err := store.TopScoresWithNames(context.Background(), g.Slug, 10)
		if err != nil {
			log.Printf("[store] high-score lookup failed: %q", err.Error())
			m.errMsg = "Could not load high scores"
			return m
		}
		m.scores[g.Slug] = rows

		best, err := store.UserBestForGame(context.Background(), user.ID, g.Slug)
		if err != nil {
			log.Printf("[store] high-score lookup failed: %q", err.Error())
			m.errMsg = "Could not load high scores"
			return m
		}
		m.userBests[g.Slug] = best
	}

	return m
}

func (m *scoresModel) Init() tea.Cmd {
	return requestWindowSizeCmd()
}

func (m *scoresModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.resize(msg)
		return m, nil

	case tea.KeyPressMsg:
		switch msg.String() {
		case "ctrl+c":
			return m, tea.Quit

		case "esc", "q", "backspace":
			return newMenuModel(m.store, m.user, m.launch, m.windowSized), nil

		case "left", "h":
			if m.activeTab > 0 {
				m.activeTab--
			}

		case "right", "l":
			if m.activeTab < len(m.games)-1 {
				m.activeTab++
			}

		case "tab":
			if len(m.games) > 0 {
				m.activeTab = (m.activeTab + 1) % len(m.games)
			}

		case "shift+tab":
			if len(m.games) > 0 {
				m.activeTab = (m.activeTab - 1 + len(m.games)) % len(m.games)
			}

		case "1", "2", "3", "4", "5", "6", "7", "8", "9":
			idx := int(msg.String()[0] - '1')
			if idx >= 0 && idx < len(m.games) {
				m.activeTab = idx
			}
		}
	}
	return m, nil
}

func (m *scoresModel) View() tea.View {
	var b strings.Builder

	b.WriteString(headingStyle.Render("High Scores"))
	b.WriteString("\n\n")

	if m.errMsg != "" {
		b.WriteString(errorStyle.Render("✗ " + m.errMsg))
		b.WriteString("\n\n")
		b.WriteString(keyHints("esc", "back", "ctrl+c", "quit"))
		return renderView(m.center(b.String()))
	}

	if len(m.games) == 0 {
		b.WriteString(mutedStyle.Render("No games registered yet."))
		b.WriteString("\n\n")
		b.WriteString(keyHints("esc", "back", "ctrl+c", "quit"))
		return renderView(m.center(b.String()))
	}

	var tabs []string
	for i, g := range m.games {
		tabs = append(tabs, renderTab(g.Name, i == m.activeTab))
	}
	b.WriteString(lipgloss.JoinHorizontal(lipgloss.Top, tabs...))
	b.WriteString("\n\n")

	game := m.games[m.activeTab]
	rows := m.scores[game.Slug]

	if len(rows) == 0 {
		b.WriteString(mutedStyle.Render("No scores yet for " + game.Name + ". Be the first!"))
	} else {
		b.WriteString(tableHeaderStyle.Width(4).Render("#"))
		b.WriteString(tableHeaderStyle.Width(28).Render("PLAYER"))
		b.WriteString(tableHeaderStyle.Width(12).Align(lipgloss.Right).Render("SCORE"))
		b.WriteString("\n")
		b.WriteString(divider())
		b.WriteString("\n")

		for i, r := range rows {
			rank := fmt.Sprintf("%d", i+1)
			rankStyle := rankNormal
			switch i {
			case 0:
				rankStyle = rankGold
			case 1:
				rankStyle = rankSilver
			case 2:
				rankStyle = rankBronze
			}

			isUser := r.Username == m.user.Username

			b.WriteString(lipgloss.NewStyle().Width(4).Render(rankStyle.Render(rank)))

			nameStyle := lipgloss.NewStyle().Width(28)
			if isUser {
				nameStyle = nameStyle.Foreground(colSuccess).Bold(true)
			}
			b.WriteString(nameStyle.Render(r.Username))

			b.WriteString(
				lipgloss.NewStyle().
					Width(12).
					Align(lipgloss.Right).
					Render(scoreValueStyle.Render(fmt.Sprintf("%d", r.Score))),
			)
			b.WriteString("\n")
		}
	}

	if best := m.userBests[game.Slug]; best > 0 {
		b.WriteString("\n")
		b.WriteString(subheadingStyle.Render("Your personal best: "))
		b.WriteString(scoreValueStyle.Render(fmt.Sprintf("%d", best)))
	}

	b.WriteString("\n\n")
	b.WriteString(divider())
	b.WriteString("\n")

	if len(m.games) > 1 {
		b.WriteString(keyHints(
			"←→", "switch game",
			"1-9", "jump to tab",
			"esc", "back",
			"ctrl+c", "quit",
		))
	} else {
		b.WriteString(keyHints("esc", "back", "ctrl+c", "quit"))
	}

	return renderView(m.center(b.String()))
}

//
// Rename username
//

type renameModel struct {
	windowSized
	store         *dbstore.Store
	launch        GameLauncher
	user          *dbstore.User
	username      string
	errMsg        string
	cursorVisible bool
}

func newRenameModel(store *dbstore.Store, user *dbstore.User, launch GameLauncher, ws ...windowSized) *renameModel {
	var size windowSized
	if len(ws) > 0 {
		size = ws[0]
	}
	return &renameModel{
		windowSized:   size,
		store:         store,
		launch:        launch,
		user:          user,
		username:      user.Username,
		cursorVisible: true,
	}
}

func (m *renameModel) Init() tea.Cmd {
	return tea.Batch(blinkCmd(), requestWindowSizeCmd())
}

func (m *renameModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.resize(msg)
		return m, nil
	case cursorBlinkMsg:
		m.cursorVisible = !m.cursorVisible
		return m, blinkCmd()
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m *renameModel) handleKey(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "ctrl+c":
		return m, tea.Quit

	case "esc":
		return newMenuModel(m.store, m.user, m.launch, m.windowSized), nil

	case "enter":
		username := m.username
		if err := dbstore.ValidateUsername(username); err != nil {
			m.errMsg = err.Error()
			return m, nil
		}
		if err := m.store.UpdateUsername(
			context.Background(),
			m.user.ID,
			username,
		); err != nil {
			if errors.Is(err, dbstore.ErrUsernameTaken) {
				m.errMsg = "That username is already taken"
			} else if errors.Is(err, dbstore.ErrInvalidUsername) {
				m.errMsg = dbstore.ErrInvalidUsername.Error()
			} else {
				log.Printf("[store] username update failed: %q", err.Error())
				m.errMsg = "Could not update username"
			}
			return m, nil
		}
		m.user.Username = username
		return newMenuModel(m.store, m.user, m.launch, m.windowSized), nil

	case "backspace", "ctrl+h":
		if len(m.username) > 0 {
			m.username = m.username[:len(m.username)-1]
			m.errMsg = ""
		}

	default:
		if key.Text != "" {
			username, err := appendUsernameText(m.username, key.Text)
			if err != nil {
				m.errMsg = dbstore.ErrInvalidUsername.Error()
				return m, nil
			}
			m.username = username
			m.errMsg = ""
		}
	}
	return m, nil
}

func (m *renameModel) View() tea.View {
	var b strings.Builder

	header := lipgloss.JoinHorizontal(
		lipgloss.Bottom,
		renderBanner(),
		"  ",
		userBadgeStyle.Render("@"+m.user.Username),
	)
	b.WriteString(header)
	b.WriteString("\n\n")
	b.WriteString(divider())
	b.WriteString("\n\n")

	b.WriteString(headingStyle.Render("Change Username"))
	b.WriteString("\n\n")

	fmt.Fprintf(&b, "%s %s\n\n",
		subheadingStyle.Render("Current:"),
		m.user.Username,
	)

	boxStyle := inputBoxStyle
	if m.errMsg != "" {
		boxStyle = inputBoxErrorStyle
	}

	input := m.username
	if input == "" {
		input = placeholderStyle.Render("new username")
	}

	cur := " "
	if m.cursorVisible {
		cur = cursorStyle.Render("▌")
	}

	b.WriteString(subheadingStyle.Render("New:"))
	b.WriteString("\n")
	b.WriteString(boxStyle.Render(input + cur))

	if m.errMsg != "" {
		b.WriteString("\n")
		b.WriteString(errorStyle.Render("✗ " + m.errMsg))
	}

	b.WriteString("\n\n")
	b.WriteString(keyHints("enter", "save", "esc", "cancel", "ctrl+c", "quit"))

	return renderView(m.center(b.String()))
}
