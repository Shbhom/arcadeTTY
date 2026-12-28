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

	"github.com/shubhom/arcadeTTY/internal/gamestart"

	"glonk.dev/engine"
	"glonk.dev/geometry"
	"glonk.dev/sprite"
)

const (
	// Sprite sizes (cells)
	dinoW     = 6.0
	dinoRunH  = 4.0
	dinoDuckH = 2.0

	smallCactusW = 4.0
	smallDoubleW = 7.0
	smallH       = 4.0

	tallCactusW = 4.0
	tallDoubleW = 7.0
	tallH       = 6.0

	pteroW = 8.0
	pteroH = 3.0

	// Physics (cells / second)
	gravity      = 52.0
	jumpVelocity = 26.0 // peak ≈ 6.5 cells
	baseSpeed    = 18.0
	maxSpeed     = 36.0
	speedGain    = 0.015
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
	colCloud   = engine.RGB(38, 48, 66)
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

// ----- sprites -----

var (
	dinoRunFrames  []*sprite.Frame
	dinoDuckFrame  *sprite.Frame
	dinoJumpFrame  *sprite.Frame
	dinoCrashFrame *sprite.Frame

	cactusSmallSingle []*sprite.Frame
	cactusSmallDouble []*sprite.Frame
	cactusTallSingle  []*sprite.Frame
	cactusTallDouble  []*sprite.Frame

	pteroFrames []*sprite.Frame
)

func blockFrame(style engine.Cell, lines ...string) *sprite.Frame {
	maxW := 0
	for _, l := range lines {
		if n := len([]rune(l)); n > maxW {
			maxW = n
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
			"  ███ ",
		),
	}
	dinoJumpFrame = blockFrame(dinoStyle,
		"  ▄▄▄▄",
		"  ███▀",
		"▀█████",
		"██  ██",
	)
	dinoDuckFrame = blockFrame(dinoStyle,
		"▄▄▄▄▄▄",
		"█████▀",
	)
	dinoCrashFrame = blockFrame(dinoStyle,
		"  ▄▄▄▄",
		"  ██▀█",
		"▀█████",
		"  ███ ",
	)

	cactusStyle := engine.Cell{Foreground: colError}

	cactusSmallSingle = []*sprite.Frame{
		blockFrame(cactusStyle,
			" ██ ",
			"███ ",
			" ██ ",
			" ██ ",
		),
		blockFrame(cactusStyle,
			" ██ ",
			" ███",
			" ██ ",
			" ██ ",
		),
	}

	cactusSmallDouble = []*sprite.Frame{
		blockFrame(cactusStyle,
			" ██ ██ ",
			"███ ███",
			" ██ ██ ",
			" ██ ██ ",
		),
	}

	cactusTallSingle = []*sprite.Frame{
		blockFrame(cactusStyle,
			" ██ ",
			"███ ",
			" ██ ",
			" ██ ",
			" ███",
			" ██ ",
		),
		blockFrame(cactusStyle,
			" ██ ",
			" ███",
			" ██ ",
			" ██ ",
			"███ ",
			" ██ ",
		),
	}

	cactusTallDouble = []*sprite.Frame{
		blockFrame(cactusStyle,
			" ██ ██ ",
			"███ ███",
			" ██ ██ ",
			" ██ ██ ",
			" ██ ██ ",
			" ██ ██ ",
		),
	}

	pteroStyle := engine.Cell{Foreground: colWarning}
	pteroFrames = []*sprite.Frame{
		blockFrame(pteroStyle,
			" ██▄ ▄██",
			"▀██████▀",
			"  ▀██▀  ",
		),
		blockFrame(pteroStyle,
			"  ▄██▄  ",
			"▀██████▀",
			" ██▀ ██ ",
		),
	}
}

// ----- game -----

const (
	phaseStart = iota
	phasePlaying
	phaseOver
)

const (
	kindSmallSingle = 1
	kindSmallDouble = 2
	kindTallSingle  = 3
	kindTallDouble  = 4
	kindBird        = 5
)

type obstacle struct {
	sprite *sprite.Sprite
	x      float64
	y      float64
	w      float64
	h      float64
	kind   int
	flying bool
	high   bool
	seed   int
}

type particle struct {
	x, y    float64
	vx, vy  float64
	life    float64
	maxLife float64
	ch      rune
	color   engine.Color
}

type game struct {
	startCountdown gamestart.Countdown

	ctx *arcadeContext

	phase    int
	elapsed  float64
	distance float64
	speed    float64
	best     int

	dinoX       float64
	groundLineY float64
	screenW     float64
	screenH     float64

	// Dino state
	dinoY    float64
	dinoVy   float64
	onGround bool
	ducking  bool
	crash    bool
	runAnim  *sprite.Animation

	// Obstacles
	obstacles    []*obstacle
	nextSpawnGap float64
	lastKind     int
	lastWidth    float64
	rng          *rand.Rand

	// Juice
	particles      []particle
	lastMilestone  int
	milestoneFlash float64
	milestoneText  string

	// End-of-round stats
	lastScore int
	lastRank  int
	lastNewPB bool

	// Layer (recreated each frame to avoid trails)
	worldLayer *sprite.Layer
}

func newGame() *game {
	initSprites()

	g := &game{
		ctx:         loadArcadeContext(),
		phase:       phaseStart,
		speed:       baseSpeed,
		rng:         rand.New(rand.NewSource(time.Now().UnixNano())),
		dinoX:       4,
		screenW:     80,
		screenH:     24,
		groundLineY: 16,
		lastKind:    -1,
	}

	g.runAnim = sprite.NewAnimation(10, dinoRunFrames...)
	g.runAnim.Loop = true
	g.dinoY = g.dinoTop()

	return g
}

func (g *game) dinoTop() float64 {
	if g.ducking {
		return g.groundLineY - dinoDuckH
	}
	return g.groundLineY - dinoRunH
}

func (g *game) dinoBox() geometry.Rect {
	if g.ducking {
		return geometry.NewRect(
			g.dinoX+1.0,
			g.dinoY+0.5,
			dinoW-2.0,
			dinoDuckH-0.8,
		)
	}
	return geometry.NewRect(
		g.dinoX+1.2,
		g.dinoY+0.8,
		dinoW-2.4,
		dinoRunH-1.5,
	)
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
	g.dinoY = g.dinoTop()
	g.obstacles = nil
	g.particles = nil
	g.lastKind = -1
	g.lastWidth = 0
	g.lastMilestone = 0
	g.milestoneFlash = 0
	g.milestoneText = ""
	g.lastScore = 0
	g.lastRank = 0
	g.lastNewPB = false
	g.runAnim.Reset()
	g.runAnim.Loop = true

	// Give the player a moment before the first cactus arrives, and
	// introduce the first high bird shortly after.
	g.spawnObstacle(kindSmallSingle, false, g.dinoX+44)
	g.spawnObstacle(kindBird, true, g.dinoX+86)
	g.nextSpawnGap = g.nextGap()
}

func (g *game) pickObstacleKind() (kind int, highBird bool) {
	birdChance := 0.24
	if g.distance > 450 {
		birdChance = 0.32
	}
	if g.rng.Float64() < birdChance {
		high := g.rng.Float64() < 0.65 // 65% high (duck), 35% low (jump)
		return kindBird, high
	}

	pool := []int{
		kindSmallSingle,
		kindSmallSingle,
		kindSmallDouble,
		kindTallSingle,
		kindSmallDouble,
		kindTallDouble,
	}
	if g.distance < 120 {
		pool = []int{
			kindSmallSingle,
			kindSmallSingle,
			kindSmallDouble,
			kindSmallSingle,
			kindSmallDouble,
		}
	}

	k := pool[g.rng.Intn(len(pool))]
	if k == g.lastKind && len(pool) > 1 {
		for tries := 0; tries < 4; tries++ {
			k = pool[g.rng.Intn(len(pool))]
			if k != g.lastKind {
				break
			}
		}
	}
	return k, false
}

func (g *game) nextGap() float64 {
	t := 0.95 + g.rng.Float64()*1.15
	gap := g.speed * t
	if g.lastWidth > 4 {
		gap -= g.lastWidth * 0.4
	}
	if gap < 14 {
		gap = 14
	}
	return gap
}

func (g *game) spawnObstacle(kind int, highBird bool, x float64) {
	g.lastKind = kind

	switch kind {
	case kindSmallSingle:
		frame := cactusSmallSingle[g.rng.Intn(len(cactusSmallSingle))]
		g.lastWidth = smallCactusW
		g.obstacles = append(g.obstacles, &obstacle{
			sprite: &sprite.Sprite{
				Position: geometry.Vector2{X: x, Y: g.groundLineY - smallH},
				Frame:    frame,
				Overlay:  true,
			},
			x: x, y: g.groundLineY - smallH,
			w: smallCactusW, h: smallH,
			kind: kind,
		})

	case kindSmallDouble:
		frame := cactusSmallDouble[0]
		g.lastWidth = smallDoubleW
		g.obstacles = append(g.obstacles, &obstacle{
			sprite: &sprite.Sprite{
				Position: geometry.Vector2{X: x, Y: g.groundLineY - smallH},
				Frame:    frame,
				Overlay:  true,
			},
			x: x, y: g.groundLineY - smallH,
			w: smallDoubleW, h: smallH,
			kind: kind,
		})

	case kindTallSingle:
		frame := cactusTallSingle[g.rng.Intn(len(cactusTallSingle))]
		g.lastWidth = tallCactusW
		g.obstacles = append(g.obstacles, &obstacle{
			sprite: &sprite.Sprite{
				Position: geometry.Vector2{X: x, Y: g.groundLineY - tallH},
				Frame:    frame,
				Overlay:  true,
			},
			x: x, y: g.groundLineY - tallH,
			w: tallCactusW, h: tallH,
			kind: kind,
		})

	case kindTallDouble:
		frame := cactusTallDouble[0]
		g.lastWidth = tallDoubleW
		g.obstacles = append(g.obstacles, &obstacle{
			sprite: &sprite.Sprite{
				Position: geometry.Vector2{X: x, Y: g.groundLineY - tallH},
				Frame:    frame,
				Overlay:  true,
			},
			x: x, y: g.groundLineY - tallH,
			w: tallDoubleW, h: tallH,
			kind: kind,
		})

	case kindBird:
		// High bird: rows [G-5 .. G-3] -> hits standing dino, safe to duck.
		// Low bird:  rows [G-3 .. G-1] -> must jump over.
		y := g.groundLineY - 5
		if !highBird {
			y = g.groundLineY - 3
		}
		g.lastWidth = pteroW
		g.obstacles = append(g.obstacles, &obstacle{
			sprite: &sprite.Sprite{
				Position: geometry.Vector2{X: x, Y: y},
				Frame:    pteroFrames[0],
				Overlay:  true,
			},
			x: x, y: y,
			w: pteroW, h: pteroH,
			kind: kind, flying: true, high: highBird,
			seed: g.rng.Intn(2),
		})
	}
}

func (g *game) spawnDust(x, y float64, n int) {
	for i := 0; i < n; i++ {
		g.particles = append(g.particles, particle{
			x:       x + g.rng.Float64()*2,
			y:       y,
			vx:      -g.rng.Float64()*6 - 2,
			vy:      -g.rng.Float64() * 4,
			life:    0.35 + g.rng.Float64()*0.25,
			maxLife: 0.6,
			ch:      []rune{'·', '░', '˙'}[g.rng.Intn(3)],
			color:   colGround,
		})
	}
}

func (g *game) spawnCrashBurst() {
	x := g.dinoX + dinoW/2
	y := g.dinoY + dinoRunH/2
	chars := []rune{'*', 'x', '!', '+', '·'}
	colors := []engine.Color{colError, colWarning, colBright}
	for i := 0; i < 16; i++ {
		ang := g.rng.Float64() * math.Pi * 2
		spd := 6 + g.rng.Float64()*14
		g.particles = append(g.particles, particle{
			x:       x,
			y:       y,
			vx:      math.Cos(ang) * spd,
			vy:      math.Sin(ang) * spd,
			life:    0.6 + g.rng.Float64()*0.5,
			maxLife: 1.1,
			ch:      chars[g.rng.Intn(len(chars))],
			color:   colors[g.rng.Intn(len(colors))],
		})
	}
}

func (g *game) updateParticles(dt float64) {
	alive := g.particles[:0]
	for _, p := range g.particles {
		p.life -= dt
		if p.life <= 0 {
			continue
		}
		p.x += (p.vx - g.speed*0.25) * dt
		p.y += p.vy * dt
		p.vy += 18 * dt
		alive = append(alive, p)
	}
	g.particles = alive
}

func (g *game) Update(dt float64, in *engine.Input) error {
	if dt > 0.05 {
		dt = 0.05
	}

	switch g.phase {
	case phaseStart:
		if in.Pressed(engine.KeyEscape) {
			return engine.ErrQuit
		}
		status := g.startCountdown.Step(
			time.Now(),
			in.Started(engine.KeyEnter) || in.Started(' '),
		)
		switch status.Phase {
		case gamestart.Expired:
			return engine.ErrQuit
		case gamestart.Started:
			g.reset()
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
		g.updateParticles(dt)
		return nil
	}

	// Playing.
	g.elapsed += dt
	g.speed = math.Min(
		maxSpeed,
		baseSpeed+math.Max(0, g.distance)*speedGain,
	)
	g.distance += g.speed * dt

	if in.Pressed(engine.KeyEscape) {
		return engine.ErrQuit
	}

	// Milestone every 100 score.
	score := int(g.distance / 10)
	if score >= 100 && score/100 > g.lastMilestone {
		g.lastMilestone = score / 100
		g.milestoneFlash = 1.3
		g.milestoneText = fmt.Sprintf("SPEED UP!  %d", g.lastMilestone*100)
	}
	if g.milestoneFlash > 0 {
		g.milestoneFlash -= dt
	}

	// Ducking only on ground.
	g.ducking = in.IsDown(engine.KeyDown) && g.onGround

	// Jump.
	if (in.Started(' ') || in.Started(engine.KeyUp)) && g.onGround && !g.ducking {
		g.dinoVy = -jumpVelocity
		g.onGround = false
		g.spawnDust(g.dinoX+1, g.groundLineY-1, 5)
	}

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
			g.spawnDust(g.dinoX+1, g.groundLineY-1, 6)
			if in.IsDown(engine.KeyDown) {
				g.ducking = true
				g.dinoY = g.dinoTop()
			}
		}
	}

	// Run animation scales slightly with speed.
	animRate := 0.85 + (g.speed/baseSpeed)*0.35
	if g.onGround && !g.ducking {
		g.runAnim.Advance(dt * animRate)
	}

	// Spawn from the right edge once there is enough gap after the
	// rightmost obstacle.
	rightmostRight := 0.0
	for _, o := range g.obstacles {
		if r := o.x + o.w; r > rightmostRight {
			rightmostRight = r
		}
	}
	spawnEdge := g.screenW + 2
	if len(g.obstacles) == 0 || spawnEdge-rightmostRight >= g.nextSpawnGap {
		k, high := g.pickObstacleKind()
		g.spawnObstacle(k, high, spawnEdge)
		g.nextSpawnGap = g.nextGap()
	}

	// Move, collide, prune.
	dinoBox := g.dinoBox()
	alive := g.obstacles[:0]
	for _, o := range g.obstacles {
		o.x -= g.speed * dt
		o.sprite.Position.X = o.x
		if o.x+o.w+3 < 0 {
			continue
		}

		var obox geometry.Rect
		if o.flying {
			obox = geometry.NewRect(
				o.x+0.8,
				o.y+0.4,
				o.w-1.6,
				o.h-0.8,
			)
		} else {
			obox = geometry.NewRect(
				o.x+0.7,
				o.y+0.4,
				o.w-1.4,
				o.h-0.4,
			)
		}

		if dinoBox.Overlaps(obox) {
			g.endRound()
			return nil
		}
		alive = append(alive, o)
	}
	g.obstacles = alive

	g.updateParticles(dt)
	return nil
}

