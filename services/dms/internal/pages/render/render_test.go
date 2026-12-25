package render

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/pradiptac/officeflow/services/dms/internal/pages"
	"github.com/pradiptac/officeflow/services/dms/internal/pages/render/pdftest"
)

func like(got color.Color, want color.RGBA) bool {
	r, g, b, _ := got.RGBA()
	near := func(a uint32, b uint8) bool { return max(int(a>>8), int(b))-min(int(a>>8), int(b)) < 30 }
	return near(r, want.R) && near(g, want.G) && near(b, want.B)
}

var (
	red, green, blue = color.RGBA{255, 0, 0, 255}, color.RGBA{0, 255, 0, 255}, color.RGBA{0, 0, 255, 255}
	white, black     = color.RGBA{255, 255, 255, 255}, color.RGBA{0, 0, 0, 255}
)

func TestPDF(t *testing.T) {
	w := &Worker{engine: engine{atOnce: 1}}
	defer w.engine.close()
	open := func(content []byte) (document, error) { return w.open(t.Context(), "application/pdf", content) }

	d, err := open(pdftest.Document(pdftest.Red, pdftest.Green, pdftest.Blue))
	if err != nil || d.count() != 3 {
		t.Fatal(err)
	}
	for i, want := range []color.RGBA{red, green, blue} {
		p, err := d.draw(t.Context(), i+1)
		if err != nil {
			t.Fatal(err)
		}
		if b := p.Bounds(); b.Dy() != pages.Longest || b.Dx() < 1400 || b.Dx() > 1420 || !like(p.At(700, 1000), want) {
			t.Errorf("page %d: %v %v", i+1, b, p.At(700, 1000))
		}
	}
	if _, err := d.draw(t.Context(), 4); err == nil {
		t.Error("a page that does not exist")
	}
	d.close()

	for name, size := range map[string][2]int{"wide": {14400, 200}, "small": {40, 30}, "tall": {10, 14400}} {
		d, err := open(pdftest.Size(size[0], size[1]))
		if err != nil {
			t.Fatal(err)
		}
		p, err := d.draw(t.Context(), 1)
		if err != nil {
			t.Fatal(name, err)
		}
		b := p.Bounds()
		if max(b.Dx(), b.Dy()) > pages.Longest || min(b.Dx(), b.Dy()) < 1 {
			t.Errorf("%s: %v", name, b)
		}
		if at := func(x, y int) color.Color { return p.At(b.Dx()*x/4, b.Dy()*y/4) }; name != "tall" && (!like(at(1, 3), black) || !like(at(1, 1), white) || !like(at(3, 1), green)) {
			t.Errorf("%s: black %v, white %v, green note %v", name, at(1, 3), at(1, 1), at(3, 1))
		}
		d.close()
	}

	for name, want := range map[string]string{"locked": pages.ProblemPassword, "broken": pages.ProblemUnread} {
		content, err := os.ReadFile("../../texts/testdata/" + name + ".pdf") //nolint:gosec // our own files
		if err != nil {
			t.Fatal(err)
		}
		var problem unusable
		if _, err := open(content); !errors.As(err, &problem) || string(problem) != want {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := open([]byte("no PDF")); err == nil {
		t.Error("something else was opened")
	}
}

// The box is thrown away, so the next file is not affected. There is only one place for a box:
// one that stays open would block everything.
func TestPDFThatNeverEnds(t *testing.T) {
	w := &Worker{engine: engine{atOnce: 1}}
	defer w.engine.close()
	// One wants all memory, the other one only time.
	for _, content := range [][]byte{pdftest.Bomb(), pdftest.Slow()} {
		d, err := w.open(t.Context(), "application/pdf", content)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		began := time.Now()
		if _, err := d.draw(ctx, 1); err == nil || time.Since(began) > 10*time.Second {
			t.Errorf("after %s: %v", time.Since(began), err)
		}
		cancel()
		d.close()
	}
	d, err := w.open(t.Context(), "application/pdf", pdftest.Document(pdftest.Red))
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	if p, err := d.draw(t.Context(), 1); err != nil || !like(p.At(9, 9), red) {
		t.Error(err)
	}
}

// field is a picture whose left upper corner is red, and the right upper one green.
func field(w, h int) *image.NRGBA {
	p := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.NRGBA{0, 0, 255, 255}
			if y < h/2 && x < w/2 {
				c = color.NRGBA{255, 0, 0, 255}
			} else if y < h/2 {
				c = color.NRGBA{0, 255, 0, 255}
			}
			p.SetNRGBA(x, y, c)
		}
	}
	return p
}

