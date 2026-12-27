package ui

import (
	"github.com/wiothemilo-lang/Nixio/internal/appcore"
	"github.com/wiothemilo-lang/Nixio/internal/domain"
)

// RenderSyntheticMangaPage keeps the Gio test helper stable; the fixture lives in appcore
// so the headless core can serve the same offline sample without importing Gio.
func RenderSyntheticMangaPage(width, height, seed int) []byte {
	return appcore.RenderSyntheticMangaPage(width, height, seed)
}

// BuildOfflineSampleProject creates the 2-page offline practice chapter shared with the core.
func BuildOfflineSampleProject() domain.Project {
	return appcore.BuildOfflineSampleProject()
}
