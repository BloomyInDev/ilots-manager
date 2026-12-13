package main

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bloomyindev/ilots-manager/modules/sdk"
)

const (
	width, height = 640, 240
	padTop        = 12
	padBottom     = 26
	padLeft       = 40
	hour          = int64(time.Hour / time.Millisecond)
	// endLabels is how many players at most get their name at the end of their line.
	endLabels = 4
)

// colors is how many --c variables chart.templ defines: the dataviz reference categorical palette.
const colors = 8

// dashes tells apart players sharing a color past the eighth.
var dashes = []string{"", "7 4", "2 3"}

type player struct {
	sdk.Slot
	index  int
	checks []int64
	mine   bool
}

func (p player) stroke() string { return fmt.Sprintf("var(--c%d)", p.index%colors) }

func (p player) dash() string { return dashes[min(p.index/colors, len(dashes)-1)] }

// segment is a session as drawn: its place on the x axis.
type segment struct {
	session
	x, w float64
}

func (g segment) at(t int64) float64 {
	if g.End == g.Start {
		return g.x
	}
	return g.x + g.w*float64(t-g.Start)/float64(g.End-g.Start)
}

// chartPlayers is empty until someone has a check.
func chartPlayers(st state, room sdk.Room, viewer sdk.Viewer) []player {
	var players []player
	total := 0
	for _, s := range room.Slots {
		if s.Type != "player" {
			continue
		}
		checks := slices.Clone(st.Checks[s.Slot])
		slices.Sort(checks)
		total += len(checks)
		players = append(players, player{Slot: s, index: len(players), checks: checks,
			mine: slices.Contains(viewer.Slots, s.Slot)})
	}
	if total == 0 {
		return nil
	}
	return players
}

// shown are the sessions worth drawing: those with a check in them, and the current one.
func shown(st state, players []player) []session {
	var out []session
	for _, s := range st.Sessions {
		has := slices.ContainsFunc(players, func(p player) bool {
			i, _ := slices.BinarySearch(p.checks, s.Start)
			return i < len(p.checks) && p.checks[i] <= s.End
		})
		if has || s.Open {
			out = append(out, s)
		}
	}
	return out
}

// plot is the chart laid out, for chart.templ to draw. Coordinates are in the SVG's viewBox.
type plot struct {
	Right, Bottom, Height float64
	Grid                  []gridline
	Gaps                  []gap
	Busy                  []band
	Ticks                 []tick
	Lines                 []line
	Ends                  []endLabel
}

type gridline struct {
	Y     float64
	Count int
}

type band struct{ X, W float64 }

type gap struct {
	band
	Lasted string
}

type tick struct {
	X            float64
	Text, Anchor string
}

type line struct {
	player
	Path string
}

type endLabel struct {
	X, Y float64
	Text string
}

func layout(st state, players []player) plot {
	padRight := 8.0
	labelled := len(players) <= endLabels
	if labelled {
		padRight = 90
	}
	plotW := width - padLeft - padRight
	plotBottom := float64(height - padBottom)
	plotH := plotBottom - padTop

	sessions := shown(st, players)
	n := float64(len(sessions))
	gapW := min(16, plotW/(4*n))
	if len(sessions) == 1 {
		gapW = 0
	}
	avail := plotW - gapW*(n-1)
	floor := min(24, avail/(2*n))
	var span int64
	for _, s := range sessions {
		span += s.End - s.Start
	}
	segs := make([]segment, len(sessions))
	x := float64(padLeft)
	for i, s := range sessions {
		w := floor
		if span > 0 {
			w += (avail - floor*n) * float64(s.End-s.Start) / float64(span)
		} else {
			w = avail / n
		}
		segs[i] = segment{session: s, x: x, w: w}
		x += w + gapW
	}

	most := 0
	for _, p := range players {
		most = max(most, len(p.checks))
	}
	step := niceStep(most)
	top := (most + step - 1) / step * step
	y := func(c int) float64 { return plotBottom - plotH*float64(c)/float64(top) }

	out := plot{Right: padLeft + plotW, Bottom: plotBottom, Height: plotH, Ticks: timeTicks(segs)}
	for c := 0; c <= top; c += step {
		out.Grid = append(out.Grid, gridline{y(c), c})
	}
	for i := 1; i < len(segs); i++ {
		prev, next := segs[i-1], segs[i]
		out.Gaps = append(out.Gaps, gap{band{prev.x + prev.w + gapW*0.25, gapW * 0.5}, duration(next.Start - prev.End)})
	}
	if from, _, ok := busiestHour(players); ok {
		for _, g := range segs {
			lo, hi := max(from, g.Start), min(from+hour, g.End)
			if lo < hi {
				out.Busy = append(out.Busy, band{g.at(lo), max(g.at(hi)-g.at(lo), 1)})
			}
		}
	}
	for _, p := range players {
		out.Lines = append(out.Lines, line{p, path(p.checks, segs, y)})
	}
	// The viewer's own lines last, on top of the others.
	slices.SortStableFunc(out.Lines, func(a, c line) int {
		if a.mine == c.mine {
			return 0
		}
		if a.mine {
			return 1
		}
		return -1
	})
	if labelled {
		out.Ends = endLabelsAt(players, segs[len(segs)-1], y)
	}
	return out
}

