package main

import (
	"cmp"
	"image"
	"math"
	"math/rand/v2"
	"slices"
)

// bayer ranks the pixels of an 8x8 tile so that every prefix is spread evenly.
func bayer(x, y int) int {
	v := 0
	for bit := range 3 {
		bx, by := x>>bit&1, y>>bit&1
		v = v<<2 | (bx^by)<<1 | by
	}
	return v
}

// hilbert is the distance of x,y along the Hilbert curve filling a square of
// side n, a power of two.
func hilbert(n, x, y int) int {
	d := 0
	for s := n / 2; s > 0; s /= 2 {
		rx, ry := 0, 0
		if x&s > 0 {
			rx = 1
		}
		if y&s > 0 {
			ry = 1
		}
		d += s * s * ((3 * rx) ^ ry)
		if ry == 0 {
			if rx == 1 {
				x, y = n-1-x, n-1-y
			}
			x, y = y, x
		}
	}
	return d
}

// depth is the distance of every pixel of crop to the nearest transparent
// pixel or border, in thirds of a pixel (two-pass chamfer transform).
func depth(crop image.Rectangle, rgba []byte, w int) func(image.Point) int {
	cw, ch := crop.Dx(), crop.Dy()
	d := make([]int, (cw+2)*(ch+2)) // one pixel of zeros around the picture
	at := func(x, y int) int { return (y+1)*(cw+2) + x + 1 }
	for y := range ch {
		for x := range cw {
			if rgba[((y+crop.Min.Y)*w+x+crop.Min.X)*4+3] >= 128 {
				d[at(x, y)] = math.MaxInt32
			}
		}
	}
	for y := range ch {
		for x := range cw {
			d[at(x, y)] = min(d[at(x, y)], d[at(x-1, y)]+3, d[at(x, y-1)]+3, d[at(x-1, y-1)]+4, d[at(x+1, y-1)]+4)
		}
	}
	for y := ch - 1; y >= 0; y-- {
		for x := cw - 1; x >= 0; x-- {
			d[at(x, y)] = min(d[at(x, y)], d[at(x+1, y)]+3, d[at(x, y+1)]+3, d[at(x+1, y+1)]+4, d[at(x-1, y+1)]+4)
		}
	}
	return func(p image.Point) int { return d[at(p.X-crop.Min.X, p.Y-crop.Min.Y)] }
}

// honeycomb returns the hexagonal cell of p and whether p is on its wall.
func honeycomb(p image.Point) (cell int, wall bool) {
	const side = 24.0
	height := side * math.Sqrt(3) / 2
	row := int(math.Round(float64(p.Y) / height))
	best, second := math.Inf(1), math.Inf(1)
	for r := row - 1; r <= row+1; r++ {
		shift := float64(r&1) * side / 2
		col := int(math.Round((float64(p.X) - shift) / side))
		for c := col - 1; c <= col+1; c++ {
			d := math.Hypot(float64(p.X)-float64(c)*side-shift, float64(p.Y)-float64(r)*height)
			if d < best {
				best, second, cell = d, best, r*10000+c
			} else if d < second {
				second = d
			}
		}
	}
	return cell, second-best < 2.5
}

