package pages

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"math"
	"sync"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

const (
	quality   = 82
	strength  = 0.17 // of the name on the page: readable, and the page below it too
	angle     = -28 * math.Pi / 180
	mostRunes = 60 // of a name
)

var letters = sync.OnceValues(func() (*opentype.Font, error) { return opentype.Parse(gobold.TTF) })

// Mark draws who looks at a page, and when, across the whole picture. It becomes a part of the
// picture, so it cannot be switched off in the browser. Every line is dark with a light edge,
// so it can be seen on every background.
func Mark(picture []byte, who string, now time.Time) ([]byte, error) {
	config, err := jpeg.DecodeConfig(bytes.NewReader(picture))
	if err != nil {
		return nil, err
	}
	if config.Width > Longest || config.Height > Longest {
		return nil, errors.New("the picture is too large")
	}
	page, err := jpeg.Decode(bytes.NewReader(picture))
	if err != nil {
		return nil, err
	}
	b := page.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(out, out.Rect, page, b.Min, draw.Src)
	if name := []rune(who); len(name) > mostRunes {
		who = string(name[:mostRunes]) + "..."
	}
	pattern, err := newPattern(who+"   "+now.UTC().Format("2006-01-02 15:04")+" UTC", max(float64(max(b.Dx(), b.Dy()))/58, 9))
	if err != nil {
		return nil, err
	}
	pattern.over(out)
	var file bytes.Buffer
	err = jpeg.Encode(&file, out, &jpeg.Options{Quality: quality})
	return file.Bytes(), err
}

// pattern is one line of text with the space around it: above zero it makes the page lighter,
// below zero darker.
type pattern struct {
	width, height int
	change        []float32
}

func newPattern(line string, size float64) (*pattern, error) {
	f, err := letters()
	if err != nil {
		return nil, err
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		return nil, err
	}
	defer func() { _ = face.Close() }()
	runes := []rune(line)
	for i, r := range runes {
		if n, err := f.GlyphIndex(nil, r); err != nil || n == 0 {
			runes[i] = '?'
		}
	}
	line = string(runes)
	p := &pattern{width: font.MeasureString(face, line).Ceil() + int(4*size), height: int(7 * size)}
	drawn := func(shift int) *image.Alpha {
		mask := image.NewAlpha(image.Rect(0, 0, p.width, p.height))
		d := font.Drawer{Dst: mask, Src: image.NewUniform(color.Opaque), Face: face, Dot: fixed.P(int(2*size)+shift, int(3*size)+shift)}
		d.DrawString(line)
		return mask
	}
	dark, light := drawn(0), drawn(max(int(size/16), 1))
	p.change = make([]float32, p.width*p.height)
	for i := range p.change {
		p.change[i] = strength * (max(0, float32(light.Pix[i])-float32(dark.Pix[i])) - float32(dark.Pix[i])) / 255
	}
	return p, nil
}

// over repeats the pattern on the whole picture, turned, and every second line moved.
func (p *pattern) over(out *image.RGBA) {
	sin, cos := math.Sincos(angle)
	for y := range out.Rect.Dy() {
		row := out.Pix[y*out.Stride : (y+1)*out.Stride]
		for x := range out.Rect.Dx() {
			u, v := float64(x)*cos+float64(y)*sin, float64(y)*cos-float64(x)*sin
			line := int(math.Floor(v / float64(p.height)))
			u += float64(line) * float64(p.width) * 0.38
			change := p.at(u, v)
			if change == 0 {
				continue
			}
			for c := range 3 {
				old := float32(row[4*x+c])
				if change > 0 {
					old += (255 - old) * change
				} else {
					old += old * change
				}
				row[4*x+c] = uint8(old + 0.5)
			}
		}
	}
}

// at mixes the four points around a place, so that turned letters have smooth edges.
func (p *pattern) at(u, v float64) float32 {
	fu, fv := math.Floor(u), math.Floor(v)
	x, y := wrap(int(fu), p.width), wrap(int(fv), p.height)
	right, below := x+1, y+1
	if right == p.width {
		right = 0
	}
	if below == p.height {
		below = 0
	}
	a, b, c, d := p.change[y*p.width+x], p.change[y*p.width+right], p.change[below*p.width+x], p.change[below*p.width+right]
	if a == 0 && b == 0 && c == 0 && d == 0 {
		return 0
	}
	dx, dy := float32(u-fu), float32(v-fv)
	return (a*(1-dx)+b*dx)*(1-dy) + (c*(1-dx)+d*dx)*dy
}

func wrap(i, n int) int {
	if i %= n; i < 0 {
		i += n
	}
	return i
}
