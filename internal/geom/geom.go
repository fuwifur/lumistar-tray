// Package geom computes the outlines Lumistar draws in place of GDI+ pens.
//
// A GDI+ pen takes its width as a float in an XMM register, which Go cannot set safely from a
// syscall. The painter therefore fills these outlines instead. Points are float32 values that
// GDI+ reads from memory, so no float ever travels in a register.
package geom

import "math"

// Point is a float32 pair laid out exactly like GDI+'s PointF.
type Point struct{ X, Y float32 }

// ArcBand returns the closed outline of a band of half width hw around an elliptical arc.
// The arc is centered on (cx, cy) with radii rx and ry. It starts at startDeg and sweeps sweepDeg,
// both in degrees measured clockwise from the positive x axis, which is the GDI+ convention.
func ArcBand(cx, cy, rx, ry, hw, startDeg, sweepDeg float64) []Point {
	n := int(math.Max(8, math.Abs(sweepDeg)/3))
	pts := make([]Point, 0, 2*(n+1))
	for i := 0; i <= n; i++ {
		c, s := sincos(startDeg, sweepDeg, i, n)
		pts = append(pts, Point{float32(cx + (rx+hw)*c), float32(cy + (ry+hw)*s)})
	}
	for i := n; i >= 0; i-- {
		c, s := sincos(startDeg, sweepDeg, i, n)
		pts = append(pts, Point{float32(cx + (rx-hw)*c), float32(cy + (ry-hw)*s)})
	}
	return pts
}

// LineBand returns the quadrilateral covering the segment from (x1, y1) to (x2, y2) with half width hw.
// It returns nil for a zero-length segment.
func LineBand(x1, y1, x2, y2, hw float64) []Point {
	dx, dy := x2-x1, y2-y1
	length := math.Hypot(dx, dy)
	if length == 0 {
		return nil
	}
	nx, ny := -dy/length*hw, dx/length*hw
	return []Point{
		{float32(x1 + nx), float32(y1 + ny)},
		{float32(x2 + nx), float32(y2 + ny)},
		{float32(x2 - nx), float32(y2 - ny)},
		{float32(x1 - nx), float32(y1 - ny)},
	}
}

// Circle returns n points on the circle of radius r centered on (cx, cy). Filling it draws a round line cap.
func Circle(cx, cy, r float64, n int) []Point {
	pts := make([]Point, n)
	for i := range pts {
		a := 2 * math.Pi * float64(i) / float64(n)
		pts[i] = Point{float32(cx + r*math.Cos(a)), float32(cy + r*math.Sin(a))}
	}
	return pts
}

func sincos(startDeg, sweepDeg float64, i, n int) (float64, float64) {
	a := (startDeg + sweepDeg*float64(i)/float64(n)) * math.Pi / 180
	return math.Cos(a), math.Sin(a)
}
