// icns turns the square app icon into a macOS icon: a rounded square with a soft shadow on a
// transparent canvas (the Big Sur grid: an 824 px body on 1024), written as an .icns file.
// Extra SIZE PATH pairs also write plain square PNGs of the source (for the setup page).
//
// Usage: go run ./tools/icns SRC.png OUT.icns [SIZE PATH]...
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"strconv"
)

func main() {
	if len(os.Args) < 3 || len(os.Args)%2 == 0 {
		fmt.Fprintln(os.Stderr, "usage: icns SRC.png OUT.icns [SIZE PATH]...")
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Args[2], os.Args[3:]); err != nil {
		fmt.Fprintln(os.Stderr, "icns:", err)
		os.Exit(1)
	}
}

func run(srcPath, out string, extra []string) error {
	f, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	src, err := png.Decode(f)
	f.Close()
	if err != nil {
		return err
	}
	icon := toF(macIcon(src))

	entries := []struct {
		typ  string
		size int
	}{
		{"icp4", 16}, {"icp5", 32}, {"icp6", 64}, {"ic07", 128}, {"ic08", 256}, {"ic09", 512}, {"ic10", 1024},
		{"ic11", 32}, {"ic12", 64}, {"ic13", 256}, {"ic14", 512},
	}
	var body bytes.Buffer
	for _, e := range entries {
		var p bytes.Buffer
		if err := png.Encode(&p, resize(icon, e.size).toRGBA()); err != nil {
			return err
		}
		body.WriteString(e.typ)
		_ = binary.Write(&body, binary.BigEndian, uint32(8+p.Len()))
		body.Write(p.Bytes())
	}
	var file bytes.Buffer
	file.WriteString("icns")
	_ = binary.Write(&file, binary.BigEndian, uint32(8+body.Len()))
	file.Write(body.Bytes())
	if err := os.WriteFile(out, file.Bytes(), 0o644); err != nil {
		return err
	}

	plain := toF(src)
	for i := 0; i < len(extra); i += 2 {
		size, err := strconv.Atoi(extra[i])
		if err != nil || size < 1 {
			return fmt.Errorf("bad size %q", extra[i])
		}
		var p bytes.Buffer
		if err := png.Encode(&p, resize(plain, size).toRGBA()); err != nil {
			return err
		}
		if err := os.WriteFile(extra[i+1], p.Bytes(), 0o644); err != nil {
			return err
		}
	}
	return nil
}

const (
	canvas = 1024
	bodyPx = 824
	margin = (canvas - bodyPx) / 2
	radius = 185.4 // corner radius of the macOS icon shape at 824 px
)

// inShape: is the point (body coordinates) inside the rounded square?
func inShape(x, y float64) bool {
	if x < 0 || y < 0 || x > bodyPx || y > bodyPx {
		return false
	}
	cx := math.Min(math.Max(x, radius), bodyPx-radius)
	cy := math.Min(math.Max(y, radius), bodyPx-radius)
	dx, dy := x-cx, y-cy
	return dx*dx+dy*dy <= radius*radius
}

// shapeMask is the anti-aliased shape (4x4 samples per pixel) placed at (ox, oy) on the canvas.
func shapeMask(ox, oy int) []float64 {
	m := make([]float64, canvas*canvas)
	for y := 0; y < canvas; y++ {
		for x := 0; x < canvas; x++ {
			n := 0
			for sy := 0; sy < 4; sy++ {
				for sx := 0; sx < 4; sx++ {
					if inShape(float64(x-ox)+(float64(sx)+.5)/4, float64(y-oy)+(float64(sy)+.5)/4) {
						n++
					}
				}
			}
			m[y*canvas+x] = float64(n) / 16
		}
	}
	return m
}

