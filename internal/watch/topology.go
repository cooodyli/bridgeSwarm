package watch

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/cooodyli/bridgeSwarm/internal/swarm"
	"github.com/charmbracelet/lipgloss"
)

type cellKind uint8

const (
	cellEmpty cellKind = iota
	cellSpokeIdle
	cellPeerArc
	cellActiveEdge
	cellPulseDot
)

// BrailleCanvas renders high-resolution 2×4 subpixel curves using Unicode Braille
// characters (U+2800..U+28FF) with per-cell styling priority.
type BrailleCanvas struct {
	wCells int
	hCells int
	dots   []uint8
	kinds  []cellKind
}

// NewBrailleCanvas creates a Braille canvas sized wCells × hCells terminal cells
// (providing wCells*2 × hCells*4 subpixel resolution).
func NewBrailleCanvas(wCells, hCells int) *BrailleCanvas {
	if wCells < 1 {
		wCells = 1
	}
	if hCells < 1 {
		hCells = 1
	}
	n := wCells * hCells
	return &BrailleCanvas{
		wCells: wCells,
		hCells: hCells,
		dots:   make([]uint8, n),
		kinds:  make([]cellKind, n),
	}
}

// PixelWidth returns the subpixel width (2 dots per cell).
func (c *BrailleCanvas) PixelWidth() int { return c.wCells * 2 }

// PixelHeight returns the subpixel height (4 dots per cell).
func (c *BrailleCanvas) PixelHeight() int { return c.hCells * 4 }

// SetPixel sets a single subpixel (px, py) with the given styling priority kind.
func (c *BrailleCanvas) SetPixel(px, py int, kind cellKind) {
	if px < 0 || py < 0 || px >= c.wCells*2 || py >= c.hCells*4 {
		return
	}
	cx := px / 2
	cy := py / 4
	dx := px % 2
	dy := py % 4

	var bit uint8
	switch {
	case dx == 0 && dy == 0:
		bit = 0x01
	case dx == 0 && dy == 1:
		bit = 0x02
	case dx == 0 && dy == 2:
		bit = 0x04
	case dx == 0 && dy == 3:
		bit = 0x40
	case dx == 1 && dy == 0:
		bit = 0x08
	case dx == 1 && dy == 1:
		bit = 0x10
	case dx == 1 && dy == 2:
		bit = 0x20
	case dx == 1 && dy == 3:
		bit = 0x80
	}

	idx := cy*c.wCells + cx
	c.dots[idx] |= bit
	if kind > c.kinds[idx] {
		c.kinds[idx] = kind
	}
}

// DrawQuadBezier draws a quadratic Bezier curve from (x0,y0) through control (cx,cy) to (x1,y1).
func (c *BrailleCanvas) DrawQuadBezier(x0, y0, cx, cy, x1, y1 float64, dashed bool, kind cellKind) {
	dist := math.Hypot(x1-x0, y1-y0) + math.Hypot(cx-x0, cy-y0)*0.5
	steps := int(dist * 2.2)
	if steps < 24 {
		steps = 24
	}
	for i := 0; i <= steps; i++ {
		if dashed && (i/4)%2 == 1 {
			continue
		}
		t := float64(i) / float64(steps)
		x, y := quadBezierPoint(x0, y0, cx, cy, x1, y1, t)
		c.SetPixel(int(math.Round(x)), int(math.Round(y)), kind)
	}
}

// DrawPulseDot draws a compact 2×2 subpixel pulse dot at (x, y).
func (c *BrailleCanvas) DrawPulseDot(x, y float64, kind cellKind) {
	px := int(math.Round(x))
	py := int(math.Round(y))
	c.SetPixel(px, py, kind)
	c.SetPixel(px+1, py, kind)
	c.SetPixel(px, py+1, kind)
	c.SetPixel(px+1, py+1, kind)
}

func quadBezierPoint(x0, y0, cx, cy, x1, y1, t float64) (float64, float64) {
	u := 1 - t
	x := u*u*x0 + 2*u*t*cx + t*t*x1
	y := u*u*y0 + 2*u*t*cy + t*t*y1
	return x, y
}

type topoNode struct {
	name          string
	isCoordinator bool
	model         string
	status        string // working, done, waiting, killed, stopped
	activity      string
	msgCount      int
	// Center in terminal cell coordinates
	cx, cy int
	// Box top-left and dimensions in terminal cells
	x, y, w, h int
}

