package ui

// Tema dell'applicazione: quello predefinito di Fyne senza la sfocatura
// dello sfondo dei dialoghi e con un'ombra leggera. Finestre e schede
// restano nitide anche quando non hanno il focus.
//
// scopuseye - Guido Cauli

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

type appTheme struct{ fyne.Theme }

// NewTheme restituisce il tema dell'applicazione.
func NewTheme() fyne.Theme { return &appTheme{theme.DefaultTheme()} }

func (t *appTheme) Size(n fyne.ThemeSizeName) float32 {
	if n == theme.SizeNameModalBlurRadius {
		return 0
	}
	return t.Theme.Size(n)
}

func (t *appTheme) Color(n fyne.ThemeColorName, v fyne.ThemeVariant) color.Color {
	if n == theme.ColorNameShadow {
		return color.NRGBA{A: 0x1c}
	}
	return t.Theme.Color(n, v)
}
