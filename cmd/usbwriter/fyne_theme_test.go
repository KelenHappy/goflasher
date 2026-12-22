//go:build fyne

package main

import (
	"image/color"
	"math"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

func TestReadableThemeUsesWhiteTextInDarkMode(t *testing.T) {
	appTheme := newReadableTheme(themeModeDark, defaultUIScale)
	for _, name := range []fyne.ThemeColorName{
		theme.ColorNameForeground,
		theme.ColorNameDisabled,
		theme.ColorNamePlaceHolder,
	} {
		got := appTheme.Color(name, theme.VariantDark)
		if color.NRGBAModel.Convert(got) != color.NRGBAModel.Convert(color.White) {
			t.Errorf("dark %s = %v, want white", name, got)
		}
	}
}

func TestReadableThemeKeepsLightModeContrast(t *testing.T) {
	appTheme := newReadableTheme(themeModeLight, defaultUIScale)
	got := appTheme.Color(theme.ColorNameDisabled, theme.VariantLight)
	want := theme.DefaultTheme().Color(theme.ColorNameDisabled, theme.VariantLight)
	if color.NRGBAModel.Convert(got) != color.NRGBAModel.Convert(want) {
		t.Errorf("light disabled = %v, want %v", got, want)
	}
}

func TestThemeModeForcesRequestedPalette(t *testing.T) {
	dark := newReadableTheme(themeModeDark, defaultUIScale).Color(theme.ColorNameBackground, theme.VariantLight)
	wantDark := theme.DarkTheme().Color(theme.ColorNameBackground, theme.VariantLight)
	if color.NRGBAModel.Convert(dark) != color.NRGBAModel.Convert(wantDark) {
		t.Errorf("dark background = %v, want %v", dark, wantDark)
	}
	light := newReadableTheme(themeModeLight, defaultUIScale).Color(theme.ColorNameBackground, theme.VariantDark)
	wantLight := theme.LightTheme().Color(theme.ColorNameBackground, theme.VariantDark)
	if color.NRGBAModel.Convert(light) != color.NRGBAModel.Convert(wantLight) {
		t.Errorf("light background = %v, want %v", light, wantLight)
	}
	foreground := newReadableTheme(themeModeLight, defaultUIScale).Color(theme.ColorNameForeground, theme.VariantDark)
	wantForeground := theme.LightTheme().Color(theme.ColorNameForeground, theme.VariantLight)
	if color.NRGBAModel.Convert(foreground) != color.NRGBAModel.Convert(wantForeground) {
		t.Errorf("light foreground under dark OS variant = %v, want %v", foreground, wantForeground)
	}
}

func TestStatusTonesAreReadableInEveryTheme(t *testing.T) {
	for _, mode := range []themeMode{themeModeLight, themeModeDark} {
		appTheme := newReadableTheme(mode, defaultUIScale)
		for _, pair := range [][2]fyne.ThemeColorName{
			{theme.ColorNameSuccess, theme.ColorNameForegroundOnSuccess},
			{theme.ColorNameWarning, theme.ColorNameForegroundOnWarning},
			{theme.ColorNameError, theme.ColorNameForegroundOnError},
		} {
			ratio := contrastRatio(appTheme.Color(pair[0], theme.VariantLight), appTheme.Color(pair[1], theme.VariantLight))
			if ratio < 4.5 {
				t.Errorf("%s: %s on %s has contrast %.1f, want at least 4.5", mode, pair[1], pair[0], ratio)
			}
		}
	}
}

// contrastRatio is the WCAG 2 contrast ratio of two opaque colors.
func contrastRatio(a, b color.Color) float64 {
	la, lb := luminance(a), luminance(b)
	return (max(la, lb) + 0.05) / (min(la, lb) + 0.05)
}

func luminance(c color.Color) float64 {
	r, g, b, _ := c.RGBA()
	linear := func(v uint32) float64 {
		s := float64(v) / 0xffff
		if s <= 0.04045 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*linear(r) + 0.7152*linear(g) + 0.0722*linear(b)
}
