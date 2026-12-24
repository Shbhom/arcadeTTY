// Command dino is a terminal endless runner in the style of the Chrome
// Dinosaur Game.
//
// SPACE or UP jumps. DOWN ducks. ESC quits.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"time"

	"glonk.dev/engine"
	"glonk.dev/geometry"
	"glonk.dev/sprite"
)

const (
	// Sprite sizes (cells)
	dinoW     = 6.0
	dinoRunH  = 4.0
	dinoDuckH = 3.0

	smallCactusW = 3.0
	smallCactusH = 4.0
	largeCactusW = 5.0
	largeCactusH = 6.0
	pteroW       = 5.0
	pteroH       = 2.0

	// Physics (cells / second)
	gravity      = 55.0
	jumpVelocity = 25.0 // peak ≈ jumpVelocity² / (2*gravity) ≈ 5.7 cells
	baseSpeed    = 10.0
	maxSpeed     = 24.0
	speedRamp    = 0.22
	spawnEvery   = 1.55
)

var (
	colPrimary = engine.RGB(125, 211, 252)
	colSuccess = engine.RGB(74, 222, 128)
	colError   = engine.RGB(248, 113, 113)
	colWarning = engine.RGB(251, 191, 36)
	colMuted   = engine.RGB(107, 114, 128)
	colBody    = engine.RGB(210, 215, 225)
	colBright  = engine.RGB(240, 245, 250)
	colGold    = engine.RGB(251, 191, 36)
	colGround  = engine.RGB(71, 85, 105)
	colSurface = engine.RGB(15, 23, 42)
	colBorder  = engine.RGB(51, 65, 85)
)

// ----- arcade context -----

type arcadeTopScore struct {
	Username string `json:"username"`
	Score    int    `json:"score"`
}

type arcadeContext struct {
	Game      string           `json:"game"`
	GameName  string           `json:"gameName"`
	User      string           `json:"user"`
	TopScores []arcadeTopScore `json:"topScores"`
	UserBest  int              `json:"userBest"`
}

func loadArcadeContext() *arcadeContext {
	path := os.Getenv("ARCADE_CONTEXT_FILE")
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var ctx arcadeContext
	if err := json.Unmarshal(data, &ctx); err != nil {
		return nil
	}
	return &ctx
}

func computeRank(myScore int, topScores []arcadeTopScore) int {
	if len(topScores) >= 10 && myScore <= topScores[9].Score {
		return 0
	}
	rank := 1
	for _, s := range topScores {
		if s.Score > myScore {
			rank++
		} else {
			break
		}
	}
	return rank
}

// ----- compact sprites (inspired by go-dinorun) -----

var (
	dinoRunFrames  []*sprite.Frame
	dinoDuckFrame  *sprite.Frame
	dinoJumpFrame  *sprite.Frame
	dinoCrashFrame *sprite.Frame
	cactusSmall    []*sprite.Frame
	cactusLarge    []*sprite.Frame
	pteroFrames    []*sprite.Frame
)

func blockFrame(style engine.Cell, lines ...string) *sprite.Frame {
	maxW := 0
	for _, l := range lines {
		if len([]rune(l)) > maxW {
			maxW = len([]rune(l))
		}
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		r := []rune(l)
		if len(r) < maxW {
			r = append(r, []rune(strings.Repeat(" ", maxW-len(r)))...)
		}
		out[i] = string(r)
	}
	return sprite.FromLines(style, out...)
}