type gridCell struct {
	ch    rune
	style lipgloss.Style
}

// TopologyRenderParams configures the 360° omnidirectional Braille topology view.
type TopologyRenderParams struct {
	Snapshot      *swarm.SwarmSnapshot
	Width         int
	Height        int
	AllLinks      bool
	SpinnerFrame  int
	PulsePhase    float64 // 0.0..1.0 along active edge
	ActiveMessage *swarm.BoardMessage
	VisibleMsgs   []swarm.BoardMessage
}

// RenderTopology renders the 360° omnidirectional topology with Coordinator centered,
// Workers arranged radially, Unicode Braille curved spokes & peer arcs, and animated pulse dots.
func RenderTopology(p TopologyRenderParams) string {
	w := p.Width
	h := p.Height
	if w < 44 {
		w = 44
	}
	if h < 12 {
		h = 12
	}

	snap := p.Snapshot
	if snap == nil {
		return styleMuted.Render("(no swarm data)")
	}

	msgs := p.VisibleMsgs
	if msgs == nil {
		msgs = snap.Messages
	}

	// Count messages per member & track done state from visible messages.
	msgCounts := make(map[string]int)
	doneByMember := make(map[string]bool)
	for _, m := range msgs {
		msgCounts[m.Agent]++
		if swarm.IsDoneMessage(m.Text) {
			doneByMember[m.Agent] = true
		}
	}

	// Partition coordinator and workers.
	coordName := "coordinator"
	var coordRec *swarm.MemberRecord
	var workerNames []string
	for name, rec := range snap.Members.Members {
		if rec == nil {
			continue
		}
		if rec.Role == swarm.RoleCoordinator || name == "coordinator" {
			coordName = name
			coordRec = rec
		} else {
			workerNames = append(workerNames, name)
		}
	}
	sort.Strings(workerNames)

	cardW := 20
	if w < 64 {
		cardW = 16
	}
	cardH := 4 // top border, @name + count, status/activity, bottom border

	nodes := make(map[string]*topoNode, len(workerNames)+1)

	centerX := w / 2
	centerY := h / 2

	coordNode := &topoNode{
		name:          coordName,
		isCoordinator: true,
		model:         memberModel(coordRec),
		status:        resolveTopoStatus(coordRec, doneByMember[coordName], true),
		activity:      memberActivity(coordRec),
		msgCount:      msgCounts[coordName],
		cx:            centerX,
		cy:            centerY,
		w:             cardW,
		h:             cardH,
	}
	coordNode.x = clampInt(coordNode.cx-coordNode.w/2, 0, w-coordNode.w)
	coordNode.y = clampInt(coordNode.cy-coordNode.h/2, 1, h-coordNode.h)
	nodes[coordName] = coordNode

	// Radial 360° placement for workers around coordinator.
	rx := float64(w-cardW-4) * 0.44
	ry := float64(h-cardH-3) * 0.42
	if rx < float64(cardW)*0.85 {
		rx = float64(cardW) * 0.85
	}
	if ry < float64(cardH)*0.75 {
		ry = float64(cardH) * 0.75
	}

	nWorkers := len(workerNames)
	for i, name := range workerNames {
		rec := snap.Members.Members[name]
		// Spread nicely around 360°: for 2 workers place left & right; for 3+ spread radially starting top-left/top.
		var angle float64
		if nWorkers == 1 {
			angle = 0 // right of coordinator
		} else if nWorkers == 2 {
			if i == 0 {
				angle = math.Pi // left
			} else {
				angle = 0 // right
			}
		} else {
			angle = -math.Pi/2 + (2*math.Pi*float64(i))/float64(nWorkers)
		}

		ncx := centerX + int(math.Round(math.Cos(angle)*rx))
		ncy := centerY + int(math.Round(math.Sin(angle)*ry))

		nx := clampInt(ncx-cardW/2, 0, w-cardW)
		ny := clampInt(ncy-cardH/2, 1, h-cardH) // leave row 0 for floating model label

		nodes[name] = &topoNode{
			name:     name,
			model:    memberModel(rec),
			status:   resolveTopoStatus(rec, doneByMember[name], false),
			activity: memberActivity(rec),
			msgCount: msgCounts[name],
			cx:       nx + cardW/2,
			cy:       ny + cardH/2,
			x:        nx,
			y:        ny,
			w:        cardW,
			h:        cardH,
		}
	}

	// Build edge counts between pairs from visible messages.
	type edgeKey struct{ a, b string }
	pairCounts := make(map[edgeKey]int)
	allMemberNames := make([]string, 0, len(nodes))
	for name := range nodes {
		allMemberNames = append(allMemberNames, name)
	}
	edges := swarm.ComputeMentionEdges(msgs, allMemberNames)
	for _, e := range edges {
		a, b := e.From, e.To
		if a == b || nodes[a] == nil || nodes[b] == nil {
			continue
		}
		if a > b {
			a, b = b, a
		}
		pairCounts[edgeKey{a, b}]++
	}

	// Determine active handoff edge(s) from ActiveMessage (if any).
	type directedEdge struct{ from, to string }
	var activeEdges []directedEdge
	if p.ActiveMessage != nil {
		from := p.ActiveMessage.Agent
		if nodes[from] != nil {
			mentions := p.ActiveMessage.Mentions
			if p.ActiveMessage.All {
				for name := range nodes {
					if name != from {
						activeEdges = append(activeEdges, directedEdge{from, name})
					}
				}
			} else if len(mentions) > 0 {
				for _, target := range mentions {
					if nodes[target] != nil && target != from {
						activeEdges = append(activeEdges, directedEdge{from, target})
					}
				}
			} else if from != coordName {
				activeEdges = append(activeEdges, directedEdge{from, coordName})
			}
		}
	}
	isActivePair := func(a, b string) bool {
		for _, ae := range activeEdges {
			if (ae.from == a && ae.to == b) || (ae.from == b && ae.to == a) {
				return true
			}
		}
		return false
	}

	// 1. Draw Braille subpixel curves.
	canvas := NewBrailleCanvas(w, h)
	type badgePlacement struct {
		x, y  int
		label string
	}
	var badges []badgePlacement

	// Coordinator <-> Worker solid curved backbone spokes.
	for _, name := range workerNames {
		wn := nodes[name]
		x0, y0 := float64(coordNode.cx*2), float64(coordNode.cy*4)
		x1, y1 := float64(wn.cx*2), float64(wn.cy*4)
		cx, cy := curvedControlPoint(x0, y0, x1, y1, 0.14)
		kind := cellSpokeIdle
		if isActivePair(coordName, name) {
			kind = cellActiveEdge
		}
		canvas.DrawQuadBezier(x0, y0, cx, cy, x1, y1, false, kind)

		if p.AllLinks {
			a, b := coordName, name
			if a > b {
				a, b = b, a
			}
			if cnt := pairCounts[edgeKey{a, b}]; cnt > 0 {
				mx, my := quadBezierPoint(x0, y0, cx, cy, x1, y1, 0.52)
				badges = append(badges, badgePlacement{
					x:     int(math.Round(mx / 2)),
					y:     int(math.Round(my / 4)),
					label: fmt.Sprintf("×%d", cnt),
				})
			}
		}
	}

	// Worker <-> Worker delicate dashed peer arcs (when AllLinks is toggled OR active peer handoff).
	for i := 0; i < len(workerNames); i++ {
		for j := i + 1; j < len(workerNames); j++ {
			a, b := workerNames[i], workerNames[j]
			ka, kb := a, b
			if ka > kb {
				ka, kb = kb, ka
			}
			cnt := pairCounts[edgeKey{ka, kb}]
			active := isActivePair(a, b)
			if !active && (!p.AllLinks || cnt == 0) {
				continue
			}
			na, nb := nodes[a], nodes[b]
			x0, y0 := float64(na.cx*2), float64(na.cy*4)
			x1, y1 := float64(nb.cx*2), float64(nb.cy*4)
			// Curve outward away from center coordinator.
			cx, cy := outwardControlPoint(x0, y0, x1, y1, float64(coordNode.cx*2), float64(coordNode.cy*4), 0.30)
			kind := cellPeerArc
			if active {
				kind = cellActiveEdge
			}
			canvas.DrawQuadBezier(x0, y0, cx, cy, x1, y1, true, kind)
			if p.AllLinks && cnt > 0 {
				mx, my := quadBezierPoint(x0, y0, cx, cy, x1, y1, 0.5)
				badges = append(badges, badgePlacement{
					x:     int(math.Round(mx / 2)),
					y:     int(math.Round(my / 4)),
					label: fmt.Sprintf("×%d", cnt),
				})
			}
		}
	}

	// Animated traveling signal pulse dot(s) along active edge(s).
	phase := p.PulsePhase
	if phase < 0.08 {
		phase = 0.08
	}
	if phase > 0.92 {
		phase = 0.92
	}
	for _, ae := range activeEdges {
		nf, nt := nodes[ae.from], nodes[ae.to]
		if nf == nil || nt == nil {
			continue
		}
		x0, y0 := float64(nf.cx*2), float64(nf.cy*4)
		x1, y1 := float64(nt.cx*2), float64(nt.cy*4)
		var cx, cy float64
		if ae.from == coordName || ae.to == coordName {
			cx, cy = curvedControlPoint(x0, y0, x1, y1, 0.14)
		} else {
			cx, cy = outwardControlPoint(x0, y0, x1, y1, float64(coordNode.cx*2), float64(coordNode.cy*4), 0.30)
		}
		px, py := quadBezierPoint(x0, y0, cx, cy, x1, y1, phase)
		canvas.DrawPulseDot(px, py, cellPulseDot)
	}

	// 2. Materialize 2D terminal cell grid from Braille canvas.
	grid := make([][]gridCell, h)
	spokeStyle := lipgloss.NewStyle().Foreground(colorSpokeIdle)
	peerStyle := lipgloss.NewStyle().Foreground(colorPeerArc)
	activeEdgeStyle := lipgloss.NewStyle().Foreground(colorAccent).Bold(true)
	pulseStyle := lipgloss.NewStyle().Foreground(colorPulse).Bold(true)

	for row := 0; row < h; row++ {
		grid[row] = make([]gridCell, w)
		for col := 0; col < w; col++ {
			idx := row*w + col
			dots := canvas.dots[idx]
			if dots == 0 {
				grid[row][col] = gridCell{ch: ' '}
				continue
			}
			ch := rune(0x2800 + int(dots))
			st := spokeStyle
			switch canvas.kinds[idx] {
			case cellPeerArc:
				st = peerStyle
			case cellActiveEdge:
				st = activeEdgeStyle
			case cellPulseDot:
				st = pulseStyle
			}
			grid[row][col] = gridCell{ch: ch, style: st}
		}
	}

	// 3. Draw link-count badges (`×N`) before node cards so cards always win on overlap.
	badgeStyle := lipgloss.NewStyle().Foreground(colorAccent).Bold(true)
	for _, b := range badges {
		writeGridText(grid, b.x-len([]rune(b.label))/2, b.y, b.label, badgeStyle)
	}

	// 4. Overlay node cards (workers first, then coordinator).
	drawOrder := append([]string{}, workerNames...)
	drawOrder = append(drawOrder, coordName)
	for _, name := range drawOrder {
		nd := nodes[name]
		if nd == nil {
			continue
		}
		drawNodeCard(grid, nd, p.SpinnerFrame)
	}

	// 5. Render grid rows to ANSI string.
	var sb strings.Builder
	for row := 0; row < h; row++ {
		if row > 0 {
			sb.WriteByte('\n')
		}
		for col := 0; col < w; col++ {
			cell := grid[row][col]
			if cell.ch == 0 {
				sb.WriteByte(' ')
				continue
			}
			if cell.ch == ' ' {
				sb.WriteByte(' ')
				continue
			}
			sb.WriteString(cell.style.Render(string(cell.ch)))
		}
	}
	return sb.String()
}

