package main

import (
	"image"
	"testing"
)

func TestArrangeKeepsEveryPixel(t *testing.T) {
	const w = 33
	crop := image.Rect(1, 2, w, 29)
	rgba := make([]byte, w*29*4)
	for _, order := range []string{"random", "lines", "lines-up", "columns", "diagonal", "center",
		"outside", "spiral", "octagram", "concentric", "hilbert", "zigzag", "grid", "honeycomb", "gyroid", "interlace", "coarse", "blocks", "colors"} {
		var points []image.Point
		for y := crop.Min.Y; y < crop.Max.Y; y++ {
			for x := crop.Min.X; x < crop.Max.X; x++ {
				points = append(points, image.Pt(x, y))
			}
		}
		arrange(points, order, crop, rgba, w)
		seen := map[image.Point]bool{}
		for _, p := range points {
			if !p.In(crop) || seen[p] {
				t.Fatalf("%s: bad point %v", order, p)
			}
			seen[p] = true
		}
		if len(seen) != crop.Dx()*crop.Dy() {
			t.Fatalf("%s: %d pixels", order, len(seen))
		}
	}
}

func TestHilbertStepsToNeighbours(t *testing.T) {
	const n = 16
	var path [n * n]image.Point
	for y := range n {
		for x := range n {
			path[hilbert(n, x, y)] = image.Pt(x, y)
		}
	}
	for i := 1; i < len(path); i++ {
		if d := path[i].Sub(path[i-1]); d.X*d.X+d.Y*d.Y != 1 {
			t.Fatalf("jump at %d: %v to %v", i, path[i-1], path[i])
		}
	}
}

func TestBayerIsAPermutation(t *testing.T) {
	seen := map[int]bool{}
	for y := range 8 {
		for x := range 8 {
			seen[bayer(x, y)] = true
		}
	}
	if len(seen) != 64 {
		t.Fatalf("only %d ranks", len(seen))
	}
}
