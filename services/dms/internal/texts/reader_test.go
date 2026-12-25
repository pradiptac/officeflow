package texts

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestJoin(t *testing.T) {
	for name, test := range map[string]struct {
		answer string
		want   Text
	}{
		"text":     {`[{"tk:content": "\n\n Invoice \t 17\n \n\n due  now\n"}]`, Text{Text: "Invoice 17\ndue now"}},
		"nothing":  {`[{"tk:content": ""}]`, Text{}},
		"empty":    {`[{"tk:exception:container-exception": "org.apache.tika.exception.ZeroByteFileException"}]`, Text{}},
		"password": {`[{"tk:exception:container-exception": "org.apache.tika.exception.EncryptedDocumentException"}]`, Text{Problem: ProblemPassword}},
		"damaged":  {`[{"tk:content": "the first page", "tk:exception:container-exception": "org.apache.tika.exception.TikaException"}]`, Text{Text: "the first page", Problem: ProblemUnread}},
		"late":     {`[{"tk:content": "the first page", "tk:exception:container-exception": "org.apache.tika.exception.TikaTimeoutException"}]`, Text{Text: "the first page", Incomplete: true}},
		"long":     {`[{"tk:content": "the first page", "tk:exception:write-limit-reached": "true"}]`, Text{Text: "the first page", Incomplete: true}},
		"pages":    {`[{"tk:content": "x", "tk:ocr-warnings": ["skipped:max-pages"]}]`, Text{Text: "x", Incomplete: true}},
		"scan":     {`[{"tk:content": "x", "tk:parsed-by-full-set": ["a.PDFParser", "org.apache.tika.parser.ocr.TesseractOCRParser"]}]`, Text{Text: "x", Recognized: true}},
		"picture":  {`[{"tk:content": "x", "tk:parsed-by-full-set": "org.apache.tika.parser.ocr.TesseractOCRParser"}]`, Text{Text: "x", Recognized: true}},
		"email": {`[{"tk:content": "Hello", "message:from": "ann@example.org", "message:to": ["bob@example.org", "eve@example.org"]},
			{"tk:content": "small", "tk:embedded-resource-type": "THUMBNAIL"},
			{"tk:content": "Report", "tk:resource-name": "report.pdf", "tk:embedded-resource-type": "ATTACHMENT", "tk:exception:container-exception": "x"},
			{"tk:content": "", "tk:resource-name": "image1.png", "tk:embedded-resource-type": "INLINE"}]`,
			Text{Text: "ann@example.org\nbob@example.org, eve@example.org\nHello\nreport.pdf\nReport"}},
		"marks": {`[{"tk:content": "a\u0000b\ue000c\ue001d\u200be"}]`, Text{Text: "a b c d\u200be"}},
	} {
		var parts []entry
		if err := json.Unmarshal([]byte(test.answer), &parts); err != nil {
			t.Fatal(name, err)
		}
		if got := join(parts); got != test.want {
			t.Errorf("%s: %+v", name, got)
		}
	}
	for _, s := range []string{strings.Repeat("ä", longest+5), strings.Repeat("ä ", longest)} {
		if got, cut := tidy(s); !cut || len([]rune(got)) > longest || len([]rune(got)) < longest-2 {
			t.Errorf("%d characters, %v", len([]rune(got)), cut)
		}
	}
}

func TestReader(t *testing.T) {
	// The server may still be busy with a request that the reader has given up.
	var lock sync.Mutex
	status, body, got := 200, `[{"tk:content": "x"}]`, ""
	answer := func(s int, b string) {
		lock.Lock()
		defer lock.Unlock()
		status, body = s, b
	}
	received := func() string {
		lock.Lock()
		defer lock.Unlock()
		return got
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var sent string
		if r.URL.Path == "/rmeta/config/text" {
			if err := r.ParseMultipartForm(1 << 20); err != nil { //nolint:gosec // our own request
				t.Error(err)
				return
			}
			config, file := r.MultipartForm.File["config"], r.MultipartForm.File["file"]
			if len(config) > 0 || len(file) != 1 || file[0].Filename != "file" || r.ContentLength <= 0 {
				t.Error("config or file is wrong")
				return
			}
			f, _ := file[0].Open()
			content, _ := io.ReadAll(f)
			sent = r.FormValue("config") + " " + string(content)
		}
		lock.Lock()
		defer lock.Unlock()
		got = sent
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	defer server.Close()
	r := NewReader(server.URL + "/")
	read := func(content string, size int64) (Text, error) {
		return r.Read(t.Context(), strings.NewReader(content), size, []string{"eng", "deu"})
	}
	if text, err := read("secret content", 14); err != nil || text.Text != "x" || received() != `{"tesseract-ocr-parser":{"language":"eng+deu"}} secret content` {
		t.Errorf("%+v %v %s", text, err, received())
	}
	if _, err := read("short", 14); err == nil {
		t.Error("a file that ends too early was read")
	}
	if err := r.Check(t.Context()); err != nil {
		t.Error(err)
	}
	for _, test := range []struct {
		status int
		body   string
		away   bool
		final  bool
	}{
		{429, ``, true, false}, {503, `{"status": "TIMEOUT"}`, false, false}, {503, `{"status": "UNSPECIFIED_CRASH"}`, false, false}, {500, `secret`, false, false},
		{200, `secret`, false, false}, {200, `[]`, false, false}, {422, `{"status": "TEMP_LIMIT_REACHED"}`, false, true},
	} {
		answer(test.status, test.body)
		text, err := read("secret", 6)
		if test.final != (err == nil && text.Problem == ProblemUnread) || test.away != errors.Is(err, ErrAway) || err != nil && strings.Contains(err.Error(), "secret") {
			t.Errorf("%d %s: %+v %v", test.status, test.body, text, err)
		}
	}
	answer(500, "")
	if r.Check(t.Context()) == nil {
		t.Error("a broken reader was accepted")
	}
	server.Close()
	if _, err := read("secret", 6); !errors.Is(err, ErrAway) {
		t.Error("nobody is there:", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if r.Check(ctx) == nil {
		t.Error("nobody is there, but Check is content")
	}
}

func TestKinds(t *testing.T) {
	for kind, want := range map[string]bool{
		"application/pdf": true, "text/plain; charset=utf-8": true, "text/html": true, "message/rfc822": true, "image/png": true, "image/tiff": true, "application/msword": true,
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document": true, "application/vnd.oasis.opendocument.text": true, "application/vnd.ms-excel": true,
		"application/x-7z-compressed": false, "video/mp4": false, "application/octet-stream": false, "application/vnd.ms-cab-compressed": false, "": false,
	} {
		if hasText(kind) != want {
			t.Errorf("%q", kind)
		}
	}
	for i, l := range Languages {
		if l.Name == "" || !Known(l.Code) || i > 0 && Languages[i-1].Name >= l.Name {
			t.Errorf("%v is not in its place", l)
		}
	}
	if Known("eng+deu") || Known("") {
		t.Error("an unknown language is known")
	}
}
