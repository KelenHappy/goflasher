//go:build fyne && (linux || windows || darwin)

package main

import (
	"context"
	_ "embed"
	"errors"
	"log/slog"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	core "github.com/goflasher/goflasher/internal/app"
	"github.com/goflasher/goflasher/internal/applog"
	"github.com/goflasher/goflasher/internal/device"
	"github.com/goflasher/goflasher/internal/dockicon"
	"github.com/goflasher/goflasher/internal/i18n"
	"github.com/goflasher/goflasher/internal/progress"
)

func main() {
	if dispatchEmbeddedHelper() {
		return
	}
	runApplication(i18n.System())
}

func runApplication(tr i18n.Localizer) {
	controller := newGUIController(tr)
	controller.bindActions()
	controller.view.window.SetContent(rootContent(controller.view))
	controller.logEvent(slog.LevelInfo, "log.launched")
	controller.refresh()
	controller.watchDevices()
	controller.view.window.ShowAndRun()
}

type applicationView struct {
	window                                   fyne.Window
	tips                                     *tooltipLayer
	deviceSelect                             *widget.Select
	status                                   *statusBar
	deviceDetail, imageInfo, metrics         *widget.Label
	footer                                   *widget.Label
	imagePath                                *widget.Entry
	verifyCheck, ejectCheck                  *widget.Check
	bar                                      *widget.ProgressBar
	logs                                     *widget.Entry
	logPanel, advancedPanel                  *widget.Accordion
	start, format, choose, close             *widget.Button
	refresh, saveLog, settings               *iconButton
	deviceTitle, optionsTitle, progressTitle *widget.Label
	deviceLabel, imageLabel                  *widget.Label
}

type guiController struct {
	tr               i18n.Localizer
	view             *applicationView
	backend          device.Backend
	machine          *core.StateMachine
	devices          []device.Device
	selected         device.Device
	image            detection
	detectGeneration uint64
	cancel           context.CancelFunc
	logLines         []string
	logger           *slog.Logger
	history          *applog.History
	app              fyne.App
	operation        operation
	formatProgress   progress.Update
	writeProgress    progress.Update
	// outcome shows the result of the last run in the current language. It is
	// nil once that result no longer applies.
	outcome           func()
	refreshGeneration uint64
	refreshCancel     context.CancelFunc
	watchCancel       context.CancelFunc
	hotplug           *debouncer
	closing           bool
	shutdownDone      chan struct{}
	// installerRun records whether the confirmed run builds Windows installer
	// media, which reports progress through its own stages.
	installerRun bool
}

type operation uint8

const (
	operationNone operation = iota
	// operationFormatting is separate from the image-write state machine so the
	// two destructive workflows remain mutually exclusive.
	operationFormatting
)

const languagePreference = "language"

// appIcon is rendered from packaging/org.goflasher.usbwriter.svg. Plain
// go build does not apply FyneApp.toml, so the window icon is set explicitly,
// and on macOS the Dock icon too, which GLFW leaves to the application.
//
//go:embed Icon.png
var appIcon []byte

func newGUIController(tr i18n.Localizer) *guiController {
	a := app.NewWithID("org.goflasher.usbwriter")
	a.SetIcon(fyne.NewStaticResource("Icon.png", appIcon))
	a.Lifecycle().SetOnStarted(func() {
		if err := dockicon.Set(appIcon); err != nil {
			fyne.LogError("Could not set the Dock icon", err)
		}
	})
	a.Settings().SetTheme(newReadableTheme(loadThemeMode(a.Preferences()), loadUIScale(a.Preferences())))
	if saved := a.Preferences().String(languagePreference); saved != "" {
		tr = i18n.New(saved)
	}
	configureFyneTranslations(string(tr.Locale()))
	w := a.NewWindow(tr.T("window.title"))
	w.Resize(baseWindowSize())
	view := newApplicationView(tr, w)
	c := &guiController{tr: tr, view: view, backend: newBackend(), machine: core.NewStateMachine(), app: a}
	c.initLogging()
	return c
}

