//go:build ignore

// make-ico builds a multi-size Windows .ico from one large square PNG.
//
//	go run scripts/make-ico.go <in.png> <out.ico>
//
// Sizes 16..128 are stored as 32-bit BMP (DIB) entries, which every Windows
// tool reads (NSIS, shortcuts, Explorer); 256 is stored as PNG, as Windows expects.
// The input is downscaled with an area average, so it only needs the standard library.
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
)

var sizes = []int{16, 20, 24, 32, 40, 48, 64, 128, 256}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: go run scripts/make-ico.go <in.png> <out.ico>")
		os.Exit(2)
	}
	f, err := os.Open(os.Args[1])
	check(err)
	src, err := png.Decode(f)
	check(err)
	f.Close()
	rgba := image.NewNRGBA(src.Bounds())
	draw.Draw(rgba, rgba.Bounds(), src, src.Bounds().Min, draw.Src)

	var entries [][]byte
	for _, s := range sizes {
		img := downscale(rgba, s)
		if s >= 256 {
			var b bytes.Buffer
			check(png.Encode(&b, img))
			entries = append(entries, b.Bytes())
		} else {
			entries = append(entries, dib(img))
		}
	}

	var out bytes.Buffer
	le := binary.LittleEndian
	binary.Write(&out, le, [3]uint16{0, 1, uint16(len(sizes))})
	off := 6 + 16*len(sizes)
	for i, s := range sizes {
		d := byte(s)
		if s >= 256 {
			d = 0
		}
		out.Write([]byte{d, d, 0, 0})
		binary.Write(&out, le, [2]uint16{1, 32})
		binary.Write(&out, le, [2]uint32{uint32(len(entries[i])), uint32(off)})
		off += len(entries[i])
	}
	for _, e := range entries {
		out.Write(e)
	}
	check(os.WriteFile(os.Args[2], out.Bytes(), 0o644))
}

// downscale resizes a square image to s×s by averaging the covered source
// area (premultiplied by alpha so transparent edges don't darken).
func downscale(src *image.NRGBA, s int) *image.NRGBA {
	n := src.Bounds().Dx()
	dst := image.NewNRGBA(image.Rect(0, 0, s, s))
	scale := float64(n) / float64(s)
	for y := 0; y < s; y++ {
		y0, y1 := float64(y)*scale, float64(y+1)*scale
		for x := 0; x < s; x++ {
			x0, x1 := float64(x)*scale, float64(x+1)*scale
			var r, g, b, a, w float64
			for sy := int(y0); sy < n && float64(sy) < y1; sy++ {
				wy := min(y1, float64(sy+1)) - max(y0, float64(sy))
				for sx := int(x0); sx < n && float64(sx) < x1; sx++ {
					wx := min(x1, float64(sx+1)) - max(x0, float64(sx))
					c := src.NRGBAAt(sx, sy)
					ww := wx * wy
					al := float64(c.A) * ww
					r += float64(c.R) * al
					g += float64(c.G) * al
					b += float64(c.B) * al
					a += al
					w += ww
				}
			}
			if a > 0 {
				i := dst.PixOffset(x, y)
				dst.Pix[i+0] = uint8(r/a + 0.5)
				dst.Pix[i+1] = uint8(g/a + 0.5)
				dst.Pix[i+2] = uint8(b/a + 0.5)
				dst.Pix[i+3] = uint8(a/w + 0.5)
			}
		}
	}
	return dst
}

// dib encodes an icon entry as BITMAPINFOHEADER + bottom-up BGRA rows + AND mask.
func dib(img *image.NRGBA) []byte {
	s := img.Bounds().Dx()
	var b bytes.Buffer
	le := binary.LittleEndian
	maskRow := ((s + 31) / 32) * 4
	binary.Write(&b, le, struct {
		Size                   uint32
		Width, Height          int32
		Planes, BitCount       uint16
		Compression, ImageSize uint32
		XPPM, YPPM             int32
		ClrUsed, ClrImportant  uint32
	}{40, int32(s), int32(2 * s), 1, 32, 0, uint32(s*s*4 + maskRow*s), 0, 0, 0, 0})
	for y := s - 1; y >= 0; y-- {
		for x := 0; x < s; x++ {
			c := img.NRGBAAt(x, y)
			b.Write([]byte{c.B, c.G, c.R, c.A})
		}
	}
	for y := s - 1; y >= 0; y-- {
		row := make([]byte, maskRow)
		for x := 0; x < s; x++ {
			if img.NRGBAAt(x, y).A == 0 {
				row[x/8] |= 0x80 >> (x % 8)
			}
		}
		b.Write(row)
	}
	return b.Bytes()
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
