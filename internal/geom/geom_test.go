package geom

import (
	"math"
	"testing"
)

const tol = 1e-3

func dist(p Point, cx, cy float64) float64 {
	return math.Hypot(float64(p.X)-cx, float64(p.Y)-cy)
}

func TestArcBandRadii(t *testing.T) {
	pts := ArcBand(50, 40, 10, 10, 2, 180, 180)
	n := len(pts) / 2
	if len(pts)%2 != 0 || n < 9 {
		t.Fatalf("unexpected point count %d", len(pts))
	}
	for i := 0; i < n; i++ {
		if d := dist(pts[i], 50, 40); math.Abs(d-12) > tol {
			t.Fatalf("outer point %d at radius %.4f, want 12", i, d)
		}
		if d := dist(pts[len(pts)-1-i], 50, 40); math.Abs(d-8) > tol {
			t.Fatalf("inner point %d at radius %.4f, want 8", i, d)
		}
	}
}

func TestArcBandCoversTheSweep(t *testing.T) {
	// A 180 degree sweep starting at 180 degrees runs over the top half (y decreases on screen).
	pts := ArcBand(0, 0, 10, 10, 1, 180, 180)
	n := len(pts) / 2
	if math.Abs(float64(pts[0].X)+11) > tol || math.Abs(float64(pts[n-1].X)-11) > tol {
		t.Fatalf("arc ends at x=%v and x=%v, want -11 and 11", pts[0].X, pts[n-1].X)
	}
	if pts[n/2].Y > 0 {
		t.Fatalf("middle of the top half has y=%v, want negative (above the centre)", pts[n/2].Y)
	}
}

func TestLineBandCornersAreHalfWidthFromTheLine(t *testing.T) {
	quad := LineBand(0, 0, 10, 0, 1.5)
	if len(quad) != 4 {
		t.Fatalf("got %d corners, want 4", len(quad))
	}
	for _, p := range quad {
		if math.Abs(math.Abs(float64(p.Y))-1.5) > tol {
			t.Fatalf("corner %+v is %.4f from the line, want 1.5", p, math.Abs(float64(p.Y)))
		}
	}
}

func TestLineBandZeroLength(t *testing.T) {
	if LineBand(3, 3, 3, 3, 1) != nil {
		t.Fatal("zero-length segment must return nil")
	}
}

func TestCircleRadius(t *testing.T) {
	pts := Circle(5, 6, 4, 12)
	if len(pts) != 12 {
		t.Fatalf("got %d points, want 12", len(pts))
	}
	for i, p := range pts {
		if d := dist(p, 5, 6); math.Abs(d-4) > tol {
			t.Fatalf("point %d at radius %.4f, want 4", i, d)
		}
	}
}
