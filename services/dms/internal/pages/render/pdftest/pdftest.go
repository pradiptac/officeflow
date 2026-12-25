// Package pdftest makes small PDF files for tests.
package pdftest

import (
	"bytes"
	"fmt"
	"strings"
)

// file puts numbered objects together. The first one must be the catalog.
func file(objects ...string) []byte {
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	places := make([]int, len(objects))
	for i, o := range objects {
		places[i] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	table := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, p := range places {
		fmt.Fprintf(&out, "%010d 00000 n \n", p)
	}
	fmt.Fprintf(&out, "trailer<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, table)
	return out.Bytes()
}

func stream(dictionary, content string) string {
	return fmt.Sprintf("<<%s/Length %d>>stream\n%s\nendstream", dictionary, len(content), content)
}

// Document has one page for each content. That is what a page draws: "1 0 0 rg 0 0 595 842 re f"
// makes an A4 page red, and /X calls what Bomb adds.
func Document(contents ...string) []byte {
	kids := make([]string, len(contents))
	objects := []string{"<</Type/Catalog/Pages 2 0 R>>", ""}
	for i, c := range contents {
		kids[i] = fmt.Sprintf("%d 0 R", len(objects)+1)
		objects = append(objects, fmt.Sprintf("<</Type/Page/Parent 2 0 R/MediaBox[0 0 595 842]/Resources<<>>/Contents %d 0 R>>", len(objects)+2), stream("", c))
	}
	objects[1] = fmt.Sprintf("<</Type/Pages/Kids[%s]/Count %d>>", strings.Join(kids, " "), len(kids))
	return file(objects...)
}

// Red, Green and Blue fill an A4 page.
const (
	Red   = "1 0 0 rg 0 0 595 842 re f"
	Green = "0 1 0 rg 0 0 595 842 re f"
	Blue  = "0 0 1 rg 0 0 595 842 re f"
)

// Bomb is a small file with one page that takes years and all memory to draw: every one of
// its parts calls the next one ten times.
func Bomb() []byte {
	const depth = 12
	objects := []string{"<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids[3 0 R]/Count 1>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 595 842]/Contents 4 0 R/Resources<</XObject<</X 5 0 R>>>>>>", stream("", strings.Repeat("/X Do ", 10))}
	for i := range depth {
		dictionary, content := fmt.Sprintf("/Resources<</XObject<</X %d 0 R>>>>", 6+i), strings.Repeat("/X Do ", 10)
		if i == depth-1 {
			dictionary, content = "", "0 0 500 500 re f"
		}
		objects = append(objects, stream("/Type/XObject/Subtype/Form/BBox[0 0 595 842]"+dictionary, content))
	}
	return file(objects...)
}

// Slow is a small file with one page that takes minutes to draw, but little memory: a run of
// colours over the whole page, thousands of times.
func Slow() []byte {
	return file("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids[3 0 R]/Count 1>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 595 842]/Contents 4 0 R/Resources<</Shading<</S 5 0 R>>>>>>",
		stream("", strings.Repeat("/S sh ", 5000)),
		"<</ShadingType 2/ColorSpace/DeviceRGB/Coords[0 0 595 842]/Extend[true true]/Function<</FunctionType 2/Domain[0 1]/C0[1 0 0]/C1[0 0 1]/N 1>>>>")
}

// Size is a page of any size with a black field that covers its lower left quarter, and a note
// of another kind on it: an annotation that fills the upper right quarter with green.
func Size(width, height int) []byte {
	return file("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids[3 0 R]/Count 1>>",
		fmt.Sprintf("<</Type/Page/Parent 2 0 R/MediaBox[0 0 %d %d]/Contents 4 0 R/Resources<<>>/Annots[5 0 R]>>", width, height),
		stream("", fmt.Sprintf("0 0 %d %d re f", width/2, height/2)),
		fmt.Sprintf("<</Type/Annot/Subtype/Square/F 4/Rect[%d %d %d %d]/AP<</N 6 0 R>>>>", width/2, height/2, width, height),
		stream(fmt.Sprintf("/Type/XObject/Subtype/Form/BBox[0 0 %d %d]/Resources<<>>", width/2, height/2), fmt.Sprintf("0 1 0 rg 0 0 %d %d re f", width/2, height/2)))
}
