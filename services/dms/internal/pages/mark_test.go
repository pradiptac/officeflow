package pages

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"strings"
	"testing"
	"time"
)

func plain(t *testing.T, w, h int, c color.Color) []byte {
	t.Helper()
	p := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(p, p.Rect, image.NewUniform(c), image.Point{}, draw.Src)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, p, nil); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

var noon = time.Date(2027, 3, 9, 13, 5, 0, 0, time.FixedZone("somewhere", 3600))

// changed is the part of a plain picture that looks different now, for each of nine fields.
func changed(t *testing.T, marked []byte, from uint8) (out [9]float64) {
	t.Helper()
	p, err := jpeg.Decode(bytes.NewReader(marked))
	if err != nil {
		t.Fatal(err)
	}
	b := p.Bounds()
	for y := range b.Dy() {
		for x := range b.Dx() {
			if v := color.GrayModel.Convert(p.At(x, y)).(color.Gray).Y; max(v, from)-min(v, from) > 20 {
				out[y*3/b.Dy()*3+x*3/b.Dx()] += 9 / float64(b.Dx()*b.Dy())
			}
		}
	}
	return out
}

func TestMark(t *testing.T) {
	for _, shade := range []uint8{0, 128, 255} { // it must be there on every page, and leave most of it readable
		marked, err := Mark(plain(t, 1414, 2000, color.Gray{shade}), "ann@acme.example", noon)
		if err != nil {
			t.Fatal(err)
		}
		for i, part := range changed(t, marked, shade) {
			if part < 0.002 || part > 0.3 {
				t.Errorf("shade %d, field %d: %.3f changed", shade, i, part)
			}
		}
	}
	page := plain(t, 700, 500, color.White)
	mark := func(who string, when time.Time) string {
		t.Helper()
		b, err := Mark(page, who, when)
		if err != nil {
			t.Fatal(err)
		}
		if c, err := jpeg.DecodeConfig(bytes.NewReader(b)); err != nil || c.Width != 700 || c.Height != 500 {
			t.Errorf("%v %v", c, err)
		}
		return string(b)
	}
	ann := mark("ann@acme.example", noon)
	if ann != mark("ann@acme.example", noon.UTC().Add(time.Second)) {
		t.Error("the time is not in UTC and minutes")
	}
	if ann == mark("bob@acme.example", noon) || ann == mark("ann@acme.example", noon.Add(time.Minute)) {
		t.Error("the picture does not tell who looks at it and when")
	}
	if mark("漢", noon) != mark("?", noon) || mark(strings.Repeat("a", 61), noon) != mark(strings.Repeat("a", 60)+"...", noon) || mark(strings.Repeat("a", 60), noon) == mark(strings.Repeat("a", 61), noon) {
		t.Error("strange or long names")
	}
	for _, bad := range [][]byte{nil, []byte("x"), page[:300], plain(t, Longest+1, 10, color.White), plain(t, 10, Longest+1, color.White)} {
		if _, err := Mark(bad, "x", noon); err == nil {
			t.Errorf("%d bytes were accepted", len(bad))
		}
	}
	if _, err := Mark(plain(t, 1, 1, color.White), "x", noon); err != nil {
		t.Error(err)
	}
}
