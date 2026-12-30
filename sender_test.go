package main

import (
	"bytes"
	"image"
	"testing"
	"time"
)

func TestEncodeSkipsTransparentAndShortensGray(t *testing.T) {
	p := &picture{w: 2, h: 2, delays: []int{100}, order: "lines", rgba: []byte{
		255, 0, 0, 255, 0, 0, 0, 0,
		7, 7, 7, 255, 0, 0, 255, 255,
	}}
	got := string(encode(p, image.Rect(0, 0, 2, 2)).frames[0])
	want := "PX 0 0 ff0000\nPX 0 1 07\nPX 1 1 0000ff\n"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestCutKeepsWholeLines(t *testing.T) {
	buf := []byte("PX 1 1 00\nPX 22 22 ff0000\nPX 3 3 01\n")
	for n := 1; n <= 8; n++ {
		var joined []byte
		for i := range n {
			part := buf[cut(buf, i, n):cut(buf, i+1, n)]
			if len(part) > 0 && (part[len(part)-1] != '\n' || !bytes.HasPrefix(part, []byte("PX "))) {
				t.Fatalf("n=%d i=%d broken part %q", n, i, part)
			}
			joined = append(joined, part...)
		}
		if !bytes.Equal(joined, buf) {
			t.Fatalf("n=%d lost data: %q", n, joined)
		}
	}
}

func TestJumpStaysForHopSeconds(t *testing.T) {
	sc := &scene{crop: image.Rect(0, 0, 10, 10)}
	c := &config{Motion: "jump", Hop: 5}
	at := func(d time.Duration) image.Point { return position(c, sc, image.Pt(1280, 720), d) }
	if at(0) != at(4900*time.Millisecond) {
		t.Fatal("jumped too early")
	}
	if at(0) == at(5100*time.Millisecond) {
		t.Fatal("did not jump")
	}
}

func TestVisibleCutsOverhang(t *testing.T) {
	p := &picture{w: 100, h: 100}
	got := visible(p, &config{X: -10, Y: 700}, image.Pt(1280, 720))
	if want := image.Rect(10, 0, 100, 20); got != want {
		t.Fatalf("got %v, want %v", got, want)
	}
}
