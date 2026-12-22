//go:build fyne && (linux || windows || darwin)

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	core "github.com/goflasher/goflasher/internal/app"
	"github.com/goflasher/goflasher/internal/device"
	"github.com/goflasher/goflasher/internal/i18n"
	"github.com/goflasher/goflasher/internal/image"
	"github.com/goflasher/goflasher/internal/osinfo"
	"github.com/goflasher/goflasher/internal/progress"
)

func detected(path string) detection {
	return detection{info: image.Info{Path: path, Format: image.FormatIMG, Compression: image.CompressionNone}}
}

func TestDetectionKeepsNewestChoice(t *testing.T) {
	c := newTestController(t)
	c.detectGeneration = 2
	c.finishDetection(2, detected("/images/new.img"), nil)
	c.finishDetection(1, detected("/images/old.img"), nil)
	c.finishDetection(1, detection{}, errors.New("stale failure"))
	if c.image.info.Path != "/images/new.img" || c.view.imagePath.Text != "/images/new.img" {
		t.Fatalf("image = %q, shown %q", c.image.info.Path, c.view.imagePath.Text)
	}
	if c.view.window.Canvas().Overlays().Top() != nil {
		t.Fatal("a superseded detection reported its error")
	}
}

func TestStartedWriteIgnoresPendingAndNewDetections(t *testing.T) {
	c, _ := selectionFixture(t, core.DeviceSelected, core.Ready)
	c.detectGeneration = 1
	var state core.State
	onGUI(func() {
		c.startWrite()
		state = c.machine.State()
		c.finishDetection(1, detected("/images/late.img"), nil)
		c.detectImage("/images/during-write.img")
	})
	if state != core.Confirming {
		t.Fatalf("state after Start = %s, want Confirming", state)
	}
	if c.image.info.Path != "/images/test.img" {
		t.Fatalf("image changed under a started write: %q", c.image.info.Path)
	}
	if c.detectGeneration != 2 {
		t.Fatal("a detection was started during a write")
	}
	// The fixture image does not exist, so the preview fails by itself.
	waitFor(t, func() bool { return c.machine.State() == core.Ready })
}

func TestDetectImageSelectsFile(t *testing.T) {
	c := newTestController(t)
	path := filepath.Join(t.TempDir(), "disk.img")
	if err := os.WriteFile(path, []byte("raw image payload"), 0o600); err != nil {
		t.Fatal(err)
	}
	onGUI(func() { c.detectImage(path) })
	waitFor(t, func() bool { return c.image.info.Path == path })
	if got := c.machine.State(); got != core.ImageSelected {
		t.Fatalf("state = %s, want ImageSelected", got)
	}
}

func TestNewImageClearsFinishedRun(t *testing.T) {
	for name, states := range map[string][]core.State{
		"completed": {core.DeviceSelected, core.Ready, core.Confirming, core.Unmounting, core.Writing, core.Flushing, core.Completed},
		"cancelled": {core.DeviceSelected, core.Ready, core.Confirming, core.Cancelled},
		"failed":    {core.DeviceSelected, core.Ready, core.Confirming, core.Failed},
	} {
		c, _ := selectionFixture(t, states...)
		c.view.start.SetText(c.tr.T(startActionKey(c.machine.State())))
		c.showOutcome(func() { c.view.status.Set(toneFailed, "previous outcome") })
		c.view.bar.SetValue(1)
		c.finishDetection(c.detectGeneration, detected("/images/other.img"), nil)
		if got := c.machine.State(); got != core.Ready {
			t.Errorf("%s: state = %s, want Ready", name, got)
		}
		if c.view.start.Text != c.tr.T("action.start") {
			t.Errorf("%s: start button = %q", name, c.view.start.Text)
		}
		if c.view.status.Text != c.tr.T("status.ready") || c.view.status.tone != toneReady || c.view.bar.Value != 0 {
			t.Errorf("%s: status %q (tone %d), bar %v survived", name, c.view.status.Text, c.view.status.tone, c.view.bar.Value)
		}
	}
}

func TestLanguageChangeKeepsIdentifiedSystem(t *testing.T) {
	c := newTestController(t)
	found := detection{
		info:   image.Info{Path: "/images/fedora.iso", Format: image.FormatISO, Compression: image.CompressionNone},
		system: osinfo.System{Family: osinfo.Linux, Name: "Fedora Workstation", Version: "44"},
	}
	c.finishDetection(c.detectGeneration, found, nil)
	c.setLanguage(i18n.TraditionalChinese)
	if got := c.view.imageInfo.Text; !strings.Contains(got, "作業系統：Fedora Workstation 44") || !strings.Contains(got, "映像格式：iso") {
		t.Fatalf("image details after language change = %q", got)
	}
}

// recordingFormatter reports which device a confirmed format was given.
type recordingFormatter struct {
	device.Backend
	target chan device.Device
}

func (f *recordingFormatter) FormatFAT32(_ context.Context, d device.Device, _ string, _ chan<- progress.Update) error {
	f.target <- d
	return errors.New("test format stopped")
}

func TestFormatErasesTheConfirmedDevice(t *testing.T) {
	c, confirmed := selectionFixture(t, core.DeviceSelected, core.Ready)
	formatter := &recordingFormatter{target: make(chan device.Device, 1)}
	c.backend = formatter
	other := confirmed
	other.ID, other.Path, other.Serial = "usb-2", "/dev/sdy", "S2"
	onGUI(func() {
		c.formatDevice()
		c.selected = other // a hotplug scan while the dialog is open
		test.Tap(overlayButton(t, c, c.tr.T("format.confirm.accept")))
	})
	if got := <-formatter.target; got.ID != confirmed.ID {
		t.Fatalf("formatted %s, but the dialog described %s", got.ID, confirmed.ID)
	}
	waitFor(t, func() bool { return c.operation == operationNone })
}

