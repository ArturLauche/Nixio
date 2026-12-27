package storage

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

// Handoff package limits and profiles mirror src/handoff.js. The directory validator
// accepts only uncompressed, contiguous, duplicate-free stored ZIPs so an untrusted
// archive can never expand or alias entries before the project parser sees them.
const (
	HandoffPackageLimit  = 128 * 1024 * 1024
	HandoffManifestLimit = 16384
	HandoffExtraLimit    = 4 * 1024 * 1024
	HandoffAssetLimit    = 1 * 1024 * 1024
	handoffProjectName   = "chapter.khungthoai"
	HandoffManifestName  = "manifest.json"
	handoffMaxEntries    = 32
	handoffMaxNameBytes  = 80
)

var ErrInvalidHandoff = errors.New("INVALID_HANDOFF")

// HandoffProfiles maps a handoff kind to the optional extra JSON files it carries.
var HandoffProfiles = map[string][]string{
	"translator": {"script", "series"},
	"redrawer":   {"qa"},
	"letterer":   {"script", "fonts"},
	"reviewer":   {"qa", "script"},
	"backup":     {"script", "qa", "series", "fonts"},
}

var handoffEntries = []string{handoffProjectName, "script.json", "series.json", "qa.json", "fonts.json"}

var (
	handoffFontAsset = regexp.MustCompile(`^(?:baloo-2-(?:600|800)|be-vietnam-pro-(?:400|700)|mali-(?:400|600)|patrick-hand-400)-(?:latin|latin-ext|vietnamese)\.woff2$`)
	handoffFontOFL   = regexp.MustCompile(`^(?:baloo2|bevietnampro|patrickhand|mali)-OFL\.txt$`)
)

// HandoffDirectory is the validated content map of a stored handoff archive.
type HandoffDirectory struct {
	Files map[string][]byte
}

// HandoffManifest is the manifest.json payload.
type HandoffManifest struct {
	Version int             `json:"version"`
	Kind    string          `json:"kind"`
	Records []HandoffRecord `json:"records"`
}

type HandoffRecord struct {
	Name   string `json:"name"`
	Size   int    `json:"size"`
	SHA256 string `json:"sha256"`
}

// HandoffNameAllowed reports whether a name belongs to the handoff allowlist.
func HandoffNameAllowed(name string) bool {
	for _, entry := range handoffEntries {
		if name == entry {
			return true
		}
	}
	return handoffFontAsset.MatchString(name) || handoffFontOFL.MatchString(name)
}

func handoffLimitFor(name string) int {
	switch name {
	case handoffProjectName:
		return HandoffPackageLimit
	case HandoffManifestName:
		return HandoffManifestLimit
	default:
		return HandoffExtraLimit
	}
}

// ValidateHandoffDirectory parses and validates a stored ZIP directory without using
// archive/zip normalization. It rejects traversal names, duplicates, compression,
// data descriptors, gaps and trailing data.
func ValidateHandoffDirectory(data []byte) (HandoffDirectory, error) {
	if len(data) < 22 || len(data) > HandoffPackageLimit {
		return HandoffDirectory{}, ErrInvalidHandoff
	}
	u16 := func(p int) int { return int(binary.LittleEndian.Uint16(data[p : p+2])) }
	u32 := func(p int) uint32 { return binary.LittleEndian.Uint32(data[p : p+4]) }
	end := len(data) - 22
	if u32(end) != 0x06054b50 || u32(end+4) != 0 || u16(end+20) != 0 {
		return HandoffDirectory{}, ErrInvalidHandoff
	}
	count := u16(end + 10)
	if count < 2 || count > handoffMaxEntries || count != u16(end+8) {
		return HandoffDirectory{}, ErrInvalidHandoff
	}
	start := int(u32(end + 16))
	if start < 0 || start+int(u32(end+12)) != end {
		return HandoffDirectory{}, ErrInvalidHandoff
	}
	files := make(map[string][]byte, count-1)
	pos := start
	local := 0
	for i := 0; i < count; i++ {
		if pos+46 > end || u32(pos) != 0x02014b50 || int(u32(pos+42)) != local || u32(pos+8) != 0 {
			return HandoffDirectory{}, ErrInvalidHandoff
		}
		size := int(u32(pos + 20))
		nameLen := u16(pos + 28)
		if u32(pos+30) != 0 || u16(pos+34) != 0 || nameLen > handoffMaxNameBytes || size != int(u32(pos+24)) {
			return HandoffDirectory{}, ErrInvalidHandoff
		}
		name := string(data[pos+46 : pos+46+nameLen])
		if nameLen != len(name) || (name != HandoffManifestName && !HandoffNameAllowed(name)) {
			return HandoffDirectory{}, ErrInvalidHandoff
		}
		if _, dup := files[name]; dup {
			return HandoffDirectory{}, ErrInvalidHandoff
		}
		dataStart := local + 30 + nameLen
		if dataStart+size > start || local+30 > len(data) ||
			u32(local) != 0x04034b50 || u32(local+6) != 0 || u16(local+28) != 0 ||
			u16(local+26) != nameLen || u32(local+14) != u32(pos+16) ||
			u32(local+18) != uint32(size) || u32(local+22) != uint32(size) ||
			string(data[local+30:dataStart]) != name {
			return HandoffDirectory{}, ErrInvalidHandoff
		}
		if size <= 0 || size > handoffLimitFor(name) {
			return HandoffDirectory{}, ErrInvalidHandoff
		}
		entry := make([]byte, size)
		copy(entry, data[dataStart:dataStart+size])
		files[name] = entry
		pos += 46 + nameLen
		local = dataStart + size
	}
	if pos != end || local != start {
		return HandoffDirectory{}, ErrInvalidHandoff
	}
	if _, ok := files[HandoffManifestName]; !ok {
		return HandoffDirectory{}, ErrInvalidHandoff
	}
	if _, ok := files[handoffProjectName]; !ok {
		return HandoffDirectory{}, ErrInvalidHandoff
	}
	return HandoffDirectory{Files: files}, nil
}

// ParseHandoffManifest validates manifest fields and verifies every record against
// the archived bytes (name, size and SHA-256), rejecting duplicates and unknown kinds.
func (d HandoffDirectory) ParseHandoffManifest() (HandoffManifest, error) {
	raw, ok := d.Files[HandoffManifestName]
	if !ok {
		return HandoffManifest{}, ErrInvalidHandoff
	}
	var manifest HandoffManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return HandoffManifest{}, ErrInvalidHandoff
	}
	if manifest.Version != 1 {
		return HandoffManifest{}, ErrInvalidHandoff
	}
	if _, ok := HandoffProfiles[manifest.Kind]; !ok {
		return HandoffManifest{}, ErrInvalidHandoff
	}
	if len(manifest.Records) != len(d.Files)-1 {
		return HandoffManifest{}, ErrInvalidHandoff
	}
	seen := make(map[string]bool, len(manifest.Records))
	for _, record := range manifest.Records {
		data, present := d.Files[record.Name]
		if record.Name == HandoffManifestName || !HandoffNameAllowed(record.Name) || !present || seen[record.Name] {
			return HandoffManifest{}, ErrInvalidHandoff
		}
		seen[record.Name] = true
		if len(data) != record.Size {
			return HandoffManifest{}, ErrInvalidHandoff
		}
		sum := sha256.Sum256(data)
		if !strings.EqualFold(hex.EncodeToString(sum[:]), record.SHA256) {
			return HandoffManifest{}, ErrInvalidHandoff
		}
	}
	return manifest, nil
}
