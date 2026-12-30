package main

import (
	"bufio"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

func (s *sender) dial() (net.Conn, error) {
	conn, err := net.DialTimeout("tcp", *s.target.Load(), 5*time.Second)
	if err == nil {
		conn.SetDeadline(time.Now().Add(20 * time.Second))
	}
	return conn, err
}

func (s *sender) screenSize() (w, h int, err error) {
	conn, err := s.dial()
	if err != nil {
		return
	}
	defer conn.Close()
	if _, err = io.WriteString(conn, "SIZE\n"); err != nil {
		return
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		return
	}
	if _, err = fmt.Sscanf(line, "SIZE %d %d", &w, &h); err != nil {
		return
	}
	if w <= 0 || h <= 0 || w > 8192 || h > 8192 {
		return 0, 0, fmt.Errorf("implausible size %dx%d", w, h)
	}
	s.mu.Lock()
	s.screen.X, s.screen.Y = w, h
	s.mu.Unlock()
	return
}

// readers is the number of parallel connections used to read the wall.
const readers = 4

// snapshot reads every step-th pixel of the wall with pipelined PX queries,
// split into horizontal bands.
func (s *sender) snapshot(step int) (rgb []byte, w, h int, err error) {
	sw, sh, err := s.screenSize()
	if err != nil {
		return
	}
	w, h = (sw+step-1)/step, (sh+step-1)/step
	rgb = make([]byte, w*h*3)

	var wg sync.WaitGroup
	var errs [readers]error
	for i := range readers {
		from, to := i*h/readers, (i+1)*h/readers
		wg.Go(func() { errs[i] = s.readRows(rgb[from*w*3:to*w*3], w, from, to, step) })
	}
	wg.Wait()
	return rgb, w, h, errors.Join(errs[:]...)
}

// readRows fills rgb with the rows from..to of the reduced picture.
func (s *sender) readRows(rgb []byte, w, from, to, step int) error {
	conn, err := s.dial()
	if err != nil {
		return err
	}
	defer conn.Close()

	// Ask while reading, otherwise both sides block on full buffers.
	go func() {
		out := bufio.NewWriterSize(conn, 16<<10)
		for y := from; y < to; y++ {
			for x := range w {
				fmt.Fprintf(out, "PX %d %d\n", x*step, y*step)
			}
		}
		out.Flush()
	}()

	in := bufio.NewScanner(conn)
	for i := 0; i < len(rgb); i += 3 {
		if !in.Scan() {
			return fmt.Errorf("wall read ended early: %v", in.Err())
		}
		fields := strings.Fields(in.Text()) // PX x y rrggbb
		var c []byte
		if len(fields) == 4 {
			c, _ = hex.DecodeString(fields[3])
		}
		if len(c) < 3 {
			return fmt.Errorf("unexpected answer %q", in.Text())
		}
		copy(rgb[i:], c[:3])
	}
	return nil
}