func newApplicationView(tr i18n.Localizer, w fyne.Window) *applicationView {
	v := &applicationView{window: w, tips: newTooltipLayer()}
	v.deviceSelect = widget.NewSelect(nil, nil)
	v.deviceDetail = widget.NewLabel(tr.T("device.none"))
	v.deviceDetail.Wrapping = fyne.TextWrapWord
	v.imagePath = widget.NewEntry()
	v.imagePath.Disable()
	v.imageInfo = widget.NewLabel(tr.T("image.empty"))
	v.imageInfo.Wrapping = fyne.TextWrapWord
	v.verifyCheck = widget.NewCheck(tr.T("option.verify"), nil)
	v.verifyCheck.SetChecked(true)
	v.ejectCheck = widget.NewCheck(tr.T("option.eject"), nil)
	v.ejectCheck.SetChecked(true)
	v.status = newStatusBar(tr.T("status.ready"))
	v.bar = widget.NewProgressBar()
	v.metrics = widget.NewLabel(tr.T("metrics.empty"))
	v.metrics.Wrapping = fyne.TextWrapWord
	v.footer = widget.NewLabel(tr.T("footer.devices.pending"))
	v.logs = widget.NewMultiLineEntry()
	v.logs.SetMinRowsVisible(6)
	v.logs.Disable()
	v.logPanel = widget.NewAccordion(widget.NewAccordionItem(tr.T("log.details"), v.logs))
	v.start = widget.NewButton(tr.T("action.start"), nil)
	v.start.Importance = widget.HighImportance
	v.format = widget.NewButton(tr.T("action.format_fat32"), nil)
	v.format.Disable()
	v.choose = widget.NewButton(tr.T("action.choose"), nil)
	v.refresh = newIconButton(theme.ViewRefreshIcon(), tr.T("action.rescan"), v.tips)
	v.saveLog = newIconButton(theme.DocumentSaveIcon(), tr.T("action.save_log"), v.tips)
	v.settings = newIconButton(theme.SettingsIcon(), tr.T("action.settings"), v.tips)
	v.close = widget.NewButton(tr.T("action.close"), nil)
	v.deviceTitle = sectionLabel(tr.T("section.device"))
	v.optionsTitle = sectionLabel(tr.T("section.options"))
	v.progressTitle = sectionLabel(tr.T("section.status"))
	v.deviceLabel = widget.NewLabel(tr.T("card.device"))
	v.imageLabel = widget.NewLabel(tr.T("card.image"))
	v.advancedPanel = widget.NewAccordion(widget.NewAccordionItem(
		tr.T("device.advanced"),
		container.NewVBox(v.deviceDetail, container.NewHBox(v.format)),
	))
	return v
}

func (c *guiController) bindActions() {
	c.view.refresh.OnTapped = c.refresh
	c.view.deviceSelect.OnChanged = c.selectDevice
	c.view.choose.OnTapped = c.chooseImage
	c.view.saveLog.OnTapped = c.exportLog
	c.view.format.OnTapped = c.formatDevice
	c.view.start.OnTapped = c.startWrite
	c.view.settings.OnTapped = c.showSettings
	c.view.close.OnTapped = c.closeWindow
	c.view.window.SetCloseIntercept(c.closeWindow)
}

func (c *guiController) closeWindow() {
	if c.cancel != nil {
		if !c.closing {
			c.closing = true
			c.shutdownDone = make(chan struct{})
		}
		c.cancel()
		c.view.status.Set(toneWarning, c.tr.T("status.cancelling"))
		return
	}
	c.closeNow()
}

func (c *guiController) closeNow() {
	if c.refreshCancel != nil {
		c.refreshCancel()
		c.refreshCancel = nil
	}
	c.stopWatchingDevices()
	c.view.window.SetCloseIntercept(nil)
	c.view.window.Close()
	if c.shutdownDone != nil {
		close(c.shutdownDone)
		c.shutdownDone = nil
	}
}

func isReadyState(state core.State) bool {
	switch state {
	case core.Idle, core.ImageSelected, core.DeviceSelected, core.Ready:
		return true
	default:
		return false
	}
}

