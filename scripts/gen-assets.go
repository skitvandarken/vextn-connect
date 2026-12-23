//go:build ignore

// Gera assets/vextn.ico (16, 32, 48, 256 px) seguindo o Brand Book v1.0 da vextn:
// fundo Void (#0A0E0B) com cantos arredondados e marca Verde Sinal (#7ED856).
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
)

func main() {
	sizes := []int{16, 32, 48, 256}
	pngs := make([][]byte, 0, len(sizes))
	for _, sz := range sizes {
		img := renderIcon(sz)
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			panic(err)
		}
		pngs = append(pngs, buf.Bytes())
	}

	ico := encodeICO(sizes, pngs)
	targets := []string{
		filepath.Join("internal", "assets", "vextn.ico"),
		filepath.Join("winres", "vextn.ico"),
	}
	for _, dst := range targets {
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			panic(err)
		}
		if err := os.WriteFile(dst, ico, 0o644); err != nil {
			panic(err)
		}
		fmt.Printf("wrote %s (%d bytes)\n", dst, len(ico))
	}
	png256 := pngs[len(pngs)-1]
	pngDst := filepath.Join("winres", "vextn.png")
	if err := os.WriteFile(pngDst, png256, 0o644); err != nil {
		panic(err)
	}
	fmt.Printf("wrote %s (%d bytes)\n", pngDst, len(png256))
}

func renderIcon(size int) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	voidCol := color.NRGBA{R: 0x0A, G: 0x0E, B: 0x0B, A: 0xFF}
	borderCol := color.NRGBA{R: 0x1E, G: 0x2B, B: 0x22, A: 0xFF}
	verdeCol := color.NRGBA{R: 0x7E, G: 0xD8, B: 0x56, A: 0xFF}
	voltCol := color.NRGBA{R: 0xD6, G: 0xFF, B: 0x4F, A: 0xFF}

	fSize := float64(size)
	radius := fSize * 0.22
	margin := fSize * 0.04

	// Segmentos do "V" geometrico normalizados [0..1].
	ax, ay := 0.23, 0.27
	bx, by := 0.50, 0.76
	cx, cy := 0.77, 0.27
	stroke := 0.085

	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			fx := float64(x) + 0.5
			fy := float64(y) + 0.5
			if !inRoundedRect(fx, fy, margin, margin, fSize-margin, fSize-margin, radius) {
				continue
			}
			col := voidCol
			if !inRoundedRect(fx, fy, margin+fSize*0.03, margin+fSize*0.03, fSize-margin-fSize*0.03, fSize-margin-fSize*0.03, radius*0.88) {
				col = borderCol
			}
			nx := fx / fSize
			ny := fy / fSize
			d1 := distToSegment(nx, ny, ax, ay, bx, by)
			d2 := distToSegment(nx, ny, bx, by, cx, cy)
			if math.Min(d1, d2) <= stroke {
				col = verdeCol
			}
			// Ponto de sinal Volt no vertice superior direito.
			dx := nx - 0.77
			dy := ny - 0.27
			if math.Hypot(dx, dy) <= 0.075 {
				col = voltCol
			}
			img.SetNRGBA(x, y, col)
		}
	}
	return img
}

func inRoundedRect(x, y, x0, y0, x1, y1, r float64) bool {
	if x < x0 || x > x1 || y < y0 || y > y1 {
		return false
	}
	if x >= x0+r && x <= x1-r {
		return true
	}
	if y >= y0+r && y <= y1-r {
		return true
	}
	cx := x0 + r
	if x > x1-r {
		cx = x1 - r
	}
	cy := y0 + r
	if y > y1-r {
		cy = y1 - r
	}
	return math.Hypot(x-cx, y-cy) <= r
}

func distToSegment(px, py, x1, y1, x2, y2 float64) float64 {
	dx := x2 - x1
	dy := y2 - y1
	l2 := dx*dx + dy*dy
	if l2 == 0 {
		return math.Hypot(px-x1, py-y1)
	}
	t := ((px-x1)*dx + (py-y1)*dy) / l2
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	return math.Hypot(px-(x1+t*dx), py-(y1+t*dy))
}

func encodeICO(sizes []int, pngs [][]byte) []byte {
	var buf bytes.Buffer
	// ICONDIR: reserved(2)=0, type(2)=1 (icon), count(2)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(len(sizes)))

	offset := uint32(6 + 16*len(sizes))
	for i, sz := range sizes {
		bSz := byte(sz)
		if sz >= 256 {
			bSz = 0
		}
		buf.WriteByte(bSz) // width
		buf.WriteByte(bSz) // height
		buf.WriteByte(0)   // color count
		buf.WriteByte(0)   // reserved
		_ = binary.Write(&buf, binary.LittleEndian, uint16(1))            // color planes
		_ = binary.Write(&buf, binary.LittleEndian, uint16(32))           // bpp
		_ = binary.Write(&buf, binary.LittleEndian, uint32(len(pngs[i]))) // bytes in res
		_ = binary.Write(&buf, binary.LittleEndian, offset)               // image offset
		offset += uint32(len(pngs[i]))
	}
	for _, p := range pngs {
		buf.Write(p)
	}
	return buf.Bytes()
}
