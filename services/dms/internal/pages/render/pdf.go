package render

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/draw"
	"io"
	"runtime"
	"runtime/debug"
	"sync"
	"time"

	"github.com/klippa-app/go-pdfium"
	"github.com/klippa-app/go-pdfium/enums"
	pdferrors "github.com/klippa-app/go-pdfium/errors"
	"github.com/klippa-app/go-pdfium/references"
	"github.com/klippa-app/go-pdfium/requests"
	"github.com/klippa-app/go-pdfium/webassembly"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"

	"github.com/pradiptac/officeflow/services/dms/internal/pages"
)

const (
	mostMemory = 512 << 20 // bytes, for one PDF
	wasmPage   = 64 << 10
)

// compiled keeps the program ready, also for a second engine, which waits for the first one.
var (
	compiled  = wazero.NewCompilationCache()
	compiling sync.Mutex
)

// engine is PDFium, the PDF program of Chrome, as WebAssembly. It handles files from strangers
// and is written in C++, so it runs in a box: it sees no files, no network and no memory but its
// own, which is limited. Every PDF gets a new box, so nothing stays from one to the next.
type engine struct {
	pool   pdfium.Pool
	stop   context.CancelFunc
	atOnce int
}

// start prepares the program. It takes some seconds the first time.
func (e *engine) start() (pdfium.Pool, error) {
	compiling.Lock()
	defer compiling.Unlock()
	if e.pool != nil {
		return e.pool, nil
	}
	ctx, stop := context.WithCancel(experimental.WithCompilationWorkers(context.Background(), runtime.GOMAXPROCS(0)))
	pool, err := webassembly.Init(webassembly.Config{
		Context: ctx, MaxTotal: e.atOnce,
		FSConfig: wazero.NewFSConfig(), // empty; without it the box would see all files of the computer
		Stdout:   io.Discard, Stderr: io.Discard,
		RuntimeConfig: wazero.NewRuntimeConfig().
			WithCoreFeatures(api.CoreFeaturesV2 | experimental.CoreFeaturesExceptionHandling).
			WithCompilationCache(compiled).
			WithMemoryLimitPages(mostMemory / wasmPage).
			WithCloseOnContextDone(true), // so that Kill works
	})
	if err != nil {
		stop()
		return nil, err
	}
	e.pool, e.stop = pool, stop
	return pool, nil
}

func (e *engine) close() {
	compiling.Lock()
	defer compiling.Unlock()
	if e.pool != nil {
		_ = e.pool.Close()
		e.stop()
		e.pool = nil
	}
}

type pdf struct {
	box      pdfium.Pdfium
	document references.FPDF_DOCUMENT
	pages    int
}

func (e *engine) open(ctx context.Context, content []byte) (*pdf, error) {
	pool, err := e.start()
	if err != nil {
		return nil, err
	}
	box, err := pool.GetInstance(time.Minute)
	if err != nil {
		return nil, err
	}
	d := &pdf{box: box}
	err = d.within(ctx, func() error {
		opened, err := box.OpenDocument(&requests.OpenDocument{FileReader: bytes.NewReader(content), FileReaderSize: int64(len(content))})
		if err != nil {
			return err
		}
		d.document = opened.Document
		count, err := box.FPDF_GetPageCount(&requests.FPDF_GetPageCount{Document: d.document})
		if err != nil {
			return err
		}
		d.pages = count.PageCount
		return nil
	})
	if err != nil {
		d.close()
	}
	switch {
	case errors.Is(err, pdferrors.ErrPassword), errors.Is(err, pdferrors.ErrSecurity):
		return nil, unusable(pages.ProblemPassword)
	case errors.Is(err, pdferrors.ErrFormat), err == nil && d.pages < 1:
		return nil, unusable(pages.ProblemUnread)
	}
	return d, err
}

func (d *pdf) count() int { return d.pages }

func (d *pdf) draw(ctx context.Context, page int) (picture image.Image, err error) {
	return picture, d.within(ctx, func() error {
		drawn, err := d.box.RenderPageInPixels(&requests.RenderPageInPixels{
			Page:  requests.Page{ByIndex: &requests.PageByIndex{Document: d.document, Index: page - 1}},
			Width: pages.Longest, Height: pages.Longest, // the largest size; the shape stays
			RenderFlags: enums.FPDF_RENDER_FLAG_ANNOT, RenderForm: true, Document: &d.document,
		})
		if err != nil {
			return err
		}
		defer drawn.Cleanup()
		// The picture is in the memory of the box, which goes away.
		from := drawn.Result.RenderedImage
		copied := image.NewRGBA(from.Bounds())
		draw.Draw(copied, copied.Rect, from, copied.Rect.Min, draw.Src)
		picture = copied
		return nil
	})
}

// within ends the box when ctx ends, because the program inside cannot be asked to stop.
func (d *pdf) within(ctx context.Context, work func() error) error {
	ended := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { defer close(ended); _ = d.box.Kill() })
	defer func() {
		if !stop() {
			<-ended
		}
	}()
	if err := work(); err != nil {
		return errors.Join(err, ctx.Err())
	}
	return ctx.Err()
}

func (d *pdf) close() {
	_ = d.box.Close()
	debug.FreeOSMemory() // a box can have taken much more than all other work of the worker
}