func drawNodeCard(grid [][]gridCell, nd *topoNode, spinnerIdx int) {
	h := len(grid)
	if h == 0 {
		return
	}
	w := len(grid[0])

	// Floating model label directly above the card.
	if nd.model != "" && nd.y-1 >= 0 {
		lbl := truncate(nd.model, nd.w)
		startX := nd.x + (nd.w-len([]rune(lbl)))/2
		writeGridText(grid, startX, nd.y-1, lbl, styleMuted)
	}

	borderColor := colorBorder
	if nd.isCoordinator {
		borderColor = colorCoordGold
	} else if nd.status == "working" {
		borderColor = colorWorking
	}
	bStyle := lipgloss.NewStyle().Foreground(borderColor)

	// Clear interior of card so Braille lines stop cleanly at card edges.
	for row := nd.y; row < nd.y+nd.h && row < h; row++ {
		for col := nd.x; col < nd.x+nd.w && col < w; col++ {
			if row >= 0 && col >= 0 {
				grid[row][col] = gridCell{ch: ' '}
			}
		}
	}

	// Rounded box borders.
	top := "╭" + strings.Repeat("─", nd.w-2) + "╮"
	bot := "╰" + strings.Repeat("─", nd.w-2) + "╯"
	writeGridText(grid, nd.x, nd.y, top, bStyle)
	writeGridText(grid, nd.x, nd.y+nd.h-1, bot, bStyle)
	for row := nd.y + 1; row < nd.y+nd.h-1; row++ {
		writeGridText(grid, nd.x, row, "│", bStyle)
		writeGridText(grid, nd.x+nd.w-1, row, "│", bStyle)
	}

	innerW := nd.w - 2
	// Row 1 inside card: @name + message count.
	nameColor := memberColor(nd.name, nd.isCoordinator)
	nameStyle := lipgloss.NewStyle().Bold(true).Foreground(nameColor)
	cntStr := fmt.Sprintf("%d", nd.msgCount)
	maxName := innerW - len(cntStr) - 1
	if maxName < 4 {
		maxName = 4
	}
	displayName := truncate("@"+nd.name, maxName)
	writeGridText(grid, nd.x+1, nd.y+1, displayName, nameStyle)
	writeGridText(grid, nd.x+1+innerW-len(cntStr), nd.y+1, cntStr, styleMuted)

	// Row 2 inside card: status + spinner / activity.
	var statusText string
	var statusStyle lipgloss.Style
	switch nd.status {
	case "working":
		spin := spinnerFrames[spinnerIdx%len(spinnerFrames)]
		label := "Working"
		if nd.activity != "" {
			label = nd.activity
		}
		statusText = truncate(spin+" "+label, innerW)
		statusStyle = styleWorkingText
	case "done":
		statusText = truncate("✓ Done", innerW)
		statusStyle = styleDoneBadge
	case "killed":
		statusText = truncate("× Killed", innerW)
		statusStyle = styleKilledText
	default:
		statusText = truncate("○ Waiting", innerW)
		statusStyle = styleWaitingText
	}
	writeGridText(grid, nd.x+1, nd.y+2, statusText, statusStyle)
}

