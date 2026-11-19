package templates

import (
	"hash/fnv"
	"math"
	"strconv"
	"strings"

	"github.com/bloomyindev/ilots-manager/internal/models"
)

// The main island is drawn around (0, 0); each slot gets an islet on a ring around it.
const (
	firstRing = 88.0
	ringGap   = 38.0
	isletR    = 10.0
	isletGap  = 8.0
	dotRadius = 4.0
	margin    = isletR*1.1 + 4
)

type archipelago struct {
	Half   float64
	Islets []islet
}

type islet struct {
	Slot       int
	Label      string
	Path       string
	X, Y       float64
	DotX, DotY float64
}

func (a archipelago) ViewBox() string {
	return num(-a.Half) + " " + num(-a.Half) + " " + num(2*a.Half) + " " + num(2*a.Half)
}

func num(f float64) string {
	return strconv.FormatFloat(f, 'f', 1, 64)
}

func ringRadius(ring int) float64 {
	return firstRing + float64(ring)*ringGap
}

func layoutArchipelago(slots []models.Slot) archipelago {
	a := archipelago{Half: firstRing + margin}
	i := 0
	for ring, count := range ringCounts(len(slots)) {
		radius := ringRadius(ring)
		offset := 0.0
		if ring%2 == 1 {
			offset = math.Pi / float64(count)
		}
		for j := range count {
			angle := -math.Pi/2 + offset + 2*math.Pi*float64(j)/float64(count)
			a.Islets = append(a.Islets, placeIslet(slots[i], radius, angle))
			i++
		}
		a.Half = radius + margin
	}
	return a
}

// ringCounts uses as few rings as fit n islets, then shares them out in proportion to each
// ring's capacity so the outer ring is not left nearly empty.
func ringCounts(n int) []int {
	var caps []int
	total := 0
	for total < n {
		c := int(2 * math.Pi * ringRadius(len(caps)) / (2*isletR + isletGap))
		caps = append(caps, c)
		total += c
	}
	counts := make([]int, len(caps))
	given := 0
	for k, c := range caps {
		counts[k] = n * c / total
		given += counts[k]
	}
	for k := len(counts) - 1; given < n; k = (k + len(counts) - 1) % len(counts) {
		if counts[k] < caps[k] {
			counts[k]++
			given++
		}
	}
	return counts
}

func placeIslet(s models.Slot, ring, angle float64) islet {
	x, y := ring*math.Cos(angle), ring*math.Sin(angle)
	// Off centre so the islets don't look stamped, but well inside blob's 0.8 r minimum.
	dot := float64(s.Slot) * 2.4
	return islet{
		Slot:  s.Slot,
		Label: s.Name + " (" + s.Game + ")",
		Path:  blob(s.Game, x, y, isletR),
		X:     x, Y: y,
		DotX: x + 0.3*isletR*math.Cos(dot), DotY: y + 0.3*isletR*math.Sin(dot),
	}
}

// blob draws an irregular closed shape seeded by the game name, so a game keeps its silhouette
// in every room and two players of one game get twin islets.
func blob(game string, cx, cy, r float64) string {
	h := fnv.New128a()
	_, _ = h.Write([]byte(game))
	seed := h.Sum(nil)

	const points = 8
	rotation := float64(seed[points]) / 255 * 2 * math.Pi
	px, py := make([]float64, points), make([]float64, points)
	for k := range points {
		a := rotation + 2*math.Pi*float64(k)/points
		d := r * (0.8 + 0.3*float64(seed[k])/255)
		px[k], py[k] = cx+d*math.Cos(a), cy+d*math.Sin(a)
	}

	var b strings.Builder
	mid := func(k int) (float64, float64) {
		n := (k + 1) % points
		return (px[k] + px[n]) / 2, (py[k] + py[n]) / 2
	}
	mx, my := mid(points - 1)
	b.WriteString("M" + num(mx) + " " + num(my))
	for k := range points {
		mx, my = mid(k)
		b.WriteString("Q" + num(px[k]) + " " + num(py[k]) + " " + num(mx) + " " + num(my))
	}
	b.WriteString("Z")
	return b.String()
}