func (g *game) dinoSprite() *sprite.Sprite {
	if g.crash {
		return &sprite.Sprite{
			Position: geometry.Vector2{X: g.dinoX, Y: g.dinoY},
			Frame:    dinoCrashFrame,
			Overlay:  true,
		}
	}
	if g.ducking {
		return &sprite.Sprite{
			Position: geometry.Vector2{X: g.dinoX, Y: g.dinoY},
			Frame:    dinoDuckFrame,
			Overlay:  true,
		}
	}
	if g.onGround {
		return &sprite.Sprite{
			Position:  geometry.Vector2{X: g.dinoX, Y: g.dinoY},
			Animation: g.runAnim,
			Overlay:   true,
		}
	}
	return &sprite.Sprite{
		Position: geometry.Vector2{X: g.dinoX, Y: g.dinoY},
		Frame:    dinoJumpFrame,
		Overlay:  true,
	}
}

func (g *game) endRound() {
	g.crash = true
	score := int(g.distance / 10)
	if score > g.best {
		g.best = score
	}

	g.lastScore = score
	g.lastRank = 0
	g.lastNewPB = false

	if g.ctx != nil && score > 0 {
		g.lastRank = computeRank(score, g.ctx.TopScores)
		g.lastNewPB = score > g.ctx.UserBest

		if g.lastRank > 0 {
			entry := arcadeTopScore{
				Username: g.ctx.User,
				Score:    score,
			}
			updated := make([]arcadeTopScore, 0, 10)
			inserted := false
			for i, s := range g.ctx.TopScores {
				if !inserted && i == g.lastRank-1 {
					updated = append(updated, entry)
					inserted = true
				}
				if len(updated) < 10 {
					updated = append(updated, s)
				}
			}
			if !inserted && len(updated) < 10 {
				updated = append(updated, entry)
			}
			g.ctx.TopScores = updated
		}
		if score > g.ctx.UserBest {
			g.ctx.UserBest = score
		}
	}

	g.spawnCrashBurst()
	g.phase = phaseOver
}

