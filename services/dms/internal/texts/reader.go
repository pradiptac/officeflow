// Package texts reads the text in the files of documents, so that the search can find it
// (ADR-027). The files are read by Apache Tika in a container that reaches nothing else.
package texts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"strings"
	"time"
	"unicode"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/measure"
)

const (
	largestFile = 200 << 20 // bytes; the reader refuses larger ones: deployments/reader/config.json
	longest     = 1_000_000 // characters of a text that are kept
)

// Reasons why a file could not be read.
const (
	ProblemPassword = "HAS_PASSWORD"
	ProblemUnread   = "CANNOT_BE_READ"
	ProblemStopped  = "READER_STOPPED" // every time while it read this file
)

// ErrAway means that the reader did not even start with the file.
var ErrAway = errors.New("the reader is away or busy")

// Reader is the connection to Tika.
type Reader struct {
	address string
	http    *http.Client
}

// NewReader takes an address such as http://reader:9998. It does not connect yet.
func NewReader(address string) *Reader {
	return &Reader{strings.TrimRight(address, "/"), &http.Client{Transport: measure.Transport("reader", &http.Transport{MaxIdleConnsPerHost: 4, IdleConnTimeout: 30 * time.Second})}}
}

// Check tells whether the reader answers.
func (r *Reader) Check(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.address+"/version", nil) //nolint:gosec // the address is a setting
	if err != nil {
		return err
	}
	resp, err := r.http.Do(req) //nolint:gosec // the address is a setting
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if _, err := io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20)); err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the reader answered %d", resp.StatusCode)
	}
	return nil
}

// Text is what was found in a file.
type Text struct {
	Text       string
	Recognized bool   // something came from pictures
	Incomplete bool   // too long, or it took too much time
	Problem    string // why the rest could not be read
}

// Read sends a file to the reader. An error other than ErrAway can be the fault of the file.
// It never contains anything from the file.
func (r *Reader) Read(ctx context.Context, content io.Reader, size int64, languages []string) (Text, error) {
	config, err := json.Marshal(map[string]any{"tesseract-ocr-parser": map[string]any{"language": strings.Join(languages, "+")}})
	if err != nil {
		return Text{}, err
	}
	// Written by hand, so that a large file is never in memory.
	var head bytes.Buffer
	form := multipart.NewWriter(&head)
	part := func(name, more, mediaType string) {
		if err == nil {
			_, err = form.CreatePart(textproto.MIMEHeader{"Content-Disposition": {`form-data; name="` + name + `"` + more}, "Content-Type": {mediaType}})
		}
	}
	part("config", "", "application/json")
	head.Write(config)
	part("file", `; filename="file"`, "application/octet-stream")
	if err != nil {
		return Text{}, err
	}
	end := "\r\n--" + form.Boundary() + "--\r\n"
	length := int64(head.Len()) + size + int64(len(end))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.address+"/rmeta/config/text", io.MultiReader(&head, io.LimitReader(content, size), strings.NewReader(end))) //nolint:gosec // the address is a setting
	if err != nil {
		return Text{}, err
	}
	req.ContentLength = length
	req.Header.Set("Content-Type", form.FormDataContentType())
	resp, err := r.http.Do(req) //nolint:gosec // the address is a setting
	if err != nil {
		if op, ok := errors.AsType[*net.OpError](err); ok && op.Op == "dial" {
			return Text{}, errors.Join(ErrAway, err)
		}
		return Text{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	answer := io.LimitReader(resp.Body, 64<<20)
	switch resp.StatusCode {
	case http.StatusOK:
		var parts []entry
		if err := json.NewDecoder(answer).Decode(&parts); err != nil || len(parts) == 0 {
			return Text{}, errors.New("the reader sent something else than expected")
		}
		return join(parts), nil
	case http.StatusTooManyRequests:
		return Text{}, ErrAway
	}
	var failure struct{ Status string }
	_ = json.NewDecoder(answer).Decode(&failure)
	if failure.Status == "TEMP_LIMIT_REACHED" || failure.Status == "PAYLOAD_LIMIT_EXCEEDED" { // it would be the same again
		return Text{Problem: ProblemUnread}, nil
	}
	return Text{}, fmt.Errorf("the reader answered %d %.40q", resp.StatusCode, failure.Status)
}

// entry is the file itself or something inside it, such as an attachment.
type entry struct {
	Content    string `json:"tk:content"`
	Name       string `json:"tk:resource-name"`
	Kind       string `json:"tk:embedded-resource-type"`
	Type       string `json:"Content-Type"`
	Parsers    values `json:"tk:parsed-by-full-set"`
	Exception  string `json:"tk:exception:container-exception"`
	Warnings   values `json:"tk:exception:warn"`
	OCR        values `json:"tk:ocr-warnings"`
	WriteLimit string `json:"tk:exception:write-limit-reached"`
	CountLimit string `json:"tk:exception:embedded-resource-limit-reached"`
	DepthLimit string `json:"tk:exception:embedded-depth-limit-reached"`
	Deadline   string `json:"tk:exception:task-deadline-reached"`
	From       values `json:"message:from"`
	To         values `json:"message:to"`
	CC         values `json:"message:cc"`
}

// values is a string or a list of strings.
type values []string

func (v *values) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '[' {
		return json.Unmarshal(b, (*[]string)(v))
	}
	var s string
	err := json.Unmarshal(b, &s)
	*v = values{s}
	return err
}

func (v values) contains(s string) bool { return strings.Contains(strings.Join(v, "\n"), s) }

func join(parts []entry) (t Text) {
	var all strings.Builder
	add := func(s string) { all.WriteString(s); all.WriteByte('\n') }
	for i, p := range parts {
		if p.Kind == "THUMBNAIL" { // a small picture of the file itself
			continue
		}
		if i > 0 && p.Kind == "ATTACHMENT" {
			add(p.Name)
		}
		for _, people := range []values{p.From, p.To, p.CC} {
			add(strings.Join(people, ", "))
		}
		add(p.Content)
	}
	whole := parts[0]
	t.Recognized = whole.Parsers.contains("TesseractOCRParser")
	late := strings.Contains(whole.Exception, "TikaTimeoutException")
	t.Incomplete = late || whole.Deadline != "" || whole.WriteLimit != "" || whole.CountLimit != "" || whole.DepthLimit != "" ||
		whole.Warnings.contains("TikaTimeoutException") || len(whole.OCR) > 0
	switch {
	case whole.Exception == "" || strings.Contains(whole.Exception, "ZeroByteFileException"):
	case strings.Contains(whole.Exception, "EncryptedDocumentException"):
		t.Problem = ProblemPassword
	case !late:
		t.Problem = ProblemUnread
	}
	var cut bool
	t.Text, cut = tidy(all.String())
	t.Incomplete = t.Incomplete || cut
	return t
}

// tidy keeps words and lines, and nothing that the database refuses or the search uses for itself.
func tidy(s string) (text string, cut bool) {
	var b strings.Builder
	characters, gap := 0, ""
	for _, r := range s {
		switch {
		case r == '\n':
			gap = "\n"
			continue
		case unicode.IsSpace(r) || unicode.IsControl(r) || r == '\ue000' || r == '\ue001':
			if gap == "" {
				gap = " "
			}
			continue
		}
		if characters >= longest-1 { // room for the gap and the character
			return b.String(), true
		}
		if characters > 0 && gap != "" {
			b.WriteString(gap)
			characters++
		}
		gap = ""
		b.WriteRune(r)
		characters++
	}
	return b.String(), false
}
