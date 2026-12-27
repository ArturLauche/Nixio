// Package desktopapi is the narrow, versioned facade the Rust shell talks to.
// It wraps appcore use cases with DTOs so no UI, transport or document engine
// type leaks across the process boundary.
package desktopapi

import (
	"encoding/json"

	"github.com/wiothemilo-lang/Nixio/internal/appcore"
	"github.com/wiothemilo-lang/Nixio/internal/domain"
)

// ServiceVersion is the core build identity reported in the handshake.
const ServiceVersion = "nixio-core dev"

// Method names are stable wire strings listed in contracts/desktop-v1.
const (
	MethodHandshake       = "handshake"
	MethodOpenFile        = "open_file"
	MethodImportPaths     = "import_paths"
	MethodOpenSample      = "open_sample"
	MethodNewProject      = "new_project"
	MethodCloseDocument   = "close_document"
	MethodResolveTrans    = "resolve_transition"
	MethodSaveProject     = "save_project"
	MethodSaveRecovery    = "save_recovery"
	MethodDocumentSummary = "document_summary"
	MethodPageList        = "page_list"
	MethodSelectPage      = "select_page"
	MethodApplyCommand    = "apply_command"
	MethodUndo            = "undo"
	MethodRedo            = "redo"
	MethodRenderPreview   = "render_preview"
	MethodExportPagePNG   = "export_page_png"
	MethodExportZIP       = "export_chapter_zip"
	MethodWorkerStatus    = "worker_status"
	MethodWorkerProbe     = "worker_probe"
	MethodRecentPaths     = "recent_paths"
	MethodTogglePin       = "toggle_pin"
	MethodSettings        = "settings_get"
	MethodHealth          = "health"
	MethodShutdown        = "shutdown"
)

// Capabilities is the complete list of methods implemented by this core build.
var Capabilities = []string{
	MethodHandshake, MethodOpenFile, MethodImportPaths, MethodOpenSample, MethodNewProject,
	MethodCloseDocument, MethodResolveTrans, MethodSaveProject, MethodSaveRecovery,
	MethodDocumentSummary, MethodPageList, MethodSelectPage, MethodApplyCommand,
	MethodUndo, MethodRedo, MethodRenderPreview, MethodExportPagePNG, MethodExportZIP,
	MethodWorkerStatus, MethodWorkerProbe, MethodRecentPaths, MethodTogglePin,
	MethodSettings, MethodHealth, MethodShutdown,
}

// HandshakeResult negotiates protocol and reports capability/worker state.
type HandshakeResult struct {
	ProtocolMajor int                        `json:"protocolMajor"`
	ProtocolMinor int                        `json:"protocolMinor"`
	CoreVersion   string                     `json:"coreVersion"`
	BuildSHA      string                     `json:"buildSha"`
	Capabilities  []string                   `json:"capabilities"`
	Worker        appcore.WorkerCapabilities `json:"worker"`
	ProfileMode   string                     `json:"profileMode"`
}

// DocumentSummary is the compact state of the active document.
type DocumentSummary struct {
	ProjectID          string `json:"projectId"`
	Title              string `json:"title"`
	ActivePath         string `json:"activePath,omitempty"`
	Kind               string `json:"kind"`
	PageCount          int    `json:"pageCount"`
	CurrentPage        int    `json:"currentPage"`
	Generation         int64  `json:"generation"`
	Revision           int64  `json:"revision"`
	SavedRevision      int64  `json:"savedRevision"`
	RecoveryStatus     string `json:"recoveryStatus"`
	Dirty              bool   `json:"dirty"`
	CanUndo            bool   `json:"canUndo"`
	CanRedo            bool   `json:"canRedo"`
	PendingTransition  string `json:"pendingTransition,omitempty"`
	PendingDescription string `json:"pendingDescription,omitempty"`
}

// BoxView is a read-only projection of one dialogue box.
type BoxView struct {
	ID          string      `json:"id"`
	Text        string      `json:"text"`
	Rect        domain.Rect `json:"rect"`
	FontSize    float64     `json:"fontSize"`
	Font        string      `json:"font"`
	Color       string      `json:"color"`
	Align       string      `json:"align"`
	Bold        bool        `json:"bold"`
	Italic      bool        `json:"italic"`
	Vertical    bool        `json:"vertical"`
	Rotation    float64     `json:"rotation"`
	Fill        bool        `json:"fill"`
	FillShape   string      `json:"fillShape"`
	Cleanup     bool        `json:"cleanup"`
	Speaker     string      `json:"speaker,omitempty"`
	Source      string      `json:"source,omitempty"`
	ScriptState string      `json:"scriptState,omitempty"`
	Notes       string      `json:"notes,omitempty"`
}

