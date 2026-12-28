// Command sharpshooter is a 3D first-person shooting trainer.
//
// WASD move, mouse or arrow keys aim, SPACE or left click fires.
// Cardboard targets rise, stay up for a few seconds, then drop.
// Hit them before they fall. Fast hits and streaks score more.
//
// The round ends when the 60-second timer runs out OR when you miss 5 shots.
package main

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"os"
	"strconv"
	"time"

	"github.com/shubhom/arcadeTTY/internal/gamestart"

	"glonk.dev/engine"
	"glonk.dev/geometry"
	"glonk.dev/mesh"
)

const (
	sessionSeconds = 60.0
	maxMisses      = 5
	maxActive      = 3
	moveSpeed      = 4.5
	turnSpeed      = 1.9
	mouseSens      = 0.03

	riseTime   = 0.22
	fallTime   = 0.20
	downY      = -2.2
	upY        = 1.2
	camBaseY   = 1.5
	camMinX    = -7.0
	camMaxX    = 7.0
	camMinZ    = -4.0
	camMaxZ    = 4.5
	pitchLimit = 1.2
)

var lanes = []float64{-4, -2, 0, 2, 4}

var (
	targetColor = engine.RGB(175, 125, 75)
	hitColor    = engine.RGB(255, 230, 140)
	bullColor   = engine.RGB(220, 60, 60)
)

const (
	targetDown = iota
	targetRising
	targetUp
	targetFalling
)

type target struct {
	panel     mesh.Mesh
	bull      mesh.Mesh
	state     int
	timer     float64
	upTime    float64
	downDelay float64
	spawnedAt float64
}

type popup struct {
	pos   geometry.Vector3
	text  string
	age   float64
	life  float64
	color engine.Color
}

type phase int

const (
	phaseStart phase = iota
	phasePlaying
	phaseOver
)

type game struct {
	startCountdown gamestart.Countdown

	cam       mesh.Camera
	fog       *mesh.Fog
	lights    []mesh.Light
	floor     mesh.Mesh
	backWall  mesh.Mesh
	leftWall  mesh.Mesh
	rightWall mesh.Mesh

	targets []target
	popups  []popup
	rng     *rand.Rand

	phase    phase
	elapsed  float64
	timeLeft float64

	score         int
	bestScore     int // max score across all completed rounds this session
	shots         int
	hits          int
	misses        int
	streak        int
	bestStreak    int
	totalReaction float64
	reactionCount int

	endReason string // "time" or "misses"

	hitMarker   float64
	muzzleFlash float64
	missFlash   float64
	aiming      bool

	mousePrevX   int
	mousePrevY   int
	mouseHasPrev bool
}

func newGame() *game {
	g := &game{
		rng:      rand.New(rand.NewSource(time.Now().UnixNano())),
		phase:    phaseStart,
		timeLeft: sessionSeconds,
	}

	g.cam = mesh.Camera{
		Position: geometry.Vector3{Y: camBaseY, Z: -3},
	}
	g.cam.Far = 30
	g.fog = &mesh.Fog{
		Color: engine.RGB(6, 10, 18),
		Start: 9,
		End:   22,
	}
	g.cam.Fog = g.fog

	g.lights = []mesh.Light{
		mesh.Ambient{Level: 0.28},
		mesh.Directional{Direction: geometry.Vector3{X: 0.4, Y: -1, Z: 0.6}},
		mesh.Point{Position: geometry.Vector3{Y: 5, Z: 2}, Range: 18},
	}

	// Floor.
	g.floor = mesh.Plane(40, 40)
	g.floor.Transform.Position = geometry.Vector3{Y: 0, Z: 5}
	g.floor.Material.Color = engine.RGB(25, 32, 45)

	// Back wall.
	g.backWall = mesh.Box(18, 10, 0.2)
	g.backWall.Transform.Position = geometry.Vector3{Y: 5, Z: 14}
	g.backWall.Material.Color = engine.RGB(18, 26, 40)

	// Side walls.
	g.leftWall = mesh.Box(0.2, 10, 22)
	g.leftWall.Transform.Position = geometry.Vector3{X: -9, Y: 5, Z: 4}
	g.leftWall.Material.Color = engine.RGB(20, 30, 48)

	g.rightWall = mesh.Box(0.2, 10, 22)
	g.rightWall.Transform.Position = geometry.Vector3{X: 9, Y: 5, Z: 4}
	g.rightWall.Material.Color = engine.RGB(20, 30, 48)

	// Targets, one per lane to start.
	for _, x := range lanes {
		panel := mesh.Box(1, 2, 0.08)
		panel.Material.Color = targetColor

		bull := mesh.Box(0.35, 0.35, 0.02)
		bull.Material.Color = bullColor

		t := target{
			panel:     panel,
			bull:      bull,
			state:     targetDown,
			timer:     g.rng.Float64() * 1.5,
			downDelay: 0.4 + g.rng.Float64()*0.8,
		}
		t.panel.Transform.Position = geometry.Vector3{X: x, Y: downY, Z: 6}
		t.bull.Transform.Position = geometry.Vector3{X: x, Y: downY, Z: 5.94}
		g.targets = append(g.targets, t)
	}

	return g
}