func drawn(t *testing.T, mediaType string, content []byte) image.Image {
	t.Helper()
	d, err := (&Worker{}).open(t.Context(), mediaType, content)
	if err != nil || d.count() != 1 {
		t.Fatal(err)
	}
	p, err := d.draw(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func corners(p image.Image) string {
	b, names := p.Bounds(), map[color.RGBA]string{red: "red", green: "green", blue: "blue", white: "white"}
	var out []string
	for _, at := range [][2]int{{1, 1}, {3, 1}, {1, 3}, {3, 3}} {
		for c, name := range names {
			if like(p.At(b.Dx()*at[0]/4, b.Dy()*at[1]/4), c) {
				out = append(out, name)
			}
		}
	}
	return strings.Join(out, " ")
}

func TestPictures(t *testing.T) {
	var small, large, glass, moving bytes.Buffer
	_ = png.Encode(&small, field(40, 20))
	_ = png.Encode(&large, field(4000, 1000))
	_ = png.Encode(&glass, image.NewNRGBA(image.Rect(0, 0, 40, 20)))
	frame := func(c color.Color) *image.Paletted {
		return image.NewPaletted(image.Rect(0, 0, 8, 8), color.Palette{c})
	}
	_ = gif.EncodeAll(&moving, &gif.GIF{Image: []*image.Paletted{frame(red), frame(blue)}, Delay: []int{1, 1}})
	for name, test := range map[string]struct {
		content []byte
		size    image.Point
		corners string
	}{
		"small":       {small.Bytes(), image.Pt(40, 20), "red green blue blue"},
		"large":       {large.Bytes(), image.Pt(2000, 500), "red green blue blue"},
		"transparent": {glass.Bytes(), image.Pt(40, 20), "white white white white"},
		"moving":      {moving.Bytes(), image.Pt(8, 8), "red red red red"},
	} {
		if p := drawn(t, "image/png", test.content); p.Bounds().Size() != test.size || corners(p) != test.corners {
			t.Errorf("%s: %v %s", name, p.Bounds(), corners(p))
		}
	}

	// A picture that says it has a billion points must not take the memory for them.
	huge := bytes.Clone(small.Bytes())
	binary.BigEndian.PutUint32(huge[16:], 40000)
	binary.BigEndian.PutUint32(huge[20:], 25000)
	if d, err := openPicture(huge); err == nil {
		t.Errorf("huge: %v", d.count())
	}
	big := new(bytes.Buffer)
	_ = png.Encode(big, image.NewGray(image.Rect(0, 0, mostPixels/1000+1, 1000)))
	var problem unusable
	if _, err := openPicture(big.Bytes()); !errors.As(err, &problem) || string(problem) != pages.ProblemSize {
		t.Errorf("too large: %v", err)
	}
	half := small.Bytes()[:small.Len()/2]
	if d, err := openPicture(half); err == nil {
		if _, err = d.draw(t.Context(), 1); !errors.As(err, &problem) || string(problem) != pages.ProblemUnread {
			t.Errorf("half a picture: %v", err)
		}
	}
	if _, err := openPicture([]byte("<svg/>")); !errors.As(err, &problem) || string(problem) != pages.ProblemUnread {
		t.Errorf("not a picture: %v", err)
	}
}

// photo is a JPEG file with a note about its orientation.
func photo(order binary.AppendByteOrder, orientation uint16) []byte {
	var file bytes.Buffer
	_ = jpeg.Encode(&file, field(80, 40), &jpeg.Options{Quality: 95})
	tiff := order.AppendUint32(order.AppendUint16(map[bool][]byte{true: []byte("MM"), false: []byte("II")}[order == binary.BigEndian], 42), 8)
	tiff = order.AppendUint16(tiff, 2)
	for _, tag := range []uint16{256, 274} { // another one first
		tiff = order.AppendUint16(order.AppendUint16(order.AppendUint32(order.AppendUint16(order.AppendUint16(tiff, tag), 3), 1), orientation), 0)
	}
	part := append([]byte("Exif\x00\x00"), order.AppendUint32(tiff, 0)...)
	other := []byte{0xFF, 0xE0, 0, 4, 'J', 'F'}
	out := append([]byte{0xFF, 0xD8}, other...)
	out = append(binary.BigEndian.AppendUint16(append(out, 0xFF, 0xE1), uint16(len(part)+2)), part...) //nolint:gosec // it is short
	return append(out, file.Bytes()[2:]...)
}

func TestPhotosAreTurned(t *testing.T) {
	for i, want := range []string{"red green blue blue", "red green blue blue", "green red blue blue", "blue blue green red", "blue blue red green",
		"red blue green blue", "blue red blue green", "blue green blue red", "green blue red blue", "red green blue blue"} {
		for _, order := range []binary.AppendByteOrder{binary.BigEndian, binary.LittleEndian} {
			p := drawn(t, "image/jpeg", photo(order, uint16(i)))
			size := image.Pt(80, 40)
			if i >= 5 && i <= 8 {
				size = image.Pt(40, 80)
			}
			if got := corners(p); got != want || p.Bounds().Size() != size {
				t.Errorf("orientation %d, %v: %s, %v", i, order, got, p.Bounds())
			}
		}
	}
	whole := photo(binary.BigEndian, 6)
	for n := range 80 { // cut or damaged anywhere, it is just not turned
		_ = orientation(whole[:n])
		damaged := bytes.Clone(whole)
		damaged[n] = 0xFF
		_ = orientation(damaged)
	}
}