// ----- drawing -----

func (g *game) updateLayout(fb *engine.FrameBuffer) {
	g.screenW = float64(fb.Width())
	g.screenH = float64(fb.Height())

	// Vertically center the playfield: ground line sits a bit below
	// the vertical midpoint so jumps and sky have room above.
	gy := float64(fb.Height()/2 + 4)
	if gy < 12 {
		gy = 12
	}
	if gy > float64(fb.Height()-4) {
		gy = float64(fb.Height() - 4)
	}
	if gy < 8 {
		gy = 8
	}
	g.groundLineY = gy
}

func (g *game) Draw(fb *engine.FrameBuffer) {
	g.updateLayout(fb)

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

func (g *game) drawBackground(fb *engine.FrameBuffer) {
	gy := int(g.groundLineY)
	clouds := []string{
		" .-~-. ",
		"(     )",
		" '-..-' ",
	}
	cloudOffsets := []int{11, 8, 14}
	for i, off := range cloudOffsets {
		row := gy - off
		if row < 4 {
			row = 4 + i
		}
		if row >= gy-4 {
			continue
		}
		cloud := clouds[i%len(clouds)]
		period := fb.Width() + 20
		if period < 20 {
			period = 20
		}
		scroll := int(g.distance*(0.15+float64(i)*0.08)) % period
		x := period - scroll - 8
		if x < fb.Width()-12 {
			fb.DrawText(x, row, cloud, colCloud)
		}
		if x-period > 0 {
			fb.DrawText(x-period, row, cloud, colCloud)
		}
	}
}

func (g *game) drawGround(fb *engine.FrameBuffer) {
	gy := int(g.groundLineY)
	if gy < 0 || gy >= fb.Height() {
		return
	}
	w := fb.Width()
	row := make([]rune, w)
	scroll := int(g.distance * 2)
	for x := 0; x < w; x++ {
		wx := x + scroll
		ch := '─'
		if wx%17 == 0 {
			ch = '╵'
		} else if wx%31 == 0 {
			ch = '╶'
		}
		row[x] = ch
	}
	fb.DrawText(0, gy, string(row), colGround)
}

func (g *game) drawWorld(fb *engine.FrameBuffer) {
	g.drawBackground(fb)
	g.drawGround(fb)

	g.worldLayer = sprite.NewLayer()
	g.worldLayer.Add(g.dinoSprite())

	for _, o := range g.obstacles {
		if o.flying {
			frameIdx := int(g.elapsed*10+float64(o.seed)) % len(pteroFrames)
			o.sprite.Frame = pteroFrames[frameIdx]
		}
		g.worldLayer.Add(o.sprite)
	}
	g.worldLayer.Draw(fb)

	// Particles.
	for _, p := range g.particles {
		px := int(math.Round(p.x))
		py := int(math.Round(p.y))
		if px >= 0 && px < fb.Width() && py >= 0 && py < fb.Height() {
			fb.Set(px, py, engine.Cell{Character: p.ch, Foreground: p.color})
		}
	}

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

	// Milestone flash.
	if g.milestoneFlash > 0 && g.milestoneText != "" {
		centerText(fb, 5, g.milestoneText, colGold)
	}

	// Controls hint.
	fb.DrawText(1, fb.Height()-2, " SPACE/↑ jump · ↓ duck · ESC back to arcade", colMuted)
}

func (g *game) drawStart(fb *engine.FrameBuffer) {
	fillRect(fb, 0, 0, fb.Width(), fb.Height(),
		engine.Cell{Character: ' ', Background: engine.RGB(8, 12, 20)})

	// Include the leaderboard and personal-best rows in the centered block.
	contentRows := 11
	if g.ctx != nil && len(g.ctx.TopScores) > 0 {
		contentRows += min(len(g.ctx.TopScores), 10) + 5
		if g.ctx.UserBest > 0 {
			contentRows++
		}
	} else if g.ctx != nil {
		contentRows += 2
	}
	status := g.startCountdown.Status(time.Now())
	layout := gamestart.LayoutStartScreen(fb.Height(), contentRows, status)
	gamestart.DrawWarning(fb, status, layout)
	y := layout.ContentY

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
	centerText(fb, y, "dodge high birds (duck) and low birds (jump)", colMuted)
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

	y := by + 1

	centerTextIn(fb, bx, bw, y, "GAME OVER", colError)
	y++
	centerTextIn(fb, bx, bw, y, fmt.Sprintf("%d", g.lastScore), colWarning)
	y++

	switch {
	case g.lastNewPB && g.lastRank > 0:
		centerTextIn(fb, bx, bw, y, "★ NEW PERSONAL BEST ★", colGold)
		y++
		centerTextIn(fb, bx, bw, y, fmt.Sprintf("RANK #%d · TOP 10", g.lastRank), colSuccess)
		y++
	case g.lastNewPB:
		centerTextIn(fb, bx, bw, y, "NEW PERSONAL BEST", colSuccess)
		y++
	case g.lastRank > 0:
		centerTextIn(fb, bx, bw, y, fmt.Sprintf("RANK #%d · TOP 10", g.lastRank), colSuccess)
		y++
	}

	y++
	best := 0
	if g.ctx != nil {
		best = g.ctx.UserBest
	}
	centerTextIn(fb, bx, bw, y,
		fmt.Sprintf("Distance %d · Best %d", g.lastScore, best), colMuted)

	centerTextIn(fb, bx, bw, by+bh-2,
		"R retry  ·  ESC back to arcade", colBright)
}

func main() {
	g := newGame()
	err := engine.Run(context.Background(), g, engine.Config{
		FPS: 30,
	})

	// An expired initial start screen is distinct from a completed game.
	// Exit before attempting any score write.
	if g.startCountdown.TimedOut() {
		os.Exit(gamestart.ExpiredExitCode)
	}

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
