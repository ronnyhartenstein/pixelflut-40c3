package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"image"
	"math"
	"math/rand/v2"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

const (
	maxConns  = 64
	pieceSize = 4 << 10 // bytes sent between two OFFSET updates
	// The buffer is how many KB a connection may send before the server has
	// confirmed them. Small means little arrives after a stop, large helps
	// throughput on slow round trips.
	defaultBuffer = 16
	maxBuffer     = 4096
	defaultHop    = 2 // seconds
)

// picture is the uploaded source: one or more RGBA frames.
type picture struct {
	rgba   []byte
	w, h   int
	delays []int // milliseconds per frame
	order  string
}

// config is what the UI can change at any time.
type config struct {
	X       int    `json:"x"`
	Y       int    `json:"y"`
	Conns   int    `json:"conns"`
	Motion  string `json:"motion"`
	Speed   int    `json:"speed"` // pixels per second
	Running bool   `json:"running"`
	// Limit caps the upload of all connections together in Mbit/s, 0 is unlimited.
	Limit  float64 `json:"limit"`
	Buffer int     `json:"buffer"` // unconfirmed KB per connection
	Hop    float64 `json:"hop"`    // seconds between two jumps
	// Front lets all connections work on the same spot of the pixel list
	// instead of each on its own share.
	Front bool `json:"front"`
}

// scene holds the prepared commands. Coordinates are relative to crop.Min.
type scene struct {
	frames [][]byte
	pixels []int // PX commands per frame
	delays []int
	total  int // duration of one animation cycle in ms
	crop   image.Rectangle
}

type sender struct {
	target atomic.Pointer[string] // host:port of the Pixelflut server

	mu      sync.Mutex // guards pic, workers, screen
	pic     *picture
	workers []context.CancelFunc
	screen  image.Point

	pace     sync.Mutex // guards nextSend
	nextSend time.Time

	cfg   atomic.Pointer[config]
	scene atomic.Pointer[scene]
	start time.Time

	bytes, pixels atomic.Int64
	active        atomic.Int32
	inFlight      atomic.Int64 // bytes the server has not confirmed yet
	lastErr       atomic.Value
}

func newSender(target string) *sender {
	s := &sender{screen: image.Pt(1280, 720), start: time.Now()}
	s.target.Store(&target)
	s.cfg.Store(&config{Conns: maxConns, Limit: 1, Buffer: defaultBuffer, Hop: defaultHop})
	s.lastErr.Store("")
	return s
}

// visible returns the part of the picture that needs to be sent. A moving
// picture stays on screen; a resting one may hang over the left or top edge,
// which OFFSET cannot express, so that part is cut off.
func visible(p *picture, c *config, screen image.Point) image.Rectangle {
	r := image.Rect(0, 0, p.w, p.h)
	if c.Motion != "" {
		return r.Intersect(image.Rectangle{Max: screen})
	}
	return r.Intersect(image.Rectangle{Max: screen}.Sub(image.Pt(c.X, c.Y)))
}

const hexDigits = "0123456789abcdef"

func appendHex(b []byte, v byte) []byte {
	return append(b, hexDigits[v>>4], hexDigits[v&15])
}

func encode(p *picture, crop image.Rectangle) *scene {
	// The pixel order is shared by all frames.
	points := make([]image.Point, 0, crop.Dx()*crop.Dy())
	for y := crop.Min.Y; y < crop.Max.Y; y++ {
		for x := crop.Min.X; x < crop.Max.X; x++ {
			points = append(points, image.Pt(x, y))
		}
	}
	arrange(points, p.order, crop, p.rgba, p.w)

	sc := &scene{crop: crop, delays: p.delays}
	for f, delay := range p.delays {
		frame := p.rgba[f*p.w*p.h*4:]
		var buf []byte
		count := 0
		for _, q := range points {
			c := frame[(q.Y*p.w+q.X)*4:]
			if c[3] < 128 {
				continue
			}
			buf = append(buf, "PX "...)
			buf = strconv.AppendInt(buf, int64(q.X-crop.Min.X), 10)
			buf = append(buf, ' ')
			buf = strconv.AppendInt(buf, int64(q.Y-crop.Min.Y), 10)
			buf = append(buf, ' ')
			buf = appendHex(buf, c[0])
			if c[0] != c[1] || c[1] != c[2] { // gray has a short form
				buf = appendHex(appendHex(buf, c[1]), c[2])
			}
			buf = append(buf, '\n')
			count++
		}
		sc.frames = append(sc.frames, buf)
		sc.pixels = append(sc.pixels, count)
		sc.total += delay
	}
	return sc
}

