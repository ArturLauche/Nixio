package appcore

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"testing"

	"github.com/wiothemilo-lang/Nixio/internal/document"
	"github.com/wiothemilo-lang/Nixio/internal/domain"
)

// perfPNG is a tiny valid PNG shared by every fixture page. CloneProjectEditable
// shares ImageBytes copy-on-write, so pixel payload does not drive clone cost.
func perfPNG() []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

// perfProject builds a valid chapter of pages x boxesPerPage dialogue boxes with
// deterministic unique UUIDs. Page count stays within domain.ProjectPageLimit.
func perfProject(pages, boxesPerPage int) domain.Project {
	raw := perfPNG()
	p := *document.NewEmptyProject()
	seq := 0
	nextID := func() string {
		seq++
		return fmt.Sprintf("10000000-0000-4000-8000-%012d", seq)
	}
	p.Pages = make([]domain.Page, pages)
	for i := range p.Pages {
		id := nextID()
		boxes := make([]domain.Box, boxesPerPage)
		for j := range boxes {
			bid := nextID()
			boxes[j] = domain.Box{
				ID:         bid,
				ExchangeID: bid,
				Rect:       domain.Rect{X: 0.05, Y: 0.05, W: 0.4, H: 0.2},
				Style: domain.Style{
					Size: 18, Font: "DejaVu Sans", Color: "#cc0000", Align: "center",
					Fill: true, FillColor: "#ffffff", FillShape: "speech",
				},
				Text: fmt.Sprintf("box %d", j),
			}
		}
		p.Pages[i] = domain.Page{
			ID:         id,
			ExchangeID: id,
			Name:       fmt.Sprintf("page-%02d.png", i+1),
			Type:       "image/png",
			Size:       int64(len(raw)),
			Width:      8,
			Height:     8,
			ImageBytes: raw,
			Boxes:      boxes,
			Unplaced:   []domain.UnplacedLine{},
		}
	}
	p.CurrentPage = 0
	return p
}

// perfController opens a pages x boxesPerPage chapter and stages both an OCR inbox
// and a redraw preview on page 0, so the per-frame getters take their full path
// (non-empty staging area plus a staleness check against the live document).
func perfController(b testing.TB, pages, boxesPerPage int) *Controller {
	b.Helper()
	c := &Controller{Engine: document.NewEngine()}
	if _, err := c.Engine.Open(perfProject(pages, boxesPerPage)); err != nil {
		b.Fatalf("open: %v", err)
	}
	snap := c.Engine.Snapshot()
	if _, err := c.BeginPageWork(snap, 0, true); err != nil {
		b.Fatalf("begin ocr work: %v", err)
	}
	rows := make([]OCRReviewRow, 10)
	for i := range rows {
		rows[i] = OCRReviewRow{ID: fmt.Sprintf("row-%d", i), PageIndex: 0, Text: "line", Confidence: 90, Box: [4]int{0, 0, 100, 100}, Selected: true}
	}
	c.ocrInbox = rows
	if _, err := c.BeginPageWork(snap, 0, false); err != nil {
		b.Fatalf("begin redraw work: %v", err)
	}
	c.redrawPreview = &RedrawPreview{PageIndex: 0, Operation: "redraw", OriginalPNG: []byte{1}, PreviewPNG: []byte{2}, Width: 8, Height: 8, ChangedPx: 1}
	return c
}

var perfSizes = []struct{ pages, boxes int }{{20, 30}, {50, 30}, {50, 50}}

// BenchmarkPerFrameGetters times the getters header.go and inspector.go call on every
// rendered frame. Before the clone-free staleness probe each call deep-cloned the
// whole project just to compare revision and page identity.
func BenchmarkPerFrameGetters(b *testing.B) {
	for _, size := range perfSizes {
		b.Run(fmt.Sprintf("ocr-inbox-%dx%d", size.pages, size.boxes), func(b *testing.B) {
			c := perfController(b, size.pages, size.boxes)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				_ = c.OCRInbox()
			}
		})
		b.Run(fmt.Sprintf("redraw-preview-%dx%d", size.pages, size.boxes), func(b *testing.B) {
			c := perfController(b, size.pages, size.boxes)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				_ = c.CurrentRedrawPreview()
			}
		})
	}
}

// TestPerFrameGettersSkipProjectClone guards the perf contract: reading the OCR inbox
// or redraw preview must not deep-clone the project. A full clone of these chapters
// costs hundreds to thousands of allocations per call, so a small constant bound
// separates the clone-free path from the old one by orders of magnitude.
func TestPerFrameGettersSkipProjectClone(t *testing.T) {
	const maxAllocsPerCall = 64
	for _, size := range perfSizes {
		name := fmt.Sprintf("%dx%d", size.pages, size.boxes)
		t.Run("ocr-inbox-"+name, func(t *testing.T) {
			c := perfController(t, size.pages, size.boxes)
			if got := testing.AllocsPerRun(50, func() { _ = c.OCRInbox() }); got > maxAllocsPerCall {
				t.Fatalf("OCRInbox allocates %.0f times per call, want <= %d (project clone crept back into the per-frame path)", got, maxAllocsPerCall)
			}
		})
		t.Run("redraw-preview-"+name, func(t *testing.T) {
			c := perfController(t, size.pages, size.boxes)
			if got := testing.AllocsPerRun(50, func() { _ = c.CurrentRedrawPreview() }); got > maxAllocsPerCall {
				t.Fatalf("CurrentRedrawPreview allocates %.0f times per call, want <= %d (project clone crept back into the per-frame path)", got, maxAllocsPerCall)
			}
		})
	}
}

// TestPerFrameGetterStalenessSemantics pins the user-visible contract of the
// staleness check: a fresh staging area reads its rows, and any document edit
// (revision bump) makes both staging areas read empty again.
func TestPerFrameGetterStalenessSemantics(t *testing.T) {
	c := perfController(t, 20, 30)
	if got := c.OCRInbox(); len(got) != 10 {
		t.Fatalf("fresh inbox: got %d rows, want 10", len(got))
	}
	if got := c.CurrentRedrawPreview(); got == nil {
		t.Fatal("fresh redraw preview reads nil")
	}
	snap := c.Engine.Snapshot()
	boxID := document.BoxKey(snap.Project.Pages[0].Boxes[0])
	if _, _, err := c.Engine.ApplyAt(snap.State, document.UpdateBoxTextCommand{PageIndex: 0, BoxID: boxID, Text: "edited"}); err != nil {
		t.Fatalf("edit: %v", err)
	}
	if got := c.OCRInbox(); got != nil {
		t.Fatalf("stale inbox after edit: got %d rows, want nil", len(got))
	}
	if got := c.CurrentRedrawPreview(); got != nil {
		t.Fatal("stale redraw preview after edit reads non-nil")
	}
}