func initSprites() {
	dinoStyle := engine.Cell{Foreground: colSuccess}

	// 6x4 T-Rex silhouette: head top-right, tail left, two legs.
	dinoRunFrames = []*sprite.Frame{
		blockFrame(dinoStyle,
			"  ▄▄▄▄",
			"  ███▀",
			"▀█████",
			" ██ ██",
		),
		blockFrame(dinoStyle,
			"  ▄▄▄▄",
			"  ███▀",
			"▀█████",
			"  ██  ",
		),
	}
	dinoJumpFrame = blockFrame(dinoStyle,
		"  ▄▄▄▄",
		"  ███▀",
		"▀█████",
		" ██ █ ",
	)
	dinoDuckFrame = blockFrame(dinoStyle,
		"▄▄▄▄▄▄",
		"██████",
		" ██ ██",
	)
	dinoCrashFrame = blockFrame(dinoStyle,
		"  ▄▄▄▄",
		"  ██▀█",
		"▀█████",
		"  ██  ",
	)

	cactusStyle := engine.Cell{Foreground: colError}
	cactusSmall = []*sprite.Frame{
		blockFrame(cactusStyle,
			" █ ",
			"███",
			" █ ",
			" █ ",
		),
		blockFrame(cactusStyle,
			" █ ",
			" ██",
			" █ ",
			" █ ",
		),
	}
	cactusLarge = []*sprite.Frame{
		blockFrame(cactusStyle,
			"  █  ",
			" ██  ",
			"  █ █",
			"  ██ ",
			"  █  ",
			"  █  ",
		),
		blockFrame(cactusStyle,
			"  █  ",
			"  ██ ",
			" █ █ ",
			"  ██ ",
			"  █  ",
			"  █  ",
		),
	}

	pteroStyle := engine.Cell{Foreground: colWarning}
	pteroFrames = []*sprite.Frame{
		blockFrame(pteroStyle,
			"█▄ ▄█",
			" ███ ",
		),
		blockFrame(pteroStyle,
			" ██  ",
			"█████",
			"  █  ",
		),
	}
}

// ----- game -----

const (
	phaseStart = iota
	phasePlaying
	phaseOver
)

type obstacle struct {
	sprite *sprite.Sprite
	w      float64
	h      float64
}

type game struct {
	ctx *arcadeContext

	phase    int
	elapsed  float64
	distance float64
	speed    float64
	best     int

	groundLineY float64
	screenW     float64
	screenH     float64

	// Dino state
	dinoY    float64 // top row of dino sprite
	dinoVy   float64
	onGround bool
	ducking  bool
	crash    bool
	runAnim  *sprite.Animation

	// Obstacles
	obstacles  []*obstacle
	spawnTimer float64
	rng        *rand.Rand

	// Layer (recreated each frame so restarts never leave trails)
	worldLayer *sprite.Layer
}

func newGame() *game {
	initSprites()

	g := &game{
		ctx:         loadArcadeContext(),
		phase:       phaseStart,
		speed:       baseSpeed,
		rng:         rand.New(rand.NewSource(time.Now().UnixNano())),
		groundLineY: 20,
		screenW:     80,
		screenH:     24,
		spawnTimer:  1.0,
		onGround:    true,
	}

	g.runAnim = sprite.NewAnimation(10, dinoRunFrames...)
	g.runAnim.Loop = true
	g.dinoY = g.groundLineY - dinoRunH

	return g
}

func (g *game) reset() {
	g.phase = phasePlaying
	g.elapsed = 0
	g.distance = 0
	g.speed = baseSpeed
	g.dinoVy = 0
	g.onGround = true
	g.ducking = false
	g.crash = false
	g.dinoY = g.groundLineY - dinoRunH
	g.obstacles = nil
	g.spawnTimer = 1.0
	g.runAnim.Loop = true
	g.runAnim.Reset()
	g.worldLayer = sprite.NewLayer()
}

func (g *game) dinoTop() float64 {
	if g.ducking {
		return g.groundLineY - dinoDuckH
	}
	return g.groundLineY - dinoRunH
}

func (g *game) dinoBox() geometry.Rect {
	h := dinoRunH
	if g.ducking {
		h = dinoDuckH
	}
	return geometry.NewRect(
		float64(dinoX)+1,
		g.dinoY+1,
		dinoW-2,
		h-1.5,
	)
}

const dinoX = 3.0