func (g *game) reset() {
	g.phase = phasePlaying
	g.elapsed = 0
	g.timeLeft = sessionSeconds

	g.score = 0
	g.shots = 0
	g.hits = 0
	g.misses = 0
	g.streak = 0
	g.bestStreak = 0
	g.totalReaction = 0
	g.reactionCount = 0

	g.endReason = ""

	g.hitMarker = 0
	g.muzzleFlash = 0
	g.missFlash = 0
	g.aiming = false
	g.popups = nil
	g.mouseHasPrev = false

	g.cam.Position = geometry.Vector3{Y: camBaseY, Z: -3}
	g.cam.Yaw = 0
	g.cam.Pitch = 0

	for i := range g.targets {
		t := &g.targets[i]
		t.state = targetDown
		t.timer = g.rng.Float64() * 1.0
		t.downDelay = 0.3 + g.rng.Float64()*0.8
		t.panel.Material.Color = targetColor
		x := lanes[i%len(lanes)]
		t.panel.Transform.Position = geometry.Vector3{X: x, Y: downY, Z: 6}
		t.bull.Transform.Position = geometry.Vector3{X: x, Y: downY, Z: 5.94}
	}
}

// endRound records the score if it beats the session's best, then moves to
// the phaseOver screen.
func (g *game) endRound(reason string) {
	if g.score > g.bestScore {
		g.bestScore = g.score
	}
	g.phase = phaseOver
	g.endReason = reason
}

func (g *game) Update(dt float64, in *engine.Input) error {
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
		return nil
	}

	// Playing.
	g.elapsed += dt
	g.timeLeft -= dt
	if g.timeLeft <= 0 {
		g.timeLeft = 0
		g.endRound("time")
		return nil
	}

	if in.Pressed(engine.KeyEscape) {
		return engine.ErrQuit
	}

	g.handleLook(dt, in)
	g.handleMove(dt, in)

	// Recoil / muzzle / miss flash decay.
	if g.hitMarker > 0 {
		g.hitMarker -= dt
		if g.hitMarker < 0 {
			g.hitMarker = 0
		}
	}
	if g.muzzleFlash > 0 {
		g.muzzleFlash -= dt
		if g.muzzleFlash < 0 {
			g.muzzleFlash = 0
		}
	}
	if g.missFlash > 0 {
		g.missFlash -= dt
		if g.missFlash < 0 {
			g.missFlash = 0
		}
	}

	// Shooting.
	if in.Started(' ') || in.MouseStarted(engine.MouseLeft) {
		g.shoot()
		if g.phase != phasePlaying {
			return nil
		}
	}

	g.updateTargets(dt)
	g.updatePopups(dt)

	if g.phase != phasePlaying {
		return nil
	}

	g.aiming = g.aimAtTarget()
	return nil
}

func (g *game) handleLook(dt float64, in *engine.Input) {
	// Mouse look.
	if x, y, ok := in.MousePos(); ok {
		if g.mouseHasPrev {
			dx := x - g.mousePrevX
			dy := y - g.mousePrevY
			g.cam.Yaw += float64(dx) * mouseSens
			g.cam.Pitch -= float64(dy) * mouseSens
		}
		g.mousePrevX = x
		g.mousePrevY = y
		g.mouseHasPrev = true
	}

	// Arrow-key look, for terminals without a usable mouse.
	turn := turnSpeed * dt
	if in.IsDown(engine.KeyLeft) {
		g.cam.Yaw -= turn
	}
	if in.IsDown(engine.KeyRight) {
		g.cam.Yaw += turn
	}
	if in.IsDown(engine.KeyUp) {
		g.cam.Pitch += turn * 0.7
	}
	if in.IsDown(engine.KeyDown) {
		g.cam.Pitch -= turn * 0.7
	}

	g.cam.Pitch = clamp(g.cam.Pitch, -pitchLimit, pitchLimit)
}