// path draws the steps of one player's count, a separate subpath per segment so that nothing
// crosses a gap.
func path(checks []int64, segs []segment, y func(int) float64) string {
	var d strings.Builder
	for _, g := range segs {
		c, _ := slices.BinarySearch(checks, g.Start)
		fmt.Fprintf(&d, "M%.1f %.1f", g.x, y(c))
		for c < len(checks) && checks[c] <= g.End {
			c++
			fmt.Fprintf(&d, "H%.1fV%.1f", g.at(checks[c-1]), y(c))
		}
		fmt.Fprintf(&d, "H%.1f", g.x+g.w)
	}
	return d.String()
}

func endLabelsAt(players []player, last segment, y func(int) float64) []endLabel {
	labels := make([]endLabel, len(players))
	for i, p := range players {
		c, _ := slices.BinarySearch(p.checks, last.End+1)
		labels[i] = endLabel{last.x + last.w + 6, y(c), fmt.Sprintf("%s %d", p.Name, c)}
	}
	slices.SortFunc(labels, func(a, c endLabel) int { return cmp.Compare(a.Y, c.Y) })
	const spacing = 13.0
	for i := 1; i < len(labels); i++ {
		labels[i].Y = max(labels[i].Y, labels[i-1].Y+spacing)
	}
	if over := labels[len(labels)-1].Y - float64(height-padBottom); over > 0 {
		for i := range labels {
			labels[i].Y -= over
		}
	}
	return labels
}

var tickSteps = []time.Duration{15 * time.Minute, 30 * time.Minute, time.Hour, 2 * time.Hour, 3 * time.Hour,
	6 * time.Hour, 12 * time.Hour, 24 * time.Hour, 48 * time.Hour, 7 * 24 * time.Hour}

// timeTicks labels each segment's start, then round times inside it where their text fits.
func timeTicks(segs []segment) []tick {
	var ticks []tick
	const charW, pad = 6.2, 10.0
	lastRight, lastDay := math.Inf(-1), ""
	put := func(x float64, t int64, anchor string) {
		at := time.UnixMilli(t).UTC()
		text, day := at.Format("15:04"), at.Format("Jan 2")
		if day != lastDay {
			text = day + " " + text
		}
		w := charW * float64(len(text))
		left := x
		if anchor == "middle" {
			left -= w / 2
		}
		if left < lastRight+pad {
			return
		}
		ticks = append(ticks, tick{x, text, anchor})
		lastRight, lastDay = left+w, day
	}
	for _, g := range segs {
		put(g.x, g.Start, "start")
		if g.End == g.Start {
			continue
		}
		pxPerMs := g.w / float64(g.End-g.Start)
		step := int64(tickSteps[len(tickSteps)-1] / time.Millisecond)
		for _, s := range tickSteps {
			if ms := int64(s / time.Millisecond); float64(ms)*pxPerMs >= 56 {
				step = ms
				break
			}
		}
		for t := (g.Start/step + 1) * step; t < g.End; t += step {
			if x := g.at(t); g.x+g.w-x > 20 {
				put(x, t, "middle")
			}
		}
	}
	return ticks
}

func niceStep(most int) int {
	for _, s := range []int{1, 2, 5, 10, 20, 25, 50, 100, 200, 250, 500, 1000, 2000, 2500, 5000} {
		if most/s <= 5 {
			return s
		}
	}
	return 10000
}

// busiestHour is the hour, from its start, holding the most checks, the earliest on a tie.
func busiestHour(players []player) (int64, int, bool) {
	var all []int64
	for _, p := range players {
		all = append(all, p.checks...)
	}
	slices.Sort(all)
	best, from := 0, int64(0)
	j := 0
	for i, t := range all {
		for all[j] <= t-hour {
			j++
		}
		if n := i - j + 1; n > best {
			best, from = n, all[j]
		}
	}
	return from, best, best > 0
}

// sharesOf is who made the checks of the hour starting at from, "Alice 3, Bob 1".
func sharesOf(players []player, from int64) string {
	type share struct {
		name string
		n    int
	}
	var shares []share
	for _, p := range players {
		lo, _ := slices.BinarySearch(p.checks, from)
		hi, _ := slices.BinarySearch(p.checks, from+hour)
		if hi > lo {
			shares = append(shares, share{p.Name, hi - lo})
		}
	}
	slices.SortStableFunc(shares, func(a, c share) int { return c.n - a.n })
	parts := make([]string, len(shares))
	for i, s := range shares {
		parts[i] = fmt.Sprintf("%s %d", s.name, s.n)
	}
	return strings.Join(parts, ", ")
}

// px is a coordinate as the SVG writes it.
func px(f float64) string { return strconv.FormatFloat(f, 'f', 1, 64) }

func duration(ms int64) string {
	d := time.Duration(ms) * time.Millisecond
	switch {
	case d >= 24*time.Hour:
		return fmt.Sprintf("%d d %d h", d/(24*time.Hour), d%(24*time.Hour)/time.Hour)
	case d >= time.Hour:
		return fmt.Sprintf("%d h %d min", d/time.Hour, d%time.Hour/time.Minute)
	default:
		return fmt.Sprintf("%d min", max(d/time.Minute, 1))
	}
}
