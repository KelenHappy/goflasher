//go:build fyne && (linux || windows || darwin)

package main

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// statusTone selects the status bar's color.
type statusTone uint8

const (
	toneReady statusTone = iota
	toneWorking
	toneWarning
	toneFailed
)

// toneColors pairs each tone's background with the text color made for it.
var toneColors = map[statusTone]struct{ background, text fyne.ThemeColorName }{
	toneReady:   {theme.ColorNameSuccess, theme.ColorNameForegroundOnSuccess},
	toneWorking: {theme.ColorNamePrimary, theme.ColorNameForegroundOnPrimary},
	toneWarning: {theme.ColorNameWarning, theme.ColorNameForegroundOnWarning},
	toneFailed:  {theme.ColorNameError, theme.ColorNameForegroundOnError},
}

// statusBar shows the current status centered on a band colored by its tone.
// Change it with Set.
type statusBar struct {
	widget.BaseWidget
	Text string
	tone statusTone

	background *canvas.Rectangle
	segment    *widget.TextSegment
	label      *widget.RichText
}

func newStatusBar(text string) *statusBar {
	s := &statusBar{Text: text, background: canvas.NewRectangle(nil), segment: &widget.TextSegment{}}
	s.label = widget.NewRichText(s.segment)
	s.label.Wrapping = fyne.TextWrapWord
	s.ExtendBaseWidget(s)
	s.sync()
	return s
}

// Set replaces the text and its tone.
func (s *statusBar) Set(tone statusTone, text string) {
	s.tone, s.Text = tone, text
	s.Refresh()
}

func (s *statusBar) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(container.NewStack(s.background, s.label))
}

// Refresh also runs when the theme changes, so the band follows it.
func (s *statusBar) Refresh() {
	s.sync()
	s.label.Refresh()
	s.BaseWidget.Refresh()
}

func (s *statusBar) sync() {
	colors := toneColors[s.tone]
	s.background.FillColor = theme.Color(colors.background)
	s.background.CornerRadius = theme.InputRadiusSize()
	s.segment.Text = s.Text
	s.segment.Style = widget.RichTextStyle{
		Alignment: fyne.TextAlignCenter,
		ColorName: colors.text,
		TextStyle: fyne.TextStyle{Bold: true},
	}
}
