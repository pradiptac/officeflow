package opencloud

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
)

// Entry is a file or folder in a list.
type Entry struct {
	ID     string
	Name   string
	Size   int64 // of files only
	Folder bool
}

const wanted = `<?xml version="1.0"?><d:propfind xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns"><d:prop><oc:fileid/><d:getcontentlength/><d:resourcetype/></d:prop></d:propfind>`

// List returns what is directly in a space, or in a folder of it if a name is given. A list
// that breaks off is an error, never a short list.
func (c *Client) List(ctx context.Context, space string, folder ...string) ([]Entry, error) {
	address := dav(space, folder...)
	resp, err := c.request(ctx, "PROPFIND", address, map[string]string{"Depth": "1", "Content-Type": "application/xml"},
		strings.NewReader(wanted), int64(len(wanted)), http.StatusMultiStatus)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	self, err := url.PathUnescape(address)
	if err != nil {
		return nil, err
	}
	var entries []Entry
	complete, itself := false, false
	for in := xml.NewDecoder(resp.Body); ; {
		token, err := in.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("list of %s: %w", self, err)
		}
		if end, ok := token.(xml.EndElement); ok && end.Name.Local == "multistatus" {
			complete = true
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "response" {
			continue
		}
		var r struct {
			Href string `xml:"DAV: href"`
			Prop []struct {
				ID     string    `xml:"http://owncloud.org/ns fileid"`
				Size   int64     `xml:"DAV: getcontentlength"`
				Folder *struct{} `xml:"DAV: resourcetype>collection"`
			} `xml:"DAV: propstat>prop"`
		}
		if err := in.DecodeElement(&r, &start); err != nil {
			return nil, fmt.Errorf("list of %s: %w", self, err)
		}
		u, err := url.Parse(r.Href)
		if err != nil {
			return nil, fmt.Errorf("list of %s: %w", self, err)
		}
		if strings.TrimSuffix(u.Path, "/") == self {
			itself = true
			continue
		}
		e := Entry{Name: path.Base(u.Path)}
		for _, p := range r.Prop { // one with the known and one with the unknown properties
			if p.ID != "" {
				e.ID, e.Size, e.Folder = p.ID, p.Size, p.Folder != nil
			}
		}
		if e.ID == "" {
			return nil, fmt.Errorf("list of %s: %s has no ID", self, e.Name)
		}
		entries = append(entries, e)
	}
	if !complete || !itself {
		return nil, fmt.Errorf("list of %s is not complete", self)
	}
	return entries, nil
}
