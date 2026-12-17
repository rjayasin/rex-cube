package main

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"io"
	"testing"
)

func TestDeflate(t *testing.T) {
	for _, n := range []int{1, 7, 100000} {
		pix := bytes.Repeat([]byte{1, 2, 3}, n)
		r, err := zlib.NewReader(bytes.NewReader(deflate(pix)))
		if err != nil {
			t.Fatal(err)
		}
		if got, err := io.ReadAll(r); err != nil || !bytes.Equal(got, pix) {
			t.Errorf("%d bytes came back as %d: %v", len(pix), len(got), err)
		}
	}
}

func BenchmarkFrame(b *testing.B) {
	p := testPose(b)
	ms, _ := ParseMoves("R")
	p.Move, p.Progress = &ms[0], 0.4
	for _, n := range []int{640, 900, 1400} {
		b.Run(fmt.Sprint("render", n), func(b *testing.B) {
			for b.Loop() {
				p.Render(n, n)
			}
		})
		pix := p.Render(n, n)
		b.Run(fmt.Sprint("deflate", n), func(b *testing.B) {
			size := 0
			for b.Loop() {
				size = len(deflate(pix))
			}
			b.ReportMetric(float64(size)/1024, "KB")
		})
	}
}