// arrange sorts the pixels into the order in which they get painted. rgba is
// the first frame, w its width. Unknown names mean random order.
func arrange(points []image.Point, order string, crop image.Rectangle, rgba []byte, w int) {
	rand.Shuffle(len(points), func(i, j int) { points[i], points[j] = points[j], points[i] })

	cx := float64(crop.Min.X+crop.Max.X-1) / 2
	cy := float64(crop.Min.Y+crop.Max.Y-1) / 2
	radius := func(p image.Point) float64 { return math.Hypot(float64(p.X)-cx, float64(p.Y)-cy) }
	// Position in reading order, used to break ties.
	read := func(p image.Point) float64 { return float64(p.Y*w + p.X) }
	blocks := map[image.Point]float64{}
	turn := func(p image.Point) float64 { return math.Atan2(float64(p.Y)-cy, float64(p.X)-cx)/(2*math.Pi) + 0.5 }
	// spiral ranks by the turn of a spiral with the given radius at p.
	spiral := func(p image.Point, r float64) (float64, float64) {
		const pitch = 24 // distance between two turns
		a := turn(p)
		return math.Floor(r/pitch-a) + a, r
	}
	side := 1
	for side < crop.Dx() || side < crop.Dy() {
		side *= 2
	}
	var edge func(image.Point) int
	if order == "concentric" {
		edge = depth(crop, rgba, w)
	}

	var key func(p image.Point) (float64, float64)
	switch order {
	case "lines":
		key = func(p image.Point) (float64, float64) { return float64(p.Y), float64(p.X) }
	case "lines-up":
		key = func(p image.Point) (float64, float64) { return float64(-p.Y), float64(p.X) }
	case "columns":
		key = func(p image.Point) (float64, float64) { return float64(p.X), float64(p.Y) }
	case "diagonal":
		key = func(p image.Point) (float64, float64) { return float64(p.X + p.Y), float64(p.X) }
	case "center":
		key = func(p image.Point) (float64, float64) { return radius(p), 0 }
	case "outside":
		key = func(p image.Point) (float64, float64) { return -radius(p), 0 }
	case "spiral":
		key = func(p image.Point) (float64, float64) { return spiral(p, radius(p)) }
	case "octagram": // a spiral in the shape of an eight-pointed star
		key = func(p image.Point) (float64, float64) {
			tip := math.Abs(2*math.Mod(turn(p)*8, 1) - 1) // 1 at a tip, 0 between
			return spiral(p, radius(p)/(1+0.6*tip))
		}
	case "concentric": // rings following the outline of the shape
		key = func(p image.Point) (float64, float64) { return float64(edge(p) / 6), turn(p) }
	case "hilbert":
		key = func(p image.Point) (float64, float64) {
			return float64(hilbert(side, p.X-crop.Min.X, p.Y-crop.Min.Y)), 0
		}
	case "zigzag": // back and forth, line by line
		key = func(p image.Point) (float64, float64) {
			return float64(p.Y), float64(p.X * (1 - 2*(p.Y&1)))
		}
	case "grid": // both diagonals of a lattice, then the holes
		key = func(p image.Point) (float64, float64) {
			switch {
			case (p.X+p.Y)&15 < 2:
				return float64((p.X + p.Y) / 16), float64(p.X)
			case (p.X-p.Y)&15 < 2:
				return float64(10000 + (p.X-p.Y)>>4), float64(p.X)
			}
			return 20000, read(p)
		}
	case "honeycomb": // the walls first, then cell by cell
		key = func(p image.Point) (float64, float64) {
			cell, wall := honeycomb(p)
			if wall {
				return math.MinInt32, read(p)
			}
			return float64(cell), read(p)
		}
	case "gyroid": // bands growing out of the lines of a gyroid slice
		key = func(p image.Point) (float64, float64) {
			const k, z = 2 * math.Pi / 48, 1.0
			x, y := float64(p.X)*k, float64(p.Y)*k
			g := math.Sin(x)*math.Cos(y) + math.Sin(y)*math.Cos(z) + math.Sin(z)*math.Cos(x)
			return math.Floor(math.Abs(g) * 12), float64(p.X)
		}
	case "interlace": // every 8th line first, then the gaps
		key = func(p image.Point) (float64, float64) { return float64(bayer(0, p.Y&7)), read(p) }
	case "coarse": // a coarse grid of the whole picture first, then sharper
		key = func(p image.Point) (float64, float64) { return float64(bayer(p.X&7, p.Y&7)), read(p) }
	case "blocks": // whole 16x16 tiles in random order
		key = func(p image.Point) (float64, float64) {
			tile := image.Pt(p.X/16, p.Y/16)
			if _, ok := blocks[tile]; !ok {
				blocks[tile] = rand.Float64()
			}
			return blocks[tile], read(p)
		}
	case "colors": // one color after another, dark to bright
		key = func(p image.Point) (float64, float64) {
			c := rgba[(p.Y*w+p.X)*4:]
			r, g, b := int(c[0]), int(c[1]), int(c[2])
			luma := 299*r + 587*g + 114*b
			return float64(luma), float64(r<<16 | g<<8 | b)
		}
	default:
		return
	}

	type item struct {
		a, b float64
		p    image.Point
	}
	items := make([]item, len(points))
	for i, p := range points {
		a, b := key(p)
		items[i] = item{a, b, p}
	}
	slices.SortStableFunc(items, func(x, y item) int {
		return cmp.Or(cmp.Compare(x.a, y.a), cmp.Compare(x.b, y.b))
	})
	for i, it := range items {
		points[i] = it.p
	}
}