func (g *game) handleMove(dt float64, in *engine.Input) {
	f := g.cam.Forward() // flat on xz
	right := geometry.Vector3{X: f.Z, Y: 0, Z: -f.X}

	var move geometry.Vector3

	if in.IsDown('w') || in.IsDown('W') {
		move.X += f.X
		move.Z += f.Z
	}
	if in.IsDown('s') || in.IsDown('S') {
		move.X -= f.X
		move.Z -= f.Z
	}
	if in.IsDown('d') || in.IsDown('D') {
		move.X += right.X
		move.Z += right.Z
	}
	if in.IsDown('a') || in.IsDown('A') {
		move.X -= right.X
		move.Z -= right.Z
	}

	l := math.Hypot(move.X, move.Z)
	moving := l > 0
	if moving {
		move.X /= l
		move.Z /= l
		g.cam.Position.X += move.X * moveSpeed * dt
		g.cam.Position.Z += move.Z * moveSpeed * dt
	}

	g.cam.Position.X = clamp(g.cam.Position.X, camMinX, camMaxX)
	g.cam.Position.Z = clamp(g.cam.Position.Z, camMinZ, camMaxZ)

	// Slight head bob so moving feels alive.
	y := camBaseY
	if moving {
		y += math.Sin(g.elapsed*10) * 0.035
	}
	g.cam.Position.Y = y

	// A small flashlight from the camera.
	g.lights[2] = mesh.Point{
		Position: g.cam.Position,
		Range:    18,
	}
}

func (g *game) shoot() {
	g.shots++
	g.muzzleFlash = 0.08

	origin := g.cam.Position
	dir := normalize(g.cam.Look())

	best := -1
	bestDist := math.MaxFloat64

	for i := range g.targets {
		t := &g.targets[i]
		if t.state != targetUp {
			continue
		}
		if rayAABB(origin, dir, t.panel.Transform.Position, 0.5, 1.0, 0.04) {
			d := distSq(origin, t.panel.Transform.Position)
			if d < bestDist {
				bestDist = d
				best = i
			}
		}
	}

	if best < 0 {
		g.streak = 0
		g.misses++
		g.missFlash = 0.15

		// Floating MISS at the point the shot went.
		g.popups = append(g.popups, popup{
			pos: geometry.Vector3{
				X: origin.X + dir.X*6,
				Y: origin.Y + dir.Y*6,
				Z: origin.Z + dir.Z*6,
			},
			text:  "MISS",
			life:  0.6,
			color: engine.RGB(255, 100, 100),
		})

		if g.misses >= maxMisses {
			g.endRound("misses")
		}
		return
	}

	t := &g.targets[best]
	reaction := g.elapsed - t.spawnedAt
	if reaction < 0 {
		reaction = 0
	}
	if reaction > t.upTime {
		reaction = t.upTime
	}

	base := 100
	speedBonus := int(100 * (1 - reaction/t.upTime))
	streakBonus := g.streak * 10
	points := base + speedBonus + streakBonus
	if points > 250 {
		points = 250
	}

	g.score += points
	g.hits++
	g.streak++
	if g.streak > g.bestStreak {
		g.bestStreak = g.streak
	}
	g.totalReaction += reaction
	g.reactionCount++

	g.hitMarker = 0.15
	t.state = targetFalling
	t.timer = 0
	t.panel.Material.Color = hitColor

	g.popups = append(g.popups, popup{
		pos: geometry.Vector3{
			X: t.panel.Transform.Position.X,
			Y: t.panel.Transform.Position.Y + 1.2,
			Z: t.panel.Transform.Position.Z,
		},
		text:  fmt.Sprintf("+%d", points),
		life:  0.9,
		color: engine.RGB(255, 220, 120),
	})
}