// frameAt returns the index of the animation frame shown at time ms.
func (sc *scene) frameAt(ms int) int {
	ms %= sc.total
	for i, d := range sc.delays {
		if ms < d {
			return i
		}
		ms -= d
	}
	return 0
}

// bounce folds a steadily growing distance into the range 0..limit.
func bounce(d, limit int) int {
	if limit <= 0 {
		return 0
	}
	d %= 2 * limit
	if d > limit {
		return 2*limit - d
	}
	return d
}

// position is the screen position of the cropped picture at time t.
func position(c *config, sc *scene, screen image.Point, t time.Duration) image.Point {
	free := screen.Sub(sc.crop.Size())
	dist := t.Seconds() * float64(c.Speed)
	p := image.Pt(c.X, c.Y)
	switch c.Motion {
	case "bounce":
		return image.Pt(bounce(c.X+int(dist), free.X), bounce(c.Y+int(dist*0.73), free.Y))
	case "circle":
		const radius = 120
		a := dist / radius
		p = p.Add(image.Pt(int(radius*math.Cos(a)), int(radius*math.Sin(a))))
	case "shake":
		p = p.Add(image.Pt(rand.IntN(31)-15, rand.IntN(31)-15))
	case "jump":
		// A new pseudo-random place every Hop seconds, same for all workers.
		r := rand.New(rand.NewPCG(uint64(t.Seconds()/c.Hop), 1))
		return image.Pt(r.IntN(max(free.X, 0)+1), r.IntN(max(free.Y, 0)+1))
	default:
		return p.Add(sc.crop.Min)
	}
	return image.Pt(max(0, min(p.X, free.X)), max(0, min(p.Y, free.Y)))
}

// cut returns where part i of n of buf starts, aligned to whole lines.
func cut(buf []byte, i, n int) int {
	at := i * len(buf) / n
	if at == 0 || at >= len(buf) {
		return at
	}
	return at + bytes.IndexByte(buf[at-1:], '\n')
}

// throttle reserves a time slot for n bytes and waits for it.
func (s *sender) throttle(ctx context.Context, n int) {
	limit := s.cfg.Load().Limit
	if limit <= 0 {
		return
	}
	s.pace.Lock()
	at := s.nextSend
	if now := time.Now(); at.Before(now) {
		at = now
	}
	s.nextSend = at.Add(time.Duration(float64(n*8) / (limit * 1e6) * float64(time.Second)))
	s.pace.Unlock()

	select {
	case <-ctx.Done():
	case <-time.After(time.Until(at)):
	}
}

// setTarget switches to another server. Sending stops, so that nothing gets
// painted onto a different wall without being asked for.
func (s *sender) setTarget(target string) error {
	host, port, err := net.SplitHostPort(target)
	if n, _ := strconv.Atoi(port); err != nil || host == "" || n < 1 || n > 65535 {
		return fmt.Errorf("address must look like host:port, got %q", target)
	}
	c := *s.cfg.Load()
	c.Running = false
	s.configure(c)
	s.target.Store(&target)
	s.lastErr.Store("")
	return nil
}

func (s *sender) setImage(p *picture) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pic = p
	s.scene.Store(encode(p, visible(p, s.cfg.Load(), s.screen)))
}

func (s *sender) configure(c config) {
	c.Conns = max(1, min(c.Conns, maxConns))
	c.Speed = max(0, min(c.Speed, 2000))
	if c.Hop == 0 {
		c.Hop = defaultHop
	}
	c.Hop = max(0.2, min(c.Hop, 600))
	if c.Buffer == 0 {
		c.Buffer = defaultBuffer
	}
	c.Buffer = max(4, min(c.Buffer, maxBuffer))

	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.cfg.Swap(&c)
	if s.pic != nil {
		// Only re-encode if a different part of the picture became visible.
		if crop := visible(s.pic, &c, s.screen); crop != s.scene.Load().crop {
			s.scene.Store(encode(s.pic, crop))
		}
	}

	want := 0
	if c.Running && s.pic != nil {
		want = c.Conns
	}
	if len(s.workers) == 0 && want > 0 {
		s.lastErr.Store("")
	}
	// Forget slots reserved under an earlier limit or run.
	if want == 0 || c.Limit != old.Limit {
		s.pace.Lock()
		s.nextSend = time.Time{}
		s.pace.Unlock()
	}
	for len(s.workers) > want {
		s.workers[len(s.workers)-1]()
		s.workers = s.workers[:len(s.workers)-1]
	}
	for len(s.workers) < want {
		ctx, cancel := context.WithCancel(context.Background())
		go s.work(ctx, len(s.workers), s.screen)
		s.workers = append(s.workers, cancel)
	}
}