// overlayButton finds a button by its label in the topmost dialog.
func overlayButton(t *testing.T, c *guiController, label string) *widget.Button {
	t.Helper()
	for _, object := range test.LaidOutObjects(c.view.window.Canvas().Overlays().Top()) {
		if button, ok := object.(*widget.Button); ok && button.Text == label {
			return button
		}
	}
	t.Fatalf("no dialog button %q", label)
	return nil
}

func TestTooltipNamesIconButtonWhileHovered(t *testing.T) {
	c := newTestController(t)
	c.view.window.Resize(fyne.NewSize(600, 500))
	button := c.view.settings
	onGUI(func() { button.MouseIn(nil) })
	waitFor(t, c.view.tips.visible)
	if got := c.view.tips.text.Text; got != c.tr.T("action.settings") {
		t.Fatalf("tooltip = %q", got)
	}
	onGUI(button.MouseOut)
	if c.view.tips.visible() {
		t.Fatal("tooltip stayed after the pointer left")
	}
	// Leaving before the delay must cancel the pending tooltip.
	onGUI(func() { button.MouseIn(nil); button.MouseOut() })
	time.Sleep(tooltipDelay + 50*time.Millisecond)
	onGUI(func() {})
	if c.view.tips.visible() {
		t.Fatal("tooltip appeared after the pointer left")
	}
}

func TestNewDeviceClearsFinishedRunButRescanKeepsIt(t *testing.T) {
	c, d := selectionFixture(t, core.DeviceSelected, core.Ready, core.Confirming, core.Unmounting, core.Writing, core.Flushing, core.Completed)
	c.bindActions()
	c.showWriteSuccess(core.RunResult{})
	other := d
	other.ID, other.Path, other.Serial = "usb-2", "/dev/sdy", "S2"

	c.showDevices([]device.Device{d, other}, device.ScanReport{})
	if c.view.status.Text != c.tr.T("status.complete") || c.view.start.Text != c.tr.T("action.restart") {
		t.Fatalf("a rescan cleared the outcome: status %q, start %q", c.view.status.Text, c.view.start.Text)
	}

	c.view.deviceSelect.SetSelected(deviceDisplay(other))
	if c.selected.ID != other.ID || c.machine.State() != core.Ready {
		t.Fatalf("selected %q in state %s", c.selected.ID, c.machine.State())
	}
	if c.view.status.Text != c.tr.T("status.ready") || c.view.start.Text != c.tr.T("action.start") || c.view.bar.Value != 0 {
		t.Fatalf("outcome of the previous device survived: status %q, start %q, bar %v", c.view.status.Text, c.view.start.Text, c.view.bar.Value)
	}
}

func TestLanguageChangeTranslatesOutcome(t *testing.T) {
	zh := i18n.New("zh-TW")
	for name, tc := range map[string]struct {
		last            core.State
		show            func(*guiController)
		status, metrics string
		tone            statusTone
	}{
		"write complete": {core.Completed, func(c *guiController) { c.showWriteSuccess(core.RunResult{Elapsed: time.Minute}) },
			zh.T("status.complete"), zh.T("metrics.complete", 0.0, time.Minute), toneReady},
		"write failed": {core.Failed, func(c *guiController) { c.showWriteFailure(errors.New("disk unavailable")) },
			zh.T("status.failed", "disk unavailable"), zh.T("metrics.empty"), toneFailed},
		"write cancelled": {core.Cancelled, func(c *guiController) { c.showWriteFailure(context.Canceled) },
			zh.T("status.cancelled"), zh.T("metrics.empty"), toneWarning},
		"format failed": {core.Ready, func(c *guiController) { c.finishFormat(errors.New("disk unavailable")) },
			zh.T("status.failed", "disk unavailable"), zh.T("metrics.formatting", 0), toneFailed},
	} {
		c, _ := selectionFixture(t, core.DeviceSelected, core.Ready)
		if tc.last != core.Ready {
			c.machine = stateMachineAt(t, core.DeviceSelected, core.Ready, core.Confirming, core.Unmounting, core.Writing, core.Flushing)
			if tc.last == core.Cancelled {
				c.machine = stateMachineAt(t, core.DeviceSelected, core.Ready, core.Confirming)
			}
			if err := c.machine.Transition(tc.last); err != nil {
				t.Fatal(err)
			}
		}
		tc.show(c)
		c.setLanguage(i18n.TraditionalChinese)
		if c.view.status.Text != tc.status || c.view.metrics.Text != tc.metrics || c.view.status.tone != tc.tone {
			t.Errorf("%s: status %q (tone %d), metrics %q; want %q (tone %d), %q", name, c.view.status.Text, c.view.status.tone, c.view.metrics.Text, tc.status, tc.tone, tc.metrics)
		}
	}
}

func TestDevicePlaceholderFollowsLanguage(t *testing.T) {
	c := newTestController(t)
	c.setLanguage(i18n.TraditionalChinese)
	if got := c.view.deviceSelect.PlaceHolder; got != "（請選擇）" {
		t.Fatalf("placeholder = %q", got)
	}
}