func (g *game) aimAtTarget() bool {
	origin := g.cam.Position
	dir := normalize(g.cam.Look())

	for i := range g.targets {
		t := &g.targets[i]
		if t.state != targetUp {
			continue
		}
		if rayAABB(origin, dir, t.panel.Transform.Position, 0.5, 1.0, 0.04) {
			return true
		}
	}
	return false
}

func (g *game) updateTargets(dt float64) {
	active := 0
	for i := range g.targets {
		if g.targets[i].state != targetDown {
			active++
		}
	}

	for i := range g.targets {
		t := &g.targets[i]

		switch t.state {
		case targetDown:
			t.timer += dt
			if t.timer >= t.downDelay && active < maxActive {
				g.spawnTarget(t)
				active++
			}

		case targetRising:
			t.timer += dt
			p := t.timer / riseTime
			if p >= 1 {
				p = 1
				t.state = targetUp
				t.timer = 0
				t.upTime = 2.5 + g.rng.Float64()*2.0
			}
			g.setTargetY(t, downY+(upY-downY)*p)

		case targetUp:
			t.timer += dt
			if t.timer >= t.upTime {
				t.state = targetFalling
				t.timer = 0
			}

		case targetFalling:
			t.timer += dt
			p := t.timer / fallTime
			if p >= 1 {
				p = 1
				t.state = targetDown
				t.timer = 0
				t.downDelay = 0.4 + g.rng.Float64()*0.8
				t.panel.Material.Color = targetColor
			}
			g.setTargetY(t, upY+(downY-upY)*p)
		}
	}
}

func (g *game) spawnTarget(t *target) {
	for tries := 0; tries < 12; tries++ {
		x := lanes[g.rng.Intn(len(lanes))]
		z := 6 + g.rng.Float64()*4

		occupied := false
		for i := range g.targets {
			if &g.targets[i] == t {
				continue
			}
			if g.targets[i].state != targetDown &&
				math.Abs(g.targets[i].panel.Transform.Position.X-x) < 1.5 {
				occupied = true
				break
			}
		}
		if occupied {
			continue
		}

		t.panel.Transform.Position = geometry.Vector3{X: x, Y: downY, Z: z}
		t.bull.Transform.Position = geometry.Vector3{X: x, Y: downY, Z: z - 0.06}
		t.panel.Material.Color = targetColor
		t.state = targetRising
		t.timer = 0
		t.spawnedAt = g.elapsed
		return
	}
}

func (g *game) setTargetY(t *target, y float64) {
	t.panel.Transform.Position.Y = y
	t.bull.Transform.Position.Y = y
}

func (g *game) updatePopups(dt float64) {
	var alive []popup
	for _, p := range g.popups {
		p.age += dt
		p.pos.Y += dt * 1.2
		if p.age < p.life {
			alive = append(alive, p)
		}
	}
	g.popups = alive
}

func (g *game) Draw(fb *engine.FrameBuffer) {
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
	g.floor.DrawShaded(fb, g.cam, g.lights...)
	g.backWall.DrawShaded(fb, g.cam, g.lights...)
	g.leftWall.DrawShaded(fb, g.cam, g.lights...)
	g.rightWall.DrawShaded(fb, g.cam, g.lights...)

	for i := range g.targets {
		t := &g.targets[i]
		if t.state == targetDown {
			continue
		}
		t.panel.DrawShaded(fb, g.cam, g.lights...)
		t.bull.DrawShaded(fb, g.cam, g.lights...)
	}

	// Floating score popups.
	for _, p := range g.popups {
		sx, sy, ok := g.cam.Project(p.pos, fb.Width(), fb.Height())
		if !ok {
			continue
		}
		fb.DrawText(int(math.Floor(sx)), int(math.Floor(sy)), p.text, p.color)
	}

	g.drawCrosshair(fb)
	g.drawHUD(fb)
}

