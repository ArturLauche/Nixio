package desktopapi

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wiothemilo-lang/Nixio/internal/ipc"
)

func call(t *testing.T, svc *Service, req ipc.Request) (any, *ipc.Error, []ipc.BinaryAttachment, []ipc.Event) {
	t.Helper()
	var binaries []ipc.BinaryAttachment
	var events []ipc.Event
	result, err := svc.Handle(context.Background(), req, func(ev ipc.Event) {
		events = append(events, ev)
	}, func(a ipc.BinaryAttachment) {
		binaries = append(binaries, a)
	})
	return result, err, binaries, events
}

func args(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestHandshakeSampleEditUndoRenderAndStaleReject(t *testing.T) {
	svc := New(Options{UserDataDir: t.TempDir(), DisableAI: true, BuildSHA: "abc123"})
	defer svc.Controller().Shutdown()

	res, herr, _, _ := call(t, svc, ipc.Request{ID: "h", Method: MethodHandshake})
	if herr != nil {
		t.Fatal(herr)
	}
	hs := res.(HandshakeResult)
	if hs.ProtocolMajor != ipc.ProtocolMajor || hs.BuildSHA != "abc123" || len(hs.Capabilities) == 0 {
		t.Fatalf("handshake: %+v", hs)
	}
	for _, want := range []string{MethodOpenSample, MethodApplyCommand, MethodRenderPreview, MethodExportZIP} {
		found := false
		for _, c := range hs.Capabilities {
			if c == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing capability %s", want)
		}
	}

	res, herr, _, _ = call(t, svc, ipc.Request{ID: "s", Method: MethodOpenSample, Args: args(t, map[string]any{"force": false})})
	if herr != nil {
		t.Fatalf("open sample: %v", herr)
	}
	sum := res.(SelectionResult).Summary
	if sum.PageCount != 2 || sum.Kind != "sample" || sum.ProjectID == "" {
		t.Fatalf("sample summary: %+v", sum)
	}

	res, herr, _, _ = call(t, svc, ipc.Request{ID: "p", Method: MethodPageList})
	if herr != nil {
		t.Fatal(herr)
	}
	pages := res.([]PageView)
	if len(pages) != 2 || len(pages[0].Boxes) != 2 || len(pages[0].Layers) == 0 {
		t.Fatalf("pages: %+v", pages)
	}
	boxID := pages[0].Boxes[0].ID

	// Preview returns PNG bytes through a binary attachment with lifetime and cursor bounds.
	res, herr, binaries, _ := call(t, svc, ipc.Request{ID: "r", Method: MethodRenderPreview, Args: args(t, map[string]any{"pageIndex": 0}), DocumentID: sum.ProjectID, Generation: sum.Generation, ExpectedRevision: sum.Revision})
	if herr != nil {
		t.Fatalf("render preview: %v", herr)
	}
	prev := res.(PreviewResult)
	if len(binaries) != 1 || !bytes.HasPrefix(binaries[0].Data, []byte{0x89, 'P', 'N', 'G'}) || prev.Bytes != len(binaries[0].Data) || prev.SHA256 == "" {
		t.Fatalf("preview: %+v binary=%d", prev, len(binaries))
	}
	if _, ok := svc.LookupAttachment(prev.Token, sum.ProjectID, sum.Generation, sum.Revision); !ok {
		t.Fatal("attachment lookup failed for matching cursor")
	}
	if _, ok := svc.LookupAttachment(prev.Token, sum.ProjectID, sum.Generation, sum.Revision+99); ok {
		t.Fatal("attachment lookup must reject stale cursor")
	}

	// A stale revision cannot mutate the document.
	_, herr, _, _ = call(t, svc, ipc.Request{ID: "stale", Method: MethodApplyCommand, Args: args(t, map[string]any{"command": map[string]any{"type": "update_text", "pageIndex": 0, "boxId": boxID, "text": "Mới"}}), DocumentID: sum.ProjectID, Generation: sum.Generation, ExpectedRevision: sum.Revision + 5})
	if herr == nil || herr.Code != ipc.CodeStaleRevision {
		t.Fatalf("stale command must fail: %v", herr)
	}

	res, herr, _, _ = call(t, svc, ipc.Request{ID: "edit", Method: MethodApplyCommand, Args: args(t, map[string]any{"command": map[string]any{"type": "update_text", "pageIndex": 0, "boxId": boxID, "text": "Xin chào"}}), DocumentID: sum.ProjectID, Generation: sum.Generation, ExpectedRevision: sum.Revision})
	if herr != nil {
		t.Fatalf("apply edit: %v", herr)
	}
	edited := res.(SelectionResult)
	if !edited.Changed || edited.UndoToken == "" || !edited.Summary.Dirty || edited.Summary.Revision == sum.Revision {
		t.Fatalf("edit result: %+v", edited)
	}

	// Same text again is a typed no-op, not a new undo step.
	res, herr, _, _ = call(t, svc, ipc.Request{ID: "noop", Method: MethodApplyCommand, Args: args(t, map[string]any{"command": map[string]any{"type": "update_text", "pageIndex": 0, "boxId": boxID, "text": "Xin chào"}}), DocumentID: edited.Summary.ProjectID, Generation: edited.Summary.Generation, ExpectedRevision: edited.Summary.Revision})
	if herr != nil || !res.(SelectionResult).NoOp {
		t.Fatalf("no-op result: %+v err=%v", res, herr)
	}

	res, herr, _, _ = call(t, svc, ipc.Request{ID: "undo", Method: MethodUndo, DocumentID: edited.Summary.ProjectID, Generation: edited.Summary.Generation})
	if herr != nil || !res.(SelectionResult).Changed {
		t.Fatalf("undo: %+v err=%v", res, herr)
	}
	res, _, _, _ = call(t, svc, ipc.Request{ID: "pl2", Method: MethodPageList})
	if got := res.([]PageView)[0].Boxes[0].Text; got != pages[0].Boxes[0].Text {
		t.Fatalf("undo did not restore text: %q", got)
	}

	// Unknown command type is rejected before touching state.
	res, _, _, _ = call(t, svc, ipc.Request{ID: "sum", Method: MethodDocumentSummary})
	cur := res.(DocumentSummary)
	_, herr, _, _ = call(t, svc, ipc.Request{ID: "badcmd", Method: MethodApplyCommand, Args: args(t, map[string]any{"command": map[string]any{"type": "drop_database"}}), DocumentID: cur.ProjectID, Generation: cur.Generation, ExpectedRevision: cur.Revision})
	if herr == nil || herr.Code != ipc.CodeInvalidArgs {
		t.Fatalf("unknown command: %v", herr)
	}
	_, herr, _, _ = call(t, svc, ipc.Request{ID: "unknown", Method: "exec_shell"})
	if herr == nil || herr.Code != ipc.CodeUnknownMethod {
		t.Fatalf("unknown method: %v", herr)
	}
}

func TestSaveReopenExportAndHistory(t *testing.T) {
	dir := t.TempDir()
	svc := New(Options{UserDataDir: filepath.Join(dir, "profile"), DisableAI: true})
	defer svc.Controller().Shutdown()

	res, herr, _, _ := call(t, svc, ipc.Request{ID: "s", Method: MethodOpenSample, Args: args(t, map[string]any{"force": true})})
	if herr != nil {
		t.Fatal(herr)
	}
	sum := res.(SelectionResult).Summary

	// Sample has no path: saving with empty dest must fail with a typed code.
	_, herr, _, _ = call(t, svc, ipc.Request{ID: "save0", Method: MethodSaveProject, Args: args(t, map[string]any{"dest": ""}), DocumentID: sum.ProjectID, Generation: sum.Generation, ExpectedRevision: sum.Revision})
	if herr == nil || herr.Code != ipc.CodeSaveDestRequired {
		t.Fatalf("sample implicit save: %v", herr)
	}

	projectPath := filepath.Join(dir, "chapter.khungthoai")
	res, herr, _, _ = call(t, svc, ipc.Request{ID: "edit", Method: MethodApplyCommand, Args: args(t, map[string]any{"command": map[string]any{"type": "update_text", "pageIndex": 0, "boxId": "22222222-2222-4222-8222-000000000001", "text": "Lưu nhé"}}), DocumentID: sum.ProjectID, Generation: sum.Generation, ExpectedRevision: sum.Revision})
	if herr != nil {
		t.Fatal(herr)
	}
	sum = res.(SelectionResult).Summary
	res, herr, _, _ = call(t, svc, ipc.Request{ID: "save", Method: MethodSaveProject, Args: args(t, map[string]any{"dest": projectPath}), DocumentID: sum.ProjectID, Generation: sum.Generation, ExpectedRevision: sum.Revision})
	if herr != nil {
		t.Fatalf("save: %v", herr)
	}
	saved := res.(SaveResult)
	if saved.Bytes <= 0 || saved.Summary.Dirty || saved.Summary.Kind != "file" {
		t.Fatalf("save result: %+v", saved)
	}
	if _, err := os.Stat(projectPath); err != nil {
		t.Fatal(err)
	}

	// Export PNG and ZIP with explicit destinations and verified hashes.
	pngPath := filepath.Join(dir, "page-1.png")
	res, herr, _, _ = call(t, svc, ipc.Request{ID: "png", Method: MethodExportPagePNG, Args: args(t, map[string]any{"pageIndex": 0, "dest": pngPath, "strict": false}), DocumentID: saved.Summary.ProjectID, Generation: saved.Summary.Generation, ExpectedRevision: saved.Summary.Revision})
	if herr != nil {
		t.Fatalf("export png: %v", herr)
	}
	if exp := res.(ExportResult); exp.Pages != 1 || exp.Bytes <= 0 || exp.SHA256 == "" {
		t.Fatalf("png export: %+v", exp)
	}
	pngBytes, err := os.ReadFile(pngPath)
	if err != nil || !bytes.HasPrefix(pngBytes, []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("png output invalid: %v", err)
	}

	zipPath := filepath.Join(dir, "chapter.zip")
	res, herr, _, events := call(t, svc, ipc.Request{ID: "zip", Method: MethodExportZIP, Args: args(t, map[string]any{"dest": zipPath, "strict": false, "jobId": "job-1"}), DocumentID: saved.Summary.ProjectID, Generation: saved.Summary.Generation, ExpectedRevision: saved.Summary.Revision})
	if herr != nil {
		t.Fatalf("export zip: %v", herr)
	}
	if exp := res.(ExportResult); exp.Pages != 2 || exp.Bytes <= 0 || exp.SHA256 == "" {
		t.Fatalf("zip export: %+v", exp)
	}
	zipBytes, err := os.ReadFile(zipPath)
	if err != nil || !bytes.HasPrefix(zipBytes, []byte("PK")) {
		t.Fatalf("zip output invalid: %v", err)
	}
	if len(events) == 0 || events[len(events)-1].Type != "export.terminal" || events[len(events)-1].JobID != "job-1" {
		t.Fatalf("export events: %+v", events)
	}

	// Close, then reopen the saved file: the edit must persist.
	_, herr, _, _ = call(t, svc, ipc.Request{ID: "close", Method: MethodCloseDocument, Args: args(t, map[string]any{"force": true})})
	if herr != nil {
		t.Fatalf("close: %v", herr)
	}
	res, herr, _, _ = call(t, svc, ipc.Request{ID: "open", Method: MethodOpenFile, Args: args(t, map[string]any{"path": projectPath, "force": true})})
	if herr != nil {
		t.Fatalf("reopen: %v", herr)
	}
	reopened := res.(SelectionResult).Summary
	if reopened.PageCount != 2 || reopened.ActivePath != projectPath || reopened.Title != filepath.Base(projectPath) {
		t.Fatalf("reopened summary: %+v", reopened)
	}
	res, _, _, _ = call(t, svc, ipc.Request{ID: "pl", Method: MethodPageList})
	if got := res.([]PageView)[0].Boxes[0].Text; got != "Lưu nhé" {
		t.Fatalf("reopened text = %q", got)
	}

	// Missing file is a typed not-found error and preserves the active document.
	_, herr, _, _ = call(t, svc, ipc.Request{ID: "missing", Method: MethodOpenFile, Args: args(t, map[string]any{"path": filepath.Join(dir, "nope.khungthoai"), "force": true})})
	if herr == nil || herr.Code != ipc.CodeNotFound {
		t.Fatalf("missing file: %v", herr)
	}
	res, _, _, _ = call(t, svc, ipc.Request{ID: "still", Method: MethodDocumentSummary})
	if res.(DocumentSummary).ActivePath != projectPath {
		t.Fatal("failed open changed active document")
	}
}

func TestDirtyTransitionResolveAndShutdown(t *testing.T) {
	dir := t.TempDir()
	svc := New(Options{UserDataDir: filepath.Join(dir, "profile"), DisableAI: true})
	res, herr, _, _ := call(t, svc, ipc.Request{ID: "s", Method: MethodOpenSample, Args: args(t, map[string]any{"force": true})})
	if herr != nil {
		t.Fatal(herr)
	}
	sum := res.(SelectionResult).Summary
	res, herr, _, _ = call(t, svc, ipc.Request{ID: "e", Method: MethodApplyCommand, Args: args(t, map[string]any{"command": map[string]any{"type": "delete_box", "pageIndex": 0, "boxId": "22222222-2222-4222-8222-000000000001"}}), DocumentID: sum.ProjectID, Generation: sum.Generation, ExpectedRevision: sum.Revision})
	if herr != nil {
		t.Fatal(herr)
	}
	// Switching to a new project while dirty must ask for confirmation and keep the edit.
	_, herr, _, _ = call(t, svc, ipc.Request{ID: "new", Method: MethodNewProject})
	if herr == nil || herr.Code != ipc.CodeNeedsConfirm {
		t.Fatalf("dirty guard: %v", herr)
	}
	res, _, _, _ = call(t, svc, ipc.Request{ID: "sum", Method: MethodDocumentSummary})
	if sum := res.(DocumentSummary); sum.PendingTransition != "new_project" || !sum.Dirty {
		t.Fatalf("pending transition: %+v", sum)
	}
	// Cancel transition keeps the document, then shutdown closes cleanly.
	svc.Controller().CancelTransition()
	res, herr, _, _ = call(t, svc, ipc.Request{ID: "shutdown", Method: MethodShutdown})
	if herr != nil || res.(map[string]bool)["closed"] != true {
		t.Fatalf("shutdown: %+v err=%v", res, herr)
	}
	_, herr, _, _ = call(t, svc, ipc.Request{ID: "after", Method: MethodHealth})
	if herr == nil || herr.Code != ipc.CodeShutdown {
		t.Fatalf("request after shutdown: %v", herr)
	}

	// Settings are served before shutdown; they only carry mode labels, never secret values.
	svc2 := New(Options{UserDataDir: filepath.Join(dir, "profile2"), DisableAI: true})
	defer svc2.Controller().Shutdown()
	setRes, setErr, _, _ := call(t, svc2, ipc.Request{ID: "set", Method: MethodSettings})
	if setErr != nil {
		t.Fatalf("settings: %v", setErr)
	}
	if strings.Contains(setRes.(settingsResult).VaultMode, "sk-") {
		t.Fatal("unexpected secret material in settings")
	}
}

func TestPreviewLifetimeAndCursor(t *testing.T) {
	svc := New(Options{UserDataDir: t.TempDir(), DisableAI: true})
	defer svc.Controller().Shutdown()
	res, herr, _, _ := call(t, svc, ipc.Request{ID: "open", Method: MethodOpenSample, Args: args(t, map[string]any{"force": true})})
	if herr != nil {
		t.Fatal(herr)
	}
	sum := res.(SelectionResult).Summary
	var previous string
	for i := 0; i < 20; i++ {
		res, herr, _, _ := call(t, svc, ipc.Request{ID: "preview", Method: MethodRenderPreview, Args: args(t, map[string]any{"pageIndex": i % 2}), DocumentID: sum.ProjectID, Generation: sum.Generation, ExpectedRevision: sum.Revision})
		if herr != nil {
			t.Fatal(herr)
		}
		token := res.(PreviewResult).Token
		if svc.AttachmentCount() != 1 {
			t.Fatal("only latest preview may be retained")
		}
		if previous != "" {
			if _, ok := svc.LookupAttachment(previous, sum.ProjectID, sum.Generation, sum.Revision); ok {
				t.Fatal("retained obsolete preview")
			}
		}
		if _, ok := svc.LookupAttachment(token, "", 0, 0); ok {
			t.Fatal("lookup without identity")
		}
		previous = token
	}
	_, herr, _, _ = call(t, svc, ipc.Request{ID: "wrong", Method: MethodRenderPreview, Args: args(t, map[string]any{"pageIndex": 0}), DocumentID: "other doc", Generation: sum.Generation, ExpectedRevision: sum.Revision})
	if herr == nil || herr.Code != ipc.CodeStaleRevision {
		t.Fatalf("wrong document accepted: %v", herr)
	}
	_, herr, _, _ = call(t, svc, ipc.Request{ID: "close", Method: MethodCloseDocument, Args: args(t, map[string]any{"force": true})})
	if herr != nil {
		t.Fatal(herr)
	}
	if svc.AttachmentCount() != 0 {
		t.Fatal("close retained preview")
	}
	_, herr, _, _ = call(t, svc, ipc.Request{ID: "reopen", Method: MethodOpenSample, Args: args(t, map[string]any{"force": true})})
	if herr != nil {
		t.Fatal(herr)
	}
	if _, ok := svc.LookupAttachment(previous, sum.ProjectID, sum.Generation, sum.Revision); ok {
		t.Fatal("reopen retained old preview")
	}
}