func boxBlur(m []float64, r int) []float64 {
	tmp := make([]float64, len(m))
	out := make([]float64, len(m))
	w := float64(2*r + 1)
	for y := 0; y < canvas; y++ {
		for x := 0; x < canvas; x++ {
			s := 0.0
			for k := -r; k <= r; k++ {
				if xx := x + k; xx >= 0 && xx < canvas {
					s += m[y*canvas+xx]
				}
			}
			tmp[y*canvas+x] = s / w
		}
	}
	for y := 0; y < canvas; y++ {
		for x := 0; x < canvas; x++ {
			s := 0.0
			for k := -r; k <= r; k++ {
				if yy := y + k; yy >= 0 && yy < canvas {
					s += tmp[yy*canvas+x]
				}
			}
			out[y*canvas+x] = s / w
		}
	}
	return out
}

func alphaImage(m []float64, scale float64) *image.Alpha {
	a := image.NewAlpha(image.Rect(0, 0, canvas, canvas))
	for i, v := range m {
		a.Pix[i] = uint8(math.Round(math.Min(1, v*scale) * 255))
	}
	return a
}

func macIcon(src image.Image) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, canvas, canvas))
	shadow := shapeMask(margin, margin+12)
	for i := 0; i < 3; i++ {
		shadow = boxBlur(shadow, 9)
	}
	draw.DrawMask(out, out.Bounds(), image.NewUniform(color.Black), image.Point{}, alphaImage(shadow, .32), image.Point{}, draw.Over)

	body := image.NewRGBA(out.Bounds())
	draw.Draw(body, image.Rect(margin, margin, margin+bodyPx, margin+bodyPx), resize(toF(src), bodyPx).toRGBA(), image.Point{}, draw.Src)
	draw.DrawMask(out, out.Bounds(), body, image.Point{}, alphaImage(shapeMask(margin, margin), 1), image.Point{}, draw.Over)
	return out
}

// fimg is premultiplied RGBA in floats, for resampling without dark fringes.
type fimg struct {
	w, h int
	p    []float64
}

func toF(img image.Image) *fimg {
	b := img.Bounds()
	f := &fimg{b.Dx(), b.Dy(), make([]float64, b.Dx()*b.Dy()*4)}
	for y := 0; y < f.h; y++ {
		for x := 0; x < f.w; x++ {
			r, g, bl, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			i := (y*f.w + x) * 4
			f.p[i], f.p[i+1], f.p[i+2], f.p[i+3] = float64(r)/65535, float64(g)/65535, float64(bl)/65535, float64(a)/65535
		}
	}
	return f
}

func (f *fimg) toRGBA() *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, f.w, f.h))
	for i, v := range f.p {
		img.Pix[i] = uint8(math.Round(math.Max(0, math.Min(1, v)) * 255))
	}
	return img
}

type tap struct {
	j int
	w float64
}

// weights: area averaging, each output pixel is the mean of the source area it covers
func weights(srcN, dstN int) [][]tap {
	scale := float64(srcN) / float64(dstN)
	out := make([][]tap, dstN)
	for i := range out {
		lo, hi := float64(i)*scale, float64(i+1)*scale
		for j := int(lo); j < srcN && float64(j) < hi; j++ {
			if ov := math.Min(hi, float64(j+1)) - math.Max(lo, float64(j)); ov > 0 {
				out[i] = append(out[i], tap{j, ov / scale})
			}
		}
	}
	return out
}

func resize(f *fimg, size int) *fimg {
	wx, wy := weights(f.w, size), weights(f.h, size)
	tmp := make([]float64, size*f.h*4)
	for y := 0; y < f.h; y++ {
		for x := 0; x < size; x++ {
			for _, c := range wx[x] {
				for k := 0; k < 4; k++ {
					tmp[(y*size+x)*4+k] += f.p[(y*f.w+c.j)*4+k] * c.w
				}
			}
		}
	}
	out := &fimg{size, size, make([]float64, size*size*4)}
	for y := 0; y < size; y++ {
		for _, c := range wy[y] {
			for x := 0; x < size; x++ {
				for k := 0; k < 4; k++ {
					out.p[(y*size+x)*4+k] += tmp[(c.j*size+x)*4+k] * c.w
				}
			}
		}
	}
	return out
}