func (g *game) drawCrosshair(fb *engine.FrameBuffer) {
	cx, cy := fb.Width()/2, fb.Height()/2
	color := engine.RGB(240, 240, 240)

	if g.aiming {
		color = engine.RGB(255, 80, 80)
	}
	if g.muzzleFlash > 0 {
		color = engine.RGB(255, 255, 200)
	}
	if g.missFlash > 0 {
		color = engine.RGB(255, 60, 60)
	}

	ch := '+'
	if g.hitMarker > 0 {
		ch = 'X'
		color = engine.RGB(80, 255, 120)
	}

	fb.Set(cx, cy, engine.Cell{Character: ch, Foreground: color})
	fb.Set(cx-1, cy, engine.Cell{Character: '-', Foreground: color})
	fb.Set(cx+1, cy, engine.Cell{Character: '-', Foreground: color})
	fb.Set(cx, cy-1, engine.Cell{Character: '|', Foreground: color})
	fb.Set(cx, cy+1, engine.Cell{Character: '|', Foreground: color})
}

func (g *game) drawHUD(fb *engine.FrameBuffer) {
	fillRect(fb, 0, 0, 30, 9, engine.Cell{Character: ' ', Background: engine.RGB(10, 14, 22)})

	fb.DrawText(1, 0, fmt.Sprintf(" SCORE  %d", g.score), engine.RGB(255, 220, 120))
	fb.DrawText(1, 1, fmt.Sprintf(" TIME   %.1f", g.timeLeft), engine.RGB(230, 235, 245))

	missColor := engine.RGB(160, 170, 190)
	if g.misses >= maxMisses-1 {
		missColor = engine.RGB(255, 80, 80)
	}
	fb.DrawText(1, 2, fmt.Sprintf(" MISSES %d/%d", g.misses, maxMisses), missColor)

	fb.DrawText(1, 3, fmt.Sprintf(" STREAK %d", g.streak), engine.RGB(120, 220, 255))

	acc := 0.0
	if g.shots > 0 {
		acc = float64(g.hits) / float64(g.shots) * 100
	}
	fb.DrawText(1, 4, fmt.Sprintf(" ACC    %.0f%%", acc), engine.RGB(160, 170, 190))

	fb.DrawText(1, 6, " WASD move · mouse/arrows aim", engine.RGB(100, 110, 130))
	fb.DrawText(1, 7, " SPACE shoot · ESC quit", engine.RGB(100, 110, 130))
}

func (g *game) drawStart(fb *engine.FrameBuffer) {
	fillRect(fb, 0, 0, fb.Width(), fb.Height(),
		engine.Cell{Character: ' ', Background: engine.RGB(8, 12, 20)})

	w, h := fb.Width(), fb.Height()
	const boxHeight = 16
	status := g.startCountdown.Status(time.Now())
	layout := gamestart.LayoutStartScreen(h, boxHeight, status)
	gamestart.DrawWarning(fb, status, layout)
	y := layout.ContentY + 2

	centerText(fb, y, "S H A R P S H O O T E R", engine.RGB(255, 220, 120))
	centerText(fb, y+2, "a 60-second cardboard range", engine.RGB(160, 170, 190))

	lines := []string{
		"WASD move   ·   mouse or arrows aim",
		"SPACE / left click shoot   ·   ESC quit",
		"",
		"Cardboard pops up. Hit it before it drops.",
		"Fast hits and streaks score more.",
		fmt.Sprintf("%d missed shots ends the round.", maxMisses),
		"",
		"Press ENTER to start",
	}
	for i, line := range lines {
		centerText(fb, y+4+i, line, engine.RGB(210, 215, 225))
	}

	bx := (w - 46) / 2
	if bx < 0 {
		bx = 0
	}
	fb.DrawBox(bx, layout.ContentY, 46, boxHeight, engine.RGB(40, 55, 80))
}