func (g *game) Update(dt float64, in *engine.Input) error {
	switch g.phase {
	case phaseStart:
		if in.Started(engine.KeyEnter) || in.Started(' ') {
			g.reset()
		}
		if in.Pressed(engine.KeyEscape) {
			return engine.ErrQuit
		}
		return nil

	case phaseOver:
		if in.Started('r') || in.Started('R') || in.Started(engine.KeyEnter) {
			g.reset()
			return nil
		}
		if in.Pressed(engine.KeyEscape) {
			return engine.ErrQuit
		}
		return nil
	}

	// Playing.
	g.elapsed += dt
	g.speed = math.Min(maxSpeed, baseSpeed+float64(g.distance)*speedRamp/100)
	g.distance += g.speed * dt

	if in.Pressed(engine.KeyEscape) {
		return engine.ErrQuit
	}

	// Jump.
	if (in.Started(' ') || in.Started(engine.KeyUp)) && g.onGround && !g.ducking {
		g.dinoVy = -jumpVelocity
		g.onGround = false
	}

	// Duck.
	g.ducking = in.IsDown(engine.KeyDown) && g.onGround

	// Vertical physics.
	if g.onGround {
		g.dinoY = g.dinoTop()
	} else {
		g.dinoVy += gravity * dt
		g.dinoY += g.dinoVy * dt
		groundTop := g.groundLineY - dinoRunH
		if g.dinoY >= groundTop {
			g.dinoY = groundTop
			g.dinoVy = 0
			g.onGround = true
			if in.IsDown(engine.KeyDown) {
				g.ducking = true
				g.dinoY = g.dinoTop()
			}
		}
	}

	g.runAnim.Advance(dt)

	// Spawn obstacles.
	g.spawnTimer -= dt
	if g.spawnTimer <= 0 {
		g.spawnObstacle()
		g.spawnTimer = spawnEvery / (g.speed / baseSpeed)
		if g.spawnTimer < 0.6 {
			g.spawnTimer = 0.6
		}
	}

	// Move, collide, prune.
	dinoBox := g.dinoBox()
	alive := g.obstacles[:0]
	for _, o := range g.obstacles {
		o.sprite.Position.X -= g.speed * dt
		if o.sprite.Position.X+o.w+2 < 0 {
			continue
		}
		obox := geometry.NewRect(
			o.sprite.Position.X+0.5,
			o.sprite.Position.Y+0.5,
			o.w-1,
			o.h-1,
		)
		if dinoBox.Overlaps(obox) {
			g.endRound()
			return nil
		}
		alive = append(alive, o)
	}
	g.obstacles = alive

	return nil
}

func (g *game) dinoSprite() *sprite.Sprite {
	if g.crash {
		return &sprite.Sprite{
			Position: geometry.Vector2{X: dinoX, Y: g.dinoY},
			Frame:    dinoCrashFrame,
			Overlay:  true,
		}
	}
	if g.ducking {
		return &sprite.Sprite{
			Position: geometry.Vector2{X: dinoX, Y: g.dinoY},
			Frame:    dinoDuckFrame,
			Overlay:  true,
		}
	}
	if g.onGround {
		return &sprite.Sprite{
			Position:  geometry.Vector2{X: dinoX, Y: g.dinoY},
			Animation: g.runAnim,
			Overlay:   true,
		}
	}
	return &sprite.Sprite{
		Position: geometry.Vector2{X: dinoX, Y: g.dinoY},
		Frame:    dinoJumpFrame,
		Overlay:  true,
	}
}

func (g *game) spawnObstacle() {
	spawnX := g.screenW + 4

	// Pterodactyls after 200 distance, 20% chance.
	if g.distance > 200 && g.rng.Float64() < 0.2 {
		frame := pteroFrames[g.rng.Intn(len(pteroFrames))]
		// Fly at head height so ducking or jumping over works.
		y := g.groundLineY - dinoRunH - 2
		if y < 4 {
			y = 4
		}
		g.obstacles = append(g.obstacles, &obstacle{
			sprite: &sprite.Sprite{
				Position: geometry.Vector2{X: spawnX, Y: y},
				Frame:    frame,
				Overlay:  true,
			},
			w: pteroW,
			h: pteroH,
		})
		return
	}

	// Large cactus after 150 distance, 35% chance.
	if g.distance > 150 && g.rng.Float64() < 0.35 {
		frame := cactusLarge[g.rng.Intn(len(cactusLarge))]
		g.obstacles = append(g.obstacles, &obstacle{
			sprite: &sprite.Sprite{
				Position: geometry.Vector2{
					X: spawnX,
					Y: g.groundLineY - largeCactusH,
				},
				Frame:   frame,
				Overlay: true,
			},
			w: largeCactusW,
			h: largeCactusH,
		})
		return
	}

	frame := cactusSmall[g.rng.Intn(len(cactusSmall))]
	g.obstacles = append(g.obstacles, &obstacle{
		sprite: &sprite.Sprite{
			Position: geometry.Vector2{
				X: spawnX,
				Y: g.groundLineY - smallCactusH,
			},
			Frame:   frame,
			Overlay: true,
		},
		w: smallCactusW,
		h: smallCactusH,
	})
}