func writeGridText(grid [][]gridCell, x, y int, text string, style lipgloss.Style) {
	if y < 0 || y >= len(grid) {
		return
	}
	row := grid[y]
	col := x
	for _, r := range text {
		if col >= 0 && col < len(row) {
			row[col] = gridCell{ch: r, style: style}
		}
		col++
	}
}

func curvedControlPoint(x0, y0, x1, y1, bend float64) (float64, float64) {
	mx := (x0 + x1) / 2
	my := (y0 + y1) / 2
	dx := x1 - x0
	dy := y1 - y0
	return mx - dy*bend, my + dx*bend
}

func outwardControlPoint(x0, y0, x1, y1, centerX, centerY, push float64) (float64, float64) {
	mx := (x0 + x1) / 2
	my := (y0 + y1) / 2
	vx := mx - centerX
	vy := my - centerY
	dist := math.Hypot(vx, vy)
	if dist < 1 {
		return curvedControlPoint(x0, y0, x1, y1, push)
	}
	span := math.Hypot(x1-x0, y1-y0)
	return mx + (vx/dist)*span*push, my + (vy/dist)*span*push
}

func resolveTopoStatus(rec *swarm.MemberRecord, hasDone bool, isCoord bool) string {
	if rec == nil {
		return "waiting"
	}
	if rec.Killed {
		return "killed"
	}
	eff := rec.EffectiveStatus()
	if eff == "working" {
		if !isCoord && hasDone && strings.TrimSpace(rec.Activity) == "" {
			return "done"
		}
		return "working"
	}
	if !isCoord && hasDone {
		return "done"
	}
	if eff == "stopped" {
		return "waiting"
	}
	return eff
}

func memberModel(rec *swarm.MemberRecord) string {
	if rec == nil {
		return ""
	}
	for _, m := range []string{rec.AppliedModel, rec.Model, rec.DesiredModel} {
		if s := formatModelShort(m); s != "" {
			return s
		}
	}
	return ""
}

func memberActivity(rec *swarm.MemberRecord) string {
	if rec == nil {
		return ""
	}
	return strings.TrimSpace(rec.Activity)
}

func clampInt(v, lo, hi int) int {
	if hi < lo {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
