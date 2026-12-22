//go:build fyne && (linux || windows || darwin)

package main

import (
	"log/slog"
	"path/filepath"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/dialog"

	core "github.com/goflasher/goflasher/internal/app"
	"github.com/goflasher/goflasher/internal/i18n"
	"github.com/goflasher/goflasher/internal/image"
	"github.com/goflasher/goflasher/internal/osinfo"
)

// imagePickerLabels holds the localized text shown by the image chooser.
type imagePickerLabels struct {
	Title   string
	Accept  string
	Dismiss string
	Filter  string
}

func (c *guiController) chooseImage() {
	c.view.choose.Disable()
	labels := imagePickerLabels{
		Title:   c.tr.T("picker.image.title"),
		Accept:  c.tr.T("picker.image.accept"),
		Dismiss: c.tr.T("action.cancel"),
		Filter:  c.tr.T("filter.images"),
	}
	openImage(c.view.window, labels, func(path string, err error) {
		// A write or format can start while a non-modal picker is open; its
		// lock then stays in force.
		if !c.busy() {
			c.view.choose.Enable()
		}
		if err != nil {
			dialog.ShowError(err, c.view.window)
			return
		}
		if path != "" {
			c.detectImage(path)
		}
	})
}

// detection is everything read from a newly chosen image. System and systemErr
// are for display only.
type detection struct {
	info      image.Info
	system    osinfo.System
	systemErr error
}

func (c *guiController) detectImage(path string) {
	// A write keeps the image it was started with.
	if writingState(c.machine.State()) {
		return
	}
	// A generation makes the most recent choice authoritative: a large image
	// can take longer to identify than one chosen after it.
	c.detectGeneration++
	generation := c.detectGeneration
	// Registered before any record mentions path, including Detect's errors.
	c.history.RedactDir(filepath.Dir(path))
	go func() {
		var found detection
		err := c.runRecovered("image detection", func() (err error) {
			found.info, err = image.Detect(path)
			if err == nil && identifiable(found.info) {
				found.system, found.systemErr = osinfo.IdentifyFile(path)
			}
			return err
		})
		fyne.Do(func() { c.finishDetection(generation, found, err) })
	}()
}

// finishDetection runs on the Fyne thread and drops results for a superseded
// choice or one overtaken by the start of a write.
func (c *guiController) finishDetection(generation uint64, found detection, err error) {
	if generation != c.detectGeneration {
		return
	}
	if err != nil {
		c.logEvent(slog.LevelError, "log.error", err)
		dialog.ShowError(err, c.view.window)
		return
	}
	c.image = found
	info, system := found.info, found.system
	c.view.imagePath.SetText(info.Path)
	c.view.imageInfo.SetText(c.imageDetails())
	c.leaveFinishedState()
	advanceSelection(c.machine, c.selected.Path != "", core.DeviceSelected, core.ImageSelected)
	c.logEvent(slog.LevelInfo, "log.image", filepath.Base(info.Path))
	c.logger.Debug("image detected", "image", info.Path, "format", info.Format, "compression", info.Compression, "size", info.CompressedSize, "uncompressed_size", info.UncompressedSize)
	c.logger.Debug("operating system identified", "system", system.Summary(), "label", system.Label, "editions", len(system.Editions), "error", found.systemErr)
}

// imageDetails describes the selected image in the current language.
func (c *guiController) imageDetails() string {
	info := c.image.info
	if info.Path == "" {
		return c.tr.T("image.empty")
	}
	details := c.tr.T("image.details", info.Format, info.Compression, float64(info.CompressedSize)/(1<<20))
	if identifiable(info) {
		details += "\n" + systemDetails(c.tr, c.image.system, c.image.systemErr)
	}
	return details
}

// identifiable reports whether the image is an ISO osinfo can read in place.
// Compressed images would have to be decoded in full first, so they are left
// unidentified.
func identifiable(info image.Info) bool {
	return info.Format == image.FormatISO && info.Compression == image.CompressionNone
}

// systemDetails describes the identified operating system for the image
// panel. It is display text only and never steers how the image is written.
func systemDetails(tr i18n.Localizer, system osinfo.System, err error) string {
	if err != nil || !system.Known() {
		return tr.T("image.os.unknown")
	}
	text := tr.T("image.os", system.Summary())
	if len(system.Editions) != 0 {
		text += "\n" + tr.T("image.os.editions", strings.Join(system.Editions, ", "))
	}
	return text
}