func (g *game) endRound() {
	g.crash = true
	score := int(g.distance / 10)
	if score > g.best {
		g.best = score
	}
	g.phase = phaseOver
}

// ----- drawing -----

func (g *game) Draw(fb *engine.FrameBuffer) {
	// Ground near the bottom, with room above for jumps.
	g.screenW = float64(fb.Width())
	g.screenH = float64(fb.Height())
	g.groundLineY = float64(fb.Height() - 3)
	if g.groundLineY < 10 {
		g.groundLineY = 10
	}

	if g.onGround && g.phase == phasePlaying {
		g.dinoY = g.dinoTop()
	}

	switch g.phase {
	case phaseStart:
		g.drawStart(fb)
	case phasePlaying:
		g.drawWorld(fb)
	case phaseOver:
		g.drawWorld(fb)
		g.drawOver(fb)
	}
}

func (g *game) drawWorld(fb *engine.FrameBuffer) {
	// Fresh layer each frame: prevents trails after restart.
	g.worldLayer = sprite.NewLayer()

	// Scrolling ground line.
	gy := int(g.groundLineY)
	scroll := int(g.distance * 2)
	for x := 0; x < fb.Width(); x++ {
		worldX := x + scroll
		ch := '─'
		if worldX%13 == 0 {
			ch = '╵'
		} else if worldX%29 == 0 {
			ch = '╶'
		}
		fb.Set(x, gy, engine.Cell{Character: ch, Foreground: colGround})
	}

	// Dino.
	g.worldLayer.Add(g.dinoSprite())

	// Obstacles.
	for _, o := range g.obstacles {
		g.worldLayer.Add(o.sprite)
	}
	g.worldLayer.Draw(fb)

	// HUD.
	score := int(g.distance / 10)
	fillRect(fb, 0, 0, 34, 4, engine.Cell{Character: ' ', Background: colSurface})
	fb.DrawText(1, 0, fmt.Sprintf(" DISTANCE  %d", score), colWarning)

	if g.ctx != nil && len(g.ctx.TopScores) > 0 && score > 0 {
		rank := computeRank(score, g.ctx.TopScores)
		if rank > 0 {
			fb.DrawText(1, 1, fmt.Sprintf(" RANK      #%d", rank), colSuccess)
		} else if len(g.ctx.TopScores) >= 10 {
			target := g.ctx.TopScores[9].Score + 1
			fb.DrawText(1, 1, fmt.Sprintf(" TARGET    %d", target), colPrimary)
		}
	}

	if g.ctx != nil && g.ctx.UserBest > 0 {
		fb.DrawText(1, 2, fmt.Sprintf(" YOUR BEST %d", g.ctx.UserBest), colMuted)
	}

	fb.DrawText(1, fb.Height()-2, " SPACE/↑ jump · ↓ duck · ESC back to arcade", colMuted)
}

func (g *game) drawStart(fb *engine.FrameBuffer) {
	fillRect(fb, 0, 0, fb.Width(), fb.Height(),
		engine.Cell{Character: ' ', Background: engine.RGB(8, 12, 20)})

	h := fb.Height()
	y := h/2 - 10
	if y < 1 {
		y = 1
	}

	centerText(fb, y, " ▄▀█ █▀█ █▀▀ ▄▀█ █▀▄ █▀▀", colPrimary)
	y++
	centerText(fb, y, " █▀█ █▀▄ █▄▄ █▀█ █▄▀ ██▄", colPrimary)
	y += 2

	centerText(fb, y, "D I N O   R U N", colWarning)
	y++
	centerText(fb, y, "endless cardboard desert", colMuted)
	y += 2

	if g.ctx != nil && len(g.ctx.TopScores) > 0 {
		y = g.drawLeaderboard(fb, y)
		y++
		if g.ctx.UserBest > 0 {
			centerText(fb, y, fmt.Sprintf("Your best: %d", g.ctx.UserBest), colBody)
			y++
		}
		y++
	} else if g.ctx != nil {
		centerText(fb, y, "No scores yet — be the first!", colMuted)
		y += 2
	}

	centerText(fb, y, "SPACE / ↑ jump   ·   ↓ duck", colBody)
	y++
	centerText(fb, y, "ESC back to arcade", colBody)
	y += 2

	centerText(fb, y, "Press ENTER to start", colSuccess)
}

