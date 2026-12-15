package custom_fyne

import (
	"image/color"
	"os"
	"path/filepath"
	"sync"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

type cTheme struct{}

var (
	colorLightOuterBackground   = color.Gray{Y: 240}
	colorLightPrimary           = color.RGBA{R: 220, G: 43, B: 114, A: 255}
	colorLightPrimaryBackground = color.RGBA{R: 186, G: 44, B: 101, A: 255}
	colorLightPrimaryGrayscale  = color.Gray{Y: 180}
	colorLightButtonHover       = color.RGBA{R: 231, G: 231, B: 231, A: 255}

	colorDarkOuterBackground   = color.Gray{Y: 0}
	colorDarkPrimary           = color.RGBA{R: 186, G: 44, B: 101, A: 255}
	colorDarkPrimaryBackground = color.RGBA{R: 147, G: 43, B: 85, A: 255}
	colorDarkPrimaryGrayscale  = color.Gray{Y: 120}
	colorDarkButtonHover       = color.RGBA{R: 53, G: 54, B: 58, A: 255}
)

const (
	ColorNameOuterBackground   fyne.ThemeColorName = "outerBackground"
	ColorNamePrimaryBackground fyne.ThemeColorName = "primaryBackground"
	ColorNamePrimaryGrayscale  fyne.ThemeColorName = "primaryGrayscale"
	ColorNameButtonHover       fyne.ThemeColorName = "buttonHover"
)

func (m cTheme) Color(name fyne.ThemeColorName, variant fyne.ThemeVariant) color.Color {
	//variant = theme.VariantDark
	if variant == theme.VariantLight {
		switch name {
		case theme.ColorNamePrimary:
			return colorLightPrimary
		case ColorNameOuterBackground:
			return colorLightOuterBackground
		case ColorNamePrimaryBackground:
			return colorLightPrimaryBackground
		case ColorNamePrimaryGrayscale:
			return colorLightPrimaryGrayscale
		case ColorNameButtonHover:
			return colorLightButtonHover
		}
	} else {
		switch name {
		case theme.ColorNamePrimary:
			return colorDarkPrimary
		case ColorNameOuterBackground:
			return colorDarkOuterBackground
		case ColorNamePrimaryBackground:
			return colorDarkPrimaryBackground
		case ColorNamePrimaryGrayscale:
			return colorDarkPrimaryGrayscale
		case ColorNameButtonHover:
			return colorDarkButtonHover
		}
	}
	if name == theme.ColorNameSuccess {
		return color.RGBA{40, 206, 120, 255}
	}

	return theme.DefaultTheme().Color(name, variant)
}

func (m cTheme) Icon(name fyne.ThemeIconName) fyne.Resource {
	return theme.DefaultTheme().Icon(name)
}

var (
	cjkFontOnce    sync.Once
	cjkFontRegular fyne.Resource
	cjkFontBold    fyne.Resource
)

// loadCJKFonts loads a Chinese-capable TrueType font from the Windows font
// directory. Fyne's default bundled font does not contain CJK glyphs, and its
// system fallback can fail depending on the system locale, which results in
// all Chinese text being rendered as missing-glyph boxes.
func loadCJKFonts() {
	windowsDir := os.Getenv("WINDIR")
	if windowsDir == "" {
		windowsDir = os.Getenv("SystemRoot")
	}
	if windowsDir == "" {
		windowsDir = `C:\Windows`
	}
	fontsDir := filepath.Join(windowsDir, "Fonts")

	candidates := []struct {
		regular string
		bold    string
	}{
		{"Deng.ttf", "Dengb.ttf"},
		{"simhei.ttf", "simhei.ttf"},
		{"simkai.ttf", "simhei.ttf"},
		{"simfang.ttf", "simhei.ttf"},
		{"msyh.ttf", "msyhbd.ttf"},
	}

	readFont := func(name string) fyne.Resource {
		if name == "" {
			return nil
		}
		path := filepath.Join(fontsDir, name)
		data, err := os.ReadFile(path)
		if err != nil || len(data) == 0 {
			return nil
		}
		return fyne.NewStaticResource(name, data)
	}

	for _, candidate := range candidates {
		regular := readFont(candidate.regular)
		if regular == nil {
			continue
		}
		cjkFontRegular = regular
		cjkFontBold = readFont(candidate.bold)
		if cjkFontBold == nil {
			cjkFontBold = regular
		}
		return
	}
}

func (m cTheme) Font(style fyne.TextStyle) fyne.Resource {
	if style.Symbol {
		return theme.DefaultTheme().Font(style)
	}
	cjkFontOnce.Do(loadCJKFonts)
	if cjkFontRegular != nil {
		if style.Bold && cjkFontBold != nil {
			return cjkFontBold
		}
		return cjkFontRegular
	}
	return theme.DefaultTheme().Font(style)
}

func (m cTheme) Size(name fyne.ThemeSizeName) float32 {
	return theme.DefaultTheme().Size(name)
}
