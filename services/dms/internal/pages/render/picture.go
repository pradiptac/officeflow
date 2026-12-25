package render

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/draw"
	_ "image/gif" // formats that image.Decode knows
	_ "image/jpeg"
	_ "image/png"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // as above

	"github.com/pradiptac/officeflow/services/dms/internal/pages"
)

const mostPixels = 50_000_000 // of a picture; decoded, they take up to eight bytes each

// picture is a file with a single picture. Of a moving one it shows the first.
type picture struct{ content []byte }

func openPicture(content []byte) (picture, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(content))
	switch {
	case err != nil || config.Width < 1 || config.Height < 1:
		return picture{}, unusable(pages.ProblemUnread)
	case config.Width > mostPixels/config.Height:
		return picture{}, unusable(pages.ProblemSize)
	}
	return picture{content}, nil
}

func (p picture) count() int { return 1 }
func (p picture) close()     {}

func (p picture) draw(ctx context.Context, _ int) (image.Image, error) {
	from, format, err := image.Decode(bytes.NewReader(p.content))
	if err != nil {
		return nil, unusable(pages.ProblemUnread)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	b := from.Bounds()
	scale := min(1, float64(pages.Longest)/float64(max(b.Dx(), b.Dy())))
	out := image.NewRGBA(image.Rect(0, 0, max(int(float64(b.Dx())*scale), 1), max(int(float64(b.Dy())*scale), 1)))
	draw.Draw(out, out.Rect, image.White, image.Point{}, draw.Src) // behind transparent parts
	xdraw.CatmullRom.Scale(out, out.Rect, from, b, xdraw.Over, nil)
	if format == "jpeg" {
		return turned(out, orientation(p.content)), nil
	}
	return out, nil
}

// orientation finds the note of a camera about how the picture must be turned (EXIF tag 274),
// from 1 to 8. Browsers follow it too.
func orientation(jpeg []byte) int {
	for at := 2; at+4 <= len(jpeg) && jpeg[at] == 0xFF; {
		kind, size := jpeg[at+1], int(binary.BigEndian.Uint16(jpeg[at+2:]))
		end := at + 2 + size
		if kind == 0xDA || size < 2 || end > len(jpeg) { // the picture itself begins
			return 1
		}
		if part := jpeg[at+4 : end]; kind == 0xE1 && bytes.HasPrefix(part, []byte("Exif\x00\x00")) {
			return tag274(part[6:])
		}
		at = end
	}
	return 1
}

func tag274(tiff []byte) int {
	if len(tiff) < 8 {
		return 1
	}
	var order binary.ByteOrder = binary.BigEndian
	if tiff[0] == 'I' {
		order = binary.LittleEndian
	}
	at := int64(order.Uint32(tiff[4:]))
	if at+2 > int64(len(tiff)) {
		return 1
	}
	entries := tiff[at+2:]
	for range order.Uint16(tiff[at:]) {
		if len(entries) < 12 {
			return 1
		}
		if order.Uint16(entries) == 274 {
			if v := int(order.Uint16(entries[8:])); v >= 1 && v <= 8 {
				return v
			}
			return 1
		}
		entries = entries[12:]
	}
	return 1
}

// turned returns the picture as it must be seen.
func turned(from *image.RGBA, orientation int) *image.RGBA {
	if orientation == 1 {
		return from
	}
	w, h := from.Rect.Dx(), from.Rect.Dy()
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	if orientation > 4 {
		out = image.NewRGBA(image.Rect(0, 0, h, w))
	}
	for y := range h {
		for x := range w {
			toX, toY := x, y
			switch orientation {
			case 2:
				toX = w - 1 - x
			case 3:
				toX, toY = w-1-x, h-1-y
			case 4:
				toY = h - 1 - y
			case 5:
				toX, toY = y, x
			case 6:
				toX, toY = h-1-y, x
			case 7:
				toX, toY = h-1-y, w-1-x
			case 8:
				toX, toY = y, w-1-x
			}
			copy(out.Pix[out.PixOffset(toX, toY):][:4], from.Pix[from.PixOffset(x, y):][:4])
		}
	}
	return out
}