func (g *game) drawLeaderboard(fb *engine.FrameBuffer, startY int) int {
	rows := len(g.ctx.TopScores)
	if rows > 10 {
		rows = 10
	}
	if rows == 0 {
		return startY
	}
	bh := rows + 3
	bx := (fb.Width() - 44) / 2
	if bx < 0 {
		bx = 0
	}

	fillRect(fb, bx, startY, 44, bh,
		engine.Cell{Character: ' ', Background: colSurface})
	fb.DrawBox(bx, startY, 44, bh, colBorder)

	centerTextIn(fb, bx, 44, startY+1, "TOP 10 · "+g.ctx.GameName, colPrimary)

	for i := 0; i < rows; i++ {
		s := g.ctx.TopScores[i]
		rowY := startY + 2 + i
		isUser := s.Username == g.ctx.User
		name := s.Username
		if len(name) > 14 {
			name = name[:14]
		}
		line := fmt.Sprintf(" %2d. %-14s %5d", i+1, name, s.Score)
		color := colBright
		if isUser {
			color = colSuccess
		}
		fb.DrawText(bx+1, rowY, line, color)
		if isUser {
			fb.DrawText(bx+44-3, rowY, " ←", colSuccess)
		}
	}
	return startY + bh
}

func (g *game) drawOver(fb *engine.FrameBuffer) {
	h := fb.Height()
	bw, bh := 54, 13
	bx := (fb.Width() - bw) / 2
	if bx < 0 {
		bx = 0
	}
	by := (h - bh) / 2
	if by < 0 {
		by = 0
	}

	fillRect(fb, bx, by, bw, bh,
		engine.Cell{Character: ' ', Background: colSurface})
	fb.DrawBox(bx, by, bw, bh, colPrimary)

	score := int(g.distance / 10)
	y := by + 1

	centerTextIn(fb, bx, bw, y, "GAME OVER", colError)
	y++
	centerTextIn(fb, bx, bw, y, fmt.Sprintf("%d", score), colWarning)
	y++

	if g.ctx != nil && score > 0 {
		rank := computeRank(score, g.ctx.TopScores)
		isNewPB := score > g.ctx.UserBest

		switch {
		case isNewPB && rank > 0:
			centerTextIn(fb, bx, bw, y, "★ NEW PERSONAL BEST ★", colGold)
			y++
			centerTextIn(fb, bx, bw, y, fmt.Sprintf("RANK #%d · TOP 10", rank), colSuccess)
			y++
		case isNewPB:
			centerTextIn(fb, bx, bw, y, "NEW PERSONAL BEST", colSuccess)
			y++
		case rank > 0:
			centerTextIn(fb, bx, bw, y, fmt.Sprintf("RANK #%d · TOP 10", rank), colSuccess)
			y++
		}
	}

	y++
	centerTextIn(fb, bx, bw, y,
		fmt.Sprintf("Distance %d · Best %d", score, g.ctx.UserBest), colMuted)

	centerTextIn(fb, bx, bw, by+bh-2,
		"R retry  ·  ESC back to arcade", colBright)
}

func main() {
	g := newGame()
	err := engine.Run(context.Background(), g, engine.Config{
		FPS: 30,
	})

	if path := os.Getenv("ARCADE_SCORE_FILE"); path != "" && g.best > 0 {
		if werr := os.WriteFile(
			path,
			[]byte(strconv.Itoa(g.best)),
			0644,
		); werr != nil {
			fmt.Fprintf(os.Stderr, "failed to write score file: %v\n", werr)
		}
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// ----- helpers -----

func fillRect(fb *engine.FrameBuffer, x, y, w, h int, cell engine.Cell) {
	for yy := y; yy < y+h; yy++ {
		for xx := x; xx < x+w; xx++ {
			fb.Set(xx, yy, cell)
		}
	}
}

func centerText(fb *engine.FrameBuffer, y int, s string, c engine.Color) {
	centerTextIn(fb, 0, fb.Width(), y, s, c)
}

func centerTextIn(fb *engine.FrameBuffer, x, w, y int, s string, c engine.Color) {
	tx := x + (w-len([]rune(s)))/2
	fb.DrawText(tx, y, s, c)
}
