package httpapi

import (
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
	"uuid"
)

// Page reads "limit" and "cursor". The cursor is the sort key of the last entry seen.
func Page(r *http.Request) (limit int, after string, err error) {
	limit, after, err = SealedPage(r)
	if err == nil && (!utf8.ValidString(after) || strings.ContainsRune(after, 0)) { // no text for PostgreSQL
		return 0, "", Invalid("cursor is not valid.")
	}
	return limit, after, err
}

// SealedPage is Page for a cursor that may have any bytes. The caller checks what they are.
func SealedPage(r *http.Request) (limit int, sealed string, err error) {
	limit = 50
	if v := r.URL.Query().Get("limit"); v != "" {
		if limit, err = strconv.Atoi(v); err != nil || limit < 1 || limit > 200 {
			return 0, "", Invalid("limit must be between 1 and 200.")
		}
	}
	b, err := base64.RawURLEncoding.DecodeString(r.URL.Query().Get("cursor"))
	if err != nil {
		return 0, "", Invalid("cursor is not valid.")
	}
	return limit, string(b), nil
}

// Cut removes the extra entry that was read to see whether there is another page.
func Cut[T any](items []T, limit int, key func(T) string) (kept []T, next *string) {
	if len(items) <= limit {
		return items, nil
	}
	cursor := base64.RawURLEncoding.EncodeToString([]byte(key(items[limit-1])))
	return items[:limit], &cursor
}

// QueryID reads an optional filter from the address.
func QueryID(r *http.Request, name string) (*uuid.UUID, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return nil, nil
	}
	id, err := uuid.Parse(v)
	if err != nil {
		return nil, Invalid(name + " must be an ID.")
	}
	return &id, nil
}

// Cell keeps a spreadsheet from running a text that somebody has written like a formula.
func Cell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}