func (g *game) drawOver(fb *engine.FrameBuffer) {
	w, h := fb.Width(), fb.Height()
	bw, bh := 44, 14
	bx := (w - bw) / 2
	if bx < 0 {
		bx = 0
	}
	by := (h - bh) / 2
	if by < 0 {
		by = 0
	}

	fillRect(fb, bx, by, bw, bh,
		engine.Cell{Character: ' ', Background: engine.RGB(10, 14, 22)})
	fb.DrawBox(bx, by, bw, bh, engine.RGB(60, 80, 110))

	title := "TIME UP"
	titleColor := engine.RGB(255, 220, 120)
	if g.endReason == "misses" {
		title = "OUT OF MISSES"
		titleColor = engine.RGB(255, 100, 100)
	}
	centerTextIn(fb, bx, bw, by+2, title, titleColor)
	centerTextIn(fb, bx, bw, by+4, fmt.Sprintf("SCORE  %d", g.score), engine.RGB(255, 255, 255))

	acc := 0.0
	if g.shots > 0 {
		acc = float64(g.hits) / float64(g.shots) * 100
	}
	centerTextIn(fb, bx, bw, by+5,
		fmt.Sprintf("ACCURACY  %.0f%%", acc), engine.RGB(180, 190, 205))
	centerTextIn(fb, bx, bw, by+6,
		fmt.Sprintf("BEST STREAK  %d", g.bestStreak), engine.RGB(120, 220, 255))

	avg := 0.0
	if g.reactionCount > 0 {
		avg = g.totalReaction / float64(g.reactionCount)
	}
	centerTextIn(fb, bx, bw, by+7,
		fmt.Sprintf("AVG REACTION  %.2fs", avg), engine.RGB(180, 190, 205))

	centerTextIn(fb, bx, bw, by+8,
		fmt.Sprintf("MISSES  %d/%d", g.misses, maxMisses),
		engine.RGB(200, 100, 100))

	centerTextIn(fb, bx, bw, by+10,
		"R restart   ·   ESC quit", engine.RGB(230, 235, 245))
}

func main() {
	g := newGame()
	err := engine.Run(context.Background(), g, engine.Config{
		FPS:   30,
		Mouse: true,
	})

	// An expired initial start screen is distinct from a completed game.
	// Exit before attempting any score write.
	if g.startCountdown.TimedOut() {
		os.Exit(gamestart.ExpiredExitCode)
	}

	// Report the best score achieved in this session to the arcade.
	// The arcade sets ARCADE_SCORE_FILE to a temp path; if it's unset
	// (running standalone for development), we skip silently.
	if path := os.Getenv("ARCADE_SCORE_FILE"); path != "" && g.bestScore > 0 {
		if werr := os.WriteFile(path, []byte(strconv.Itoa(g.bestScore)), 0644); werr != nil {
			fmt.Fprintf(os.Stderr, "failed to write score file: %v\n", werr)
		}
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// ---- helpers ----

func normalize(v geometry.Vector3) geometry.Vector3 {
	l := math.Sqrt(v.X*v.X + v.Y*v.Y + v.Z*v.Z)
	if l == 0 {
		return v
	}
	return geometry.Vector3{X: v.X / l, Y: v.Y / l, Z: v.Z / l}
}

func distSq(a, b geometry.Vector3) float64 {
	dx := a.X - b.X
	dy := a.Y - b.Y
	dz := a.Z - b.Z
	return dx*dx + dy*dy + dz*dz
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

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

// rayAABB checks whether a ray hits an axis-aligned box.
func rayAABB(o, d, c geometry.Vector3, hx, hy, hz float64) bool {
	minX, maxX := c.X-hx, c.X+hx
	minY, maxY := c.Y-hy, c.Y+hy
	minZ, maxZ := c.Z-hz, c.Z+hz

	tmin := 0.0
	tmax := math.Inf(1)

	if math.Abs(d.X) < 1e-9 {
		if o.X < minX || o.X > maxX {
			return false
		}
	} else {
		t1 := (minX - o.X) / d.X
		t2 := (maxX - o.X) / d.X
		if t1 > t2 {
			t1, t2 = t2, t1
		}
		tmin = math.Max(tmin, t1)
		tmax = math.Min(tmax, t2)
		if tmin > tmax {
			return false
		}
	}

	if math.Abs(d.Y) < 1e-9 {
		if o.Y < minY || o.Y > maxY {
			return false
		}
	} else {
		t1 := (minY - o.Y) / d.Y
		t2 := (maxY - o.Y) / d.Y
		if t1 > t2 {
			t1, t2 = t2, t1
		}
		tmin = math.Max(tmin, t1)
		tmax = math.Min(tmax, t2)
		if tmin > tmax {
			return false
		}
	}

	if math.Abs(d.Z) < 1e-9 {
		if o.Z < minZ || o.Z > maxZ {
			return false
		}
	} else {
		t1 := (minZ - o.Z) / d.Z
		t2 := (maxZ - o.Z) / d.Z
		if t1 > t2 {
			t1, t2 = t2, t1
		}
		tmin = math.Max(tmin, t1)
		tmax = math.Min(tmax, t2)
		if tmin > tmax {
			return false
		}
	}

	return tmax >= 0
}
