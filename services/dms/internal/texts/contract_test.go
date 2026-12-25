//go:build contract

package texts

import (
	"archive/zip"
	"bytes"
	"cmp"
	"os"
	"strings"
	"testing"
)

// The reader that make dev starts, with the files made by testdata/make_samples.py.
func TestRealReader(t *testing.T) {
	r := NewReader(os.Getenv("DMS_READER_URL"))
	if err := r.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	read := func(t *testing.T, content []byte, languages ...string) Text {
		t.Helper()
		text, err := r.Read(t.Context(), bytes.NewReader(content), int64(len(content)), languages)
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	folder := cmp.Or(os.Getenv("TESTDATA"), "/testdata")
	for name, test := range map[string]struct {
		words   string // separated by |
		rest    Text   // without the text
		foreign bool
	}{
		"text.pdf": {words: "The marmalade contract ends in October."}, "text.txt": {words: "zeppelin|Grüße aus Köln"}, "latin1.txt": {words: "Schöne Grüße|natürlich"},
		"text.docx":  {words: "Minutes|harpsichord|Left|Invoice for seventeen lanterns", rest: Text{Recognized: true}},
		"text.xlsx":  {words: "Tambourine|42"},
		"text.eml":   {words: "Ann <ann@example.com>|bob@example.com|Delivery of the gramophone|arrives on Monday|contract.pdf|marmalade"},
		"scan.pdf":   {words: "Invoice for seventeen lanterns|Straßenlaternen", rest: Text{Recognized: true}, foreign: true},
		"scan.tif":   {words: "Invoice for seventeen lanterns", rest: Text{Recognized: true}},
		"locked.pdf": {rest: Text{Problem: ProblemPassword}}, "broken.pdf": {rest: Text{Problem: ProblemUnread}},
	} {
		t.Run(name, func(t *testing.T) {
			content, err := os.ReadFile(folder + "/" + name) //nolint:gosec // our own files
			if err != nil {
				t.Fatal(err)
			}
			languages := []string{"eng"}
			if test.foreign {
				languages = []string{"deu", "eng"}
			}
			got := read(t, content, languages...)
			for _, words := range strings.Split(test.words, "|") {
				if !strings.Contains(got.Text, words) {
					t.Errorf("%q is missing in %q", words, got.Text)
				}
			}
			if got.Text = ""; got != test.rest {
				t.Errorf("%+v", got)
			}
		})
	}

	t.Run("languages", func(t *testing.T) {
		content, err := os.ReadFile(folder + "/scan.tif") //nolint:gosec // our own file
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < len(Languages); i += Most { // an unknown one would be a problem
			var languages []string
			for _, l := range Languages[i:min(i+Most, len(Languages))] {
				languages = append(languages, l.Code)
			}
			if got := read(t, content, languages...); got.Problem != "" || !got.Recognized {
				t.Errorf("%v: %+v", languages, got)
			}
		}
		if got := read(t, content, "xxx"); got.Problem == "" && strings.Contains(got.Text, "Invoice") {
			t.Error("this test does not notice an unknown language")
		}
	})

	// Files that want to harm the reader.
	document := func(t *testing.T, head, repeated string, times int) []byte {
		t.Helper()
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		for name, content := range map[string]string{
			"[Content_Types].xml": `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`,
			"_rels/.rels":         `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="r" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
			"word/document.xml":   "",
		} {
			f, err := z.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			parts := []string{content}
			if content == "" {
				parts = append([]string{head + `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`}, strings.Repeat(repeated, times), `</w:body></w:document>`)
			}
			for _, p := range parts {
				if _, err := f.Write([]byte(p)); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	t.Run("bomb", func(t *testing.T) {
		got := read(t, document(t, "", `<w:p><w:r><w:t>boom boom boom boom</w:t></w:r></w:p>`, 4_000_000), "eng")
		if len(got.Text) > longest || !got.Incomplete && got.Problem == "" {
			t.Errorf("%d characters, %v %s", len(got.Text), got.Incomplete, got.Problem)
		}
	})
	t.Run("other files", func(t *testing.T) {
		got := read(t, document(t, `<?xml version="1.0"?><!DOCTYPE d [<!ENTITY e SYSTEM "file:///etc/passwd">]>`, `<w:p><w:r><w:t>secret: &e;</w:t></w:r></w:p>`, 1), "eng")
		if strings.Contains(got.Text, "root") {
			t.Error("a file of the container is in the text")
		}
	})
}
