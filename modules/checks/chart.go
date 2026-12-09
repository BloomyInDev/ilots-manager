package main

import (
	"cmp"
	"fmt"
	"html"
	"math"
	"slices"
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

// The dataviz reference categorical palette, light then dark, in slot order.
var palette = [][2]string{
	{"#257de0", "#338ced"}, {"#f47230", "#e76624"}, {"#00b894", "#00a888"}, {"#f2a600", "#d28e05"},
	{"#ee7fac", "#e24d8b"}, {"#008a17", "#0aac23"}, {"#6a4ce2", "#9887ef"}, {"#ec4647", "#eb6263"},
}

// dashes tells apart players sharing a color past the eighth.
var dashes = []string{"", "7 4", "2 3"}

const style = `<style>
.checks-ot{--c0:#257de0;--c1:#f47230;--c2:#00b894;--c3:#f2a600;--c4:#ee7fac;--c5:#008a17;--c6:#6a4ce2;--c7:#ec4647}
@media (prefers-color-scheme: dark){:root:not([data-theme="light"]) .checks-ot{` + darkVars + `}}
:root[data-theme="dark"] .checks-ot{` + darkVars + `}
.checks-ot svg{display:block;width:100%;height:auto;overflow:visible}
.checks-ot text{fill:var(--muted);font-size:11px;font-family:var(--sans)}
.checks-ot .grid{stroke:var(--line);stroke-width:1}
.checks-ot .gap{fill:var(--bg);stroke:var(--line);stroke-dasharray:3 3}
.checks-ot .busy{fill:var(--accent);opacity:.07}
.checks-ot .line{fill:none;stroke-width:2;stroke-linejoin:round;stroke-linecap:round}
.checks-ot.claimed .line{opacity:.35}
.checks-ot.claimed .line.mine{opacity:1;stroke-width:3}
.checks-ot .end{fill:var(--text)}
.checks-ot ul{list-style:none;display:flex;flex-wrap:wrap;gap:.25rem 1rem;margin:.5rem 0 0;padding:0;font-size:.9em}
.checks-ot li svg{display:inline;width:18px;height:8px;margin-right:.35rem}
.checks-ot.claimed li:not(.mine){color:var(--muted)}
.checks-ot .busiest{margin:.5rem 0 0}
</style>`

const darkVars = `--c0:#338ced;--c1:#e76624;--c2:#00a888;--c3:#d28e05;--c4:#e24d8b;--c5:#0aac23;--c6:#9887ef;--c7:#eb6263`

type player struct {
	sdk.Slot
	index  int
	checks []int64
	mine   bool
}

func (p player) stroke() string {
	s := fmt.Sprintf(`stroke="var(--c%d)"`, p.index%len(palette))
	if d := dashes[min(p.index/len(palette), len(dashes)-1)]; d != "" {
		s += fmt.Sprintf(` stroke-dasharray="%s"`, d)
	}
	return s
}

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

func render(st state, room sdk.Room, viewer sdk.Viewer) string {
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
		return `<p class="muted">No checks yet.</p>`
	}
	claimed := slices.ContainsFunc(players, func(p player) bool { return p.mine })

	var b strings.Builder
	b.WriteString(style)
	class := "checks-ot"
	if claimed {
		class += " claimed"
	}
	fmt.Fprintf(&b, `<div class="%s">`, class)
	chart(&b, st, players)
	legend(&b, players)
	busiest(&b, players)
	b.WriteString(`</div>`)
	return b.String()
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

func chart(b *strings.Builder, st state, players []player) {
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

	fmt.Fprintf(b, `<svg viewBox="0 0 %d %d" role="img" aria-label="Cumulative checks per player over the time the room was awake">`, width, height)
	for c := 0; c <= top; c += step {
		fmt.Fprintf(b, `<line class="grid" x1="%d" x2="%.1f" y1="%.1f" y2="%.1f"/>`, padLeft, padLeft+plotW, y(c), y(c))
		fmt.Fprintf(b, `<text x="%d" y="%.1f" text-anchor="end" dominant-baseline="middle">%d</text>`, padLeft-6, y(c), c)
	}
	for i := 1; i < len(segs); i++ {
		prev, next := segs[i-1], segs[i]
		fmt.Fprintf(b, `<rect class="gap" x="%.1f" y="%d" width="%.1f" height="%.1f"><title>Not drawn: %s asleep or not recorded</title></rect>`,
			prev.x+prev.w+gapW*0.25, padTop, gapW*0.5, plotH, duration(next.Start-prev.End))
	}
	if from, _, ok := busiestHour(players); ok {
		for _, g := range segs {
			lo, hi := max(from, g.Start), min(from+hour, g.End)
			if lo < hi {
				fmt.Fprintf(b, `<rect class="busy" x="%.1f" y="%d" width="%.1f" height="%.1f"/>`, g.at(lo), padTop, max(g.at(hi)-g.at(lo), 1), plotH)
			}
		}
	}
	timeTicks(b, segs, plotBottom)

	order := slices.Clone(players)
	slices.SortStableFunc(order, func(a, c player) int {
		if a.mine == c.mine {
			return 0
		}
		if a.mine {
			return 1
		}
		return -1
	})
	for _, p := range order {
		class := "line"
		if p.mine {
			class += " mine"
		}
		fmt.Fprintf(b, `<path class="%s" %s d="%s"><title>%s: %d checks</title></path>`,
			class, p.stroke(), path(p.checks, segs, y), html.EscapeString(p.Name), len(p.checks))
	}
	if labelled {
		endLabelsAt(b, players, segs[len(segs)-1], y)
	}
	b.WriteString(`</svg>`)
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

func endLabelsAt(b *strings.Builder, players []player, last segment, y func(int) float64) {
	type label struct {
		y    float64
		text string
	}
	labels := make([]label, len(players))
	for i, p := range players {
		c, _ := slices.BinarySearch(p.checks, last.End+1)
		labels[i] = label{y(c), fmt.Sprintf("%s %d", p.Name, c)}
	}
	slices.SortFunc(labels, func(a, c label) int { return cmp.Compare(a.y, c.y) })
	const gap = 13.0
	for i := 1; i < len(labels); i++ {
		labels[i].y = max(labels[i].y, labels[i-1].y+gap)
	}
	if over := labels[len(labels)-1].y - float64(height-padBottom); over > 0 {
		for i := range labels {
			labels[i].y -= over
		}
	}
	for _, l := range labels {
		fmt.Fprintf(b, `<text class="end" x="%.1f" y="%.1f" dominant-baseline="middle">%s</text>`,
			last.x+last.w+6, l.y, html.EscapeString(l.text))
	}
}

var tickSteps = []time.Duration{15 * time.Minute, 30 * time.Minute, time.Hour, 2 * time.Hour, 3 * time.Hour,
	6 * time.Hour, 12 * time.Hour, 24 * time.Hour, 48 * time.Hour, 7 * 24 * time.Hour}

// timeTicks labels each segment's start, then round times inside it where their text fits.
func timeTicks(b *strings.Builder, segs []segment, plotBottom float64) {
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
		fmt.Fprintf(b, `<line class="grid" x1="%.1f" x2="%.1f" y1="%.1f" y2="%.1f"/>`, x, x, plotBottom, plotBottom+4)
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" text-anchor="%s">%s</text>`, x, plotBottom+16, anchor, text)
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
	b.WriteString(`<text x="` + fmt.Sprint(width-2) + `" y="` + fmt.Sprintf("%.1f", plotBottom+16) + `" text-anchor="end">UTC</text>`)
}

func niceStep(most int) int {
	for _, s := range []int{1, 2, 5, 10, 20, 25, 50, 100, 200, 250, 500, 1000, 2000, 2500, 5000} {
		if most/s <= 5 {
			return s
		}
	}
	return 10000
}

func legend(b *strings.Builder, players []player) {
	b.WriteString(`<ul>`)
	for _, p := range players {
		class := ""
		if p.mine {
			class = ` class="mine"`
		}
		fmt.Fprintf(b, `<li%s><svg viewBox="0 0 18 8" aria-hidden="true"><line x1="1" x2="17" y1="4" y2="4" stroke-width="3" %s/></svg>%s <strong>%d</strong></li>`,
			class, p.stroke(), html.EscapeString(p.Name), len(p.checks))
	}
	b.WriteString(`</ul>`)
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

func busiest(b *strings.Builder, players []player) {
	from, n, ok := busiestHour(players)
	if !ok {
		return
	}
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
		parts[i] = fmt.Sprintf("%s %d", html.EscapeString(s.name), s.n)
	}
	start, end := time.UnixMilli(from).UTC(), time.UnixMilli(from+hour).UTC()
	fmt.Fprintf(b, `<p class="busiest">Busiest hour: <time datetime="%s">%s to %s UTC</time>, <strong>%d checks</strong> <span class="muted">(%s)</span></p>`,
		start.Format(time.RFC3339), start.Format("Jan 2 15:04"), end.Format("15:04"), n, strings.Join(parts, ", "))
}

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