// LayerView is a read-only projection of one page layer.
type LayerView struct {
	Index   int     `json:"index"`
	ID      string  `json:"id"`
	Kind    string  `json:"kind"`
	Name    string  `json:"name"`
	Visible bool    `json:"visible"`
	Opacity float64 `json:"opacity"`
	Locked  bool    `json:"locked"`
}

// PageView is a read-only projection of one page without image bytes.
type PageView struct {
	Index  int         `json:"index"`
	ID     string      `json:"id"`
	Name   string      `json:"name"`
	Width  int         `json:"width"`
	Height int         `json:"height"`
	Boxes  []BoxView   `json:"boxes"`
	Layers []LayerView `json:"layers"`
}

// SelectionResult is returned by document mutations and history steps.
type SelectionResult struct {
	Summary   DocumentSummary `json:"summary"`
	Changed   bool            `json:"changed"`
	UndoToken string          `json:"undoToken,omitempty"`
	NoOp      bool            `json:"noOp,omitempty"`
}

// SaveResult reports a committed project file.
type SaveResult struct {
	Version int             `json:"version"`
	Bytes   int64           `json:"bytes"`
	Summary DocumentSummary `json:"summary"`
}

// PreviewResult describes a preview binary attachment; the bytes travel in a FrameBinary
// frame with the same request ID and token.
type PreviewResult struct {
	Token  string `json:"token"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Bytes  int    `json:"bytes"`
	SHA256 string `json:"sha256"`
}

// ExportResult reports one completed export.
type ExportResult struct {
	Pages  int    `json:"pages"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256,omitempty"`
}

// CommandDTO is a closed union. Unknown types are rejected with ERR_INVALID_ARGS.
type CommandDTO struct {
	Type       string        `json:"type"`
	PageIndex  int           `json:"pageIndex"`
	BoxID      string        `json:"boxId,omitempty"`
	Text       string        `json:"text,omitempty"`
	Group      string        `json:"group,omitempty"`
	Delta      float64       `json:"delta,omitempty"`
	Rect       *domain.Rect  `json:"rect,omitempty"`
	Rotation   *float64      `json:"rotation,omitempty"`
	Style      *domain.Style `json:"style,omitempty"`
	LayerIndex *int          `json:"layerIndex,omitempty"`
	Opacity    *float64      `json:"opacity,omitempty"`
}

type openFileArgs struct {
	Path  string `json:"path"`
	Force bool   `json:"force"`
}

type forceArgs struct {
	Force bool `json:"force"`
}

type importPathsArgs struct {
	Paths        []string `json:"paths"`
	Direction    string   `json:"direction"`
	ReverseOrder bool     `json:"reverseOrder"`
}

type resolveTransitionArgs struct {
	SaveFirst bool   `json:"saveFirst"`
	SaveDest  string `json:"saveDest"`
}

type saveProjectArgs struct {
	Dest string `json:"dest"`
}

type selectPageArgs struct {
	Index int `json:"index"`
}

type applyCommandArgs struct {
	Command CommandDTO `json:"command"`
}

type renderPreviewArgs struct {
	PageIndex int  `json:"pageIndex"`
	Strict    bool `json:"strict"`
}

type exportPageArgs struct {
	PageIndex int    `json:"pageIndex"`
	Dest      string `json:"dest"`
	Strict    bool   `json:"strict"`
}

type exportZipArgs struct {
	Dest    string `json:"dest"`
	Profile string `json:"profile"`
	Strict  bool   `json:"strict"`
	JobID   string `json:"jobId"`
}

type togglePinArgs struct {
	Path string `json:"path"`
}

type settingsResult struct {
	DocKind        string   `json:"docKind"`
	RecentPaths    []string `json:"recentPaths"`
	ToolActive     int      `json:"toolActive"`
	ToolTotal      int      `json:"toolTotal"`
	VaultMode      string   `json:"vaultMode"`
	WorkerReady    bool     `json:"workerReady"`
	Locale         string   `json:"locale"`
	AiEnabled      bool     `json:"aiEnabled"`
	DemoMode       bool     `json:"demoMode"`
	PermissionMode string   `json:"permissionMode"`
	Provider       string   `json:"provider"`
	Model          string   `json:"model"`
}

type healthResult struct {
	OK           bool   `json:"ok"`
	CoreVersion  string `json:"coreVersion"`
	Protocol     string `json:"protocol"`
	WorkerReady  bool   `json:"workerReady"`
	DocumentOpen bool   `json:"documentOpen"`
	Revision     int64  `json:"revision"`
	Generation   int64  `json:"generation"`
}

func decodeArgs(raw json.RawMessage, target any) error {
	if len(raw) == 0 {
		raw = json.RawMessage("{}")
	}
	return json.Unmarshal(raw, target)
}