// showOutcome displays the result of a finished run and keeps render, so that
// a language change can display it again.
func (c *guiController) showOutcome(render func()) {
	c.outcome = render
	render()
}

// showReady returns the status area to its idle appearance.
func (c *guiController) showReady() {
	c.outcome = nil
	c.view.status.Set(toneReady, c.tr.T("status.ready"))
	c.view.bar.SetValue(0)
	c.view.metrics.SetText(c.tr.T("metrics.empty"))
}

func (c *guiController) lock(locked bool) {
	controls := []fyne.Disableable{c.view.deviceSelect, c.view.refresh, c.view.choose, c.view.verifyCheck, c.view.ejectCheck}
	for _, control := range controls {
		if locked {
			control.Disable()
		} else {
			control.Enable()
		}
	}
	if locked || c.selected.Path == "" {
		c.view.format.Disable()
	} else {
		c.view.format.Enable()
	}
}

// busy reports whether a format or write owns the target, either still
// starting up (operation) or already driving the state machine.
func (c *guiController) busy() bool {
	return c.operation != operationNone || writingState(c.machine.State())
}

func advanceSelection(machine *core.StateMachine, counterpartSelected bool, waitingState, selectedState core.State) {
	if counterpartSelected && machine.State() == waitingState {
		_ = machine.Transition(core.Ready)
	} else if !counterpartSelected && machine.State() == core.Idle {
		_ = machine.Transition(selectedState)
	}
}

func resetFinishedState(machine *core.StateMachine) {
	switch machine.State() {
	case core.Completed:
		_ = machine.Transition(core.Idle)
		_ = machine.Transition(core.ImageSelected)
		_ = machine.Transition(core.Ready)
	case core.Cancelled, core.Failed:
		_ = machine.Transition(core.Ready)
	}
}

// leaveFinishedState clears the outcome of the previous run, which says
// nothing about a newly chosen image or device.
func (c *guiController) leaveFinishedState() {
	resetFinishedState(c.machine)
	c.view.start.SetText(c.tr.T(startActionKey(c.machine.State())))
	if c.outcome != nil && !c.busy() {
		c.showReady()
	}
}

func sectionLabel(title string) *widget.Label {
	label := widget.NewLabel(title)
	label.TextStyle = fyne.TextStyle{Bold: true}
	return label
}

func sectionHeader(label *widget.Label) fyne.CanvasObject {
	line := container.NewVBox(layout.NewSpacer(), widget.NewSeparator(), layout.NewSpacer())
	return container.NewBorder(nil, nil, label, nil, line)
}

// rootContent layers the tooltips over the scrolling window content.
func rootContent(v *applicationView) fyne.CanvasObject {
	return container.NewStack(container.NewVScroll(windowContent(v)), v.tips.content)
}

func windowContent(v *applicationView) *fyne.Container {
	deviceRow := container.NewBorder(nil, nil, nil, v.refresh, v.deviceSelect)
	imageRow := container.NewBorder(nil, nil, nil, v.choose, v.imagePath)
	optionsRow := container.NewGridWithColumns(2, v.verifyCheck, v.ejectCheck)
	tools := container.NewHBox(v.settings, v.saveLog)
	buttons := container.NewHBox(v.start, v.close)
	actions := container.NewBorder(nil, nil, tools, buttons)
	footerBar := container.NewVBox(widget.NewSeparator(), v.footer)
	return container.NewVBox(
		sectionHeader(v.deviceTitle),
		v.deviceLabel,
		deviceRow,
		v.imageLabel,
		imageRow,
		v.imageInfo,
		v.advancedPanel,
		sectionHeader(v.optionsTitle),
		optionsRow,
		sectionHeader(v.progressTitle),
		v.status,
		v.bar,
		v.metrics,
		v.logPanel,
		actions,
		footerBar,
	)
}

func userError(tr i18n.Localizer, err error) string {
	if errors.Is(err, context.Canceled) {
		return tr.T("error.cancelled")
	}
	return err.Error()
}

func localBool(tr i18n.Localizer, value bool) string {
	if value {
		return tr.T("bool.true")
	}
	return tr.T("bool.false")
}
