//go:build fyne && (linux || windows || darwin)

package main

import (
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// tooltipDelay is how long the pointer rests on a button before its tooltip
// appears.
const tooltipDelay = 500 * time.Millisecond

// tooltipLayer draws one tooltip above the window content. Fyne has no
// tooltips, and a widget.PopUp would not do: it captures the pointer, so the
// button below would lose its hover state and the first click. This layer
// holds only plain canvas objects, which let pointer events through.
type tooltipLayer struct {
	content    *fyne.Container
	background *canvas.Rectangle
	text       *canvas.Text
}

func newTooltipLayer() *tooltipLayer {
	l := &tooltipLayer{background: canvas.NewRectangle(nil), text: canvas.NewText("", nil)}
	l.content = container.NewWithoutLayout(l.background, l.text)
	l.hide()
	return l
}

func (l *tooltipLayer) visible() bool { return l.text.Visible() }

func (l *tooltipLayer) hide() {
	l.background.Hide()
	l.text.Hide()
}

// show places tip above anchor, or below it when there is no room above, and
// keeps it inside the window.
func (l *tooltipLayer) show(tip string, anchor fyne.CanvasObject) {
	padding := theme.InnerPadding() / 2
	l.text.Text = tip
	l.text.TextSize = theme.CaptionTextSize()
	l.text.Color = theme.Color(theme.ColorNameForeground)
	l.background.FillColor = theme.Color(theme.ColorNameOverlayBackground)
	l.background.StrokeColor = theme.Color(theme.ColorNameSeparator)
	l.background.StrokeWidth = 1
	l.background.CornerRadius = theme.InputRadiusSize()

	size := l.text.MinSize().Add(fyne.NewSquareSize(2 * padding))
	driver := fyne.CurrentApp().Driver()
	at := driver.AbsolutePositionForObject(anchor).Subtract(driver.AbsolutePositionForObject(l.content))
	x := max(0, min(at.X, l.content.Size().Width-size.Width))
	y := at.Y - size.Height
	if y < 0 {
		y = at.Y + anchor.Size().Height
	}
	l.background.Resize(size)
	l.background.Move(fyne.NewPos(x, y))
	l.text.Resize(l.text.MinSize())
	l.text.Move(fyne.NewPos(x+padding, y+padding))
	l.background.Show()
	l.text.Show()
	l.content.Refresh()
}

// iconButton is a button without text whose tooltip names its action.
type iconButton struct {
	widget.Button
	tip     string
	tips    *tooltipLayer
	pending *time.Timer
	hovered bool
}

func newIconButton(icon fyne.Resource, tip string, tips *tooltipLayer) *iconButton {
	b := &iconButton{tip: tip, tips: tips}
	b.Icon = icon
	b.ExtendBaseWidget(b)
	return b
}

func (b *iconButton) setTip(tip string) { b.tip = tip }

func (b *iconButton) MouseIn(event *desktop.MouseEvent) {
	b.Button.MouseIn(event)
	b.hovered = true
	b.pending = time.AfterFunc(tooltipDelay, func() { fyne.Do(b.showTip) })
}

func (b *iconButton) MouseOut() {
	b.Button.MouseOut()
	b.dismissTip()
}

func (b *iconButton) Tapped(event *fyne.PointEvent) {
	b.dismissTip()
	b.Button.Tapped(event)
}

// showTip re-checks the hover state: the pointer may have left between the
// timer firing and this running on the Fyne thread.
func (b *iconButton) showTip() {
	if b.hovered {
		b.tips.show(b.tip, b)
	}
}

func (b *iconButton) dismissTip() {
	b.hovered = false
	if b.pending != nil {
		b.pending.Stop()
		b.pending = nil
	}
	b.tips.hide()
}