// work keeps one connection open and repaints its share of the picture.
func (s *sender) work(ctx context.Context, id int, screen image.Point) {
	dialer := net.Dialer{Timeout: 5 * time.Second}
	for ctx.Err() == nil {
		conn, err := dialer.DialContext(ctx, "tcp", *s.target.Load())
		if err == nil {
			s.active.Add(1)
			tcp := conn.(*net.TCPConn)
			// Discard unsent data on close instead of delivering it later.
			tcp.SetLinger(0)
			// Closing unblocks a pending read or write.
			unhook := context.AfterFunc(ctx, func() { tcp.Close() })
			err = s.paint(ctx, tcp, id, screen)
			unhook()
			conn.Close()
			s.active.Add(-1)
		}
		if ctx.Err() == nil && err != nil {
			s.lastErr.Store(err.Error())
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
		}
	}
}

func (s *sender) paint(ctx context.Context, conn *net.TCPConn, id int, screen image.Point) error {
	var out []byte
	// Every write ends with a SIZE query. Its answer proves that the server
	// got everything before it, even across proxies which buffer on their own
	// (Docker Desktop does).
	var unconfirmed []int
	pending := 0
	answers := bufio.NewReader(conn)
	defer func() { s.inFlight.Add(int64(-pending)) }()
	for next := 0; ctx.Err() == nil; next++ {
		c, sc := s.cfg.Load(), s.scene.Load()
		t := time.Since(s.start)
		f := sc.frameAt(int(t.Milliseconds()))
		buf := sc.frames[f]

		// This worker owns segment id of Conns, sent piece by piece.
		n := max(c.Conns, id+1)
		from, to := cut(buf, id, n), cut(buf, id+1, n)
		if from == to {
			time.Sleep(20 * time.Millisecond)
			continue
		}
		seg := buf[from:to]
		pieces := (len(seg) + pieceSize - 1) / pieceSize
		i := next % pieces
		// With a common front, the connections take turns piece by piece.
		if total := (len(buf) + pieceSize - 1) / pieceSize; c.Front && total >= n {
			seg, pieces = buf, total
			i = id + n*(next%((total-id+n-1)/n))
		}
		part := seg[cut(seg, i, pieces):cut(seg, i+1, pieces)]

		s.throttle(ctx, len(part))
		if ctx.Err() != nil {
			break
		}
		// Look again, waiting for the slot may have taken a while.
		p := position(s.cfg.Load(), sc, screen, time.Since(s.start))
		out = append(out[:0], "OFFSET "...)
		out = strconv.AppendInt(out, int64(max(p.X, 0)), 10)
		out = append(out, ' ')
		out = strconv.AppendInt(out, int64(max(p.Y, 0)), 10)
		out = append(out, '\n')
		out = append(out, part...)
		out = append(out, "SIZE\n"...)

		conn.SetDeadline(time.Now().Add(30 * time.Second))
		written, err := conn.Write(out)
		s.bytes.Add(int64(written))
		if err != nil {
			return err
		}
		s.pixels.Add(int64(len(part)) * int64(sc.pixels[f]) / int64(len(buf)))

		unconfirmed = append(unconfirmed, written)
		pending += written
		s.inFlight.Add(int64(written))
		for len(unconfirmed) > 0 && pending >= c.Buffer<<10 {
			if _, err := answers.ReadSlice('\n'); err != nil {
				return err
			}
			pending -= unconfirmed[0]
			s.inFlight.Add(int64(-unconfirmed[0]))
			unconfirmed = unconfirmed[1:]
		}
	}
	return nil
}

type status struct {
	Running bool   `json:"running"`
	Active  int32  `json:"active"`
	Bytes   int64  `json:"bytes"`
	Pixels  int64  `json:"pixels"`
	Frame   int    `json:"framePixels"`
	X       int    `json:"x"`
	Y       int    `json:"y"`
	Error   string `json:"error"`
	Config  config `json:"config"`
	Queued  int    `json:"queued"` // bytes not confirmed by the server
}

func (s *sender) status() status {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := status{
		Running: len(s.workers) > 0,
		Active:  s.active.Load(),
		Bytes:   s.bytes.Load(),
		Pixels:  s.pixels.Load(),
		Error:   s.lastErr.Load().(string),
		Queued:  int(s.inFlight.Load()),
		Config:  *s.cfg.Load(),
	}
	// An old connection error is moot once all connections are up again.
	if st.Running && int(st.Active) == len(s.workers) {
		st.Error = ""
	}
	if sc := s.scene.Load(); sc != nil {
		p := position(s.cfg.Load(), sc, s.screen, time.Since(s.start))
		st.Frame, st.X, st.Y = sc.pixels[0], p.X-sc.crop.Min.X, p.Y-sc.crop.Min.Y
	}
	return st
}
