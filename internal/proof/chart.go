package proof

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"time"
)

const (
	width, height            = 760.0, 340.0
	left, right, top, bottom = 64.0, 24.0, 76.0, 48.0

	surface, ink, muted, grid, series = "#ffffff", "#191919", "#666666", "#e6e6e6", "#257de0"
)

type Point struct {
	At    time.Time `json:"Timestamp"`
	Count float64   `json:"Maximum"`
}

// ReadPoints reads the Datapoints of "aws cloudwatch get-metric-statistics", which come in no order.
func ReadPoints(in io.Reader) ([]Point, error) {
	var points []Point
	if err := json.NewDecoder(in).Decode(&points); err != nil {
		return nil, err
	}
	slices.SortFunc(points, func(a, b Point) int { return a.At.Compare(b.At) })
	return points, nil
}

func Chart(out io.Writer, points []Point, closed, opened time.Time) error {
	if len(points) == 0 {
		return errors.New("no points to draw")
	}
	peak := slices.MaxFunc(points, func(a, b Point) int { return int(a.Count - b.Count) })
	step := niceStep(peak.Count / 4)
	limit := step * max(1, math.Ceil(peak.Count/step))
	first, last := closed, points[len(points)-1].At
	if points[0].At.Before(first) {
		first = points[0].At
	}
	x := func(t time.Time) float64 {
		return left + (width-left-right)*float64(t.Sub(first))/float64(max(last.Sub(first), time.Minute))
	}
	y := func(n float64) float64 { return height - bottom - (height-top-bottom)*n/limit }

	var b strings.Builder
	text := func(px, py float64, anchor, color string, size int, s string) {
		fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" text-anchor="%s" fill="%s" font-size="%d">%s</text>`+"\n", px, py, anchor, color, size, s)
	}
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %.0f %.0f" font-family="system-ui, sans-serif" role="img" aria-label="Notices waiting while the shop was closed">`+"\n", width, height)
	fmt.Fprintf(&b, `<rect width="%.0f" height="%.0f" fill="%s"/>`+"\n", width, height, surface)
	text(left, 28, "start", ink, 16, "Notices waiting in the queue")
	for n := 0.0; n <= limit; n += step {
		fmt.Fprintf(&b, `<line x1="%.1f" x2="%.1f" y1="%.1f" y2="%.1f" stroke="%s"/>`+"\n", left, width-right, y(n), y(n), grid)
		text(left-8, y(n)+4, "end", muted, 12, thousands(n))
	}
	for h := 0; !closed.Add(time.Duration(h) * time.Hour).After(last); h++ {
		text(x(closed.Add(time.Duration(h)*time.Hour)), height-bottom+20, "middle", muted, 12, fmt.Sprintf("%dh", h))
	}
	text(width-right, height-8, "end", muted, 12, "Hours since the shop closed")

	var line strings.Builder
	for _, p := range points {
		fmt.Fprintf(&line, "%.1f,%.1f ", x(p.At), y(p.Count))
	}
	fmt.Fprintf(&b, `<polygon points="%.1f,%.1f %s%.1f,%.1f" fill="%s" fill-opacity="0.1"/>`+"\n", x(points[0].At), y(0), line.String(), x(last), y(0), series)
	for _, mark := range []struct {
		at   time.Time
		name string
	}{{closed, "Shop closed"}, {opened, "Shop open again"}} {
		fmt.Fprintf(&b, `<line x1="%.1f" x2="%.1f" y1="%.1f" y2="%.1f" stroke="%s" stroke-width="1.5" stroke-dasharray="6 4"/>`+"\n", x(mark.at), x(mark.at), top-14, y(0), muted)
		text(x(mark.at), top-20, "middle", muted, 12, mark.name)
	}
	fmt.Fprintf(&b, `<polyline points="%s" fill="none" stroke="%s" stroke-width="2" stroke-linejoin="round" stroke-linecap="round"/>`+"\n", line.String(), series)
	fmt.Fprintf(&b, `<circle cx="%.1f" cy="%.1f" r="4" fill="%s" stroke="%s" stroke-width="2"/>`+"\n", x(peak.At), y(peak.Count), series, surface)
	text(x(peak.At), y(peak.Count)-10, "middle", ink, 12, thousands(peak.Count))
	b.WriteString("</svg>\n")
	_, err := io.WriteString(out, b.String())
	return err
}

func niceStep(rough float64) float64 {
	if rough <= 1 {
		return 1
	}
	power := math.Pow(10, math.Floor(math.Log10(rough)))
	for _, m := range []float64{1, 2, 2.5, 5} {
		if step := m * power; step >= rough && step == math.Trunc(step) {
			return step
		}
	}
	return 10 * power
}

func thousands(n float64) string {
	if n < 1000 {
		return fmt.Sprintf("%.0f", n)
	}
	return fmt.Sprintf("%d,%03d", int(n)/1000, int(n)%1000)
}
