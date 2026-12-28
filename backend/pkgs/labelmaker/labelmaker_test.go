package labelmaker

import (
	"bytes"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/golang/freetype/truetype"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gomedium"
)

const testAttic = "Attic"

func TestLoadFont_WithNilConfig(t *testing.T) {
	font, err := loadFont(nil, FontTypeRegular)
	require.NoError(t, err)
	assert.NotNil(t, font)

	font, err = loadFont(nil, FontTypeBold)
	require.NoError(t, err)
	assert.NotNil(t, font)
}

func TestLoadFont_WithEmptyConfig(t *testing.T) {
	cfg := &config.Config{}

	font, err := loadFont(cfg, FontTypeRegular)
	require.NoError(t, err)
	assert.NotNil(t, font)

	font, err = loadFont(cfg, FontTypeBold)
	require.NoError(t, err)
	assert.NotNil(t, font)
}

func TestLoadFont_WithCustomFontPath(t *testing.T) {
	tempDir := t.TempDir()
	fontPath := filepath.Join(tempDir, "test-font.ttf")

	err := os.WriteFile(fontPath, gomedium.TTF, 0644)
	require.NoError(t, err)

	cfg := &config.Config{
		LabelMaker: config.LabelMakerConf{
			RegularFontPath: &fontPath,
		},
	}

	font, err := loadFont(cfg, FontTypeRegular)
	require.NoError(t, err)
	assert.NotNil(t, font)
}

func TestLoadFont_WithNonExistentFontPath(t *testing.T) {
	cfg := &config.Config{
		LabelMaker: config.LabelMakerConf{
			RegularFontPath: new("/non/existent/path/font.ttf"),
		},
	}

	font, err := loadFont(cfg, FontTypeRegular)
	require.NoError(t, err)
	assert.NotNil(t, font)
}

func TestLoadFont_UnknownFontType(t *testing.T) {
	cfg := &config.Config{}

	_, err := loadFont(cfg, FontType(999))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown font type")
}

func TestLoadFont_BoldFontWithCustomPath(t *testing.T) {
	tempDir := t.TempDir()
	fontPath := filepath.Join(tempDir, "test-bold-font.ttf")

	err := os.WriteFile(fontPath, gobold.TTF, 0644)
	require.NoError(t, err)

	cfg := &config.Config{
		LabelMaker: config.LabelMakerConf{
			BoldFontPath: &fontPath,
		},
	}

	font, err := loadFont(cfg, FontTypeBold)
	require.NoError(t, err)
	assert.NotNil(t, font)
}

func TestLoadFont_EmptyStringPath(t *testing.T) {
	cfg := &config.Config{
		LabelMaker: config.LabelMakerConf{
			RegularFontPath: new(""),
		},
	}

	font, err := loadFont(cfg, FontTypeRegular)
	require.NoError(t, err)
	assert.NotNil(t, font)
}

func TestLoadFont_CJKRendering(t *testing.T) {
	cjkFontPath := filepath.Join("testdata", "NotoSansKR-VF.ttf")

	tests := []struct {
		name            string
		text            string
		fontPath        string
		shouldHaveGlyph bool
	}{
		{
			name:            "Korean with default font",
			text:            "한글",
			fontPath:        "",
			shouldHaveGlyph: false,
		},
		{
			name:            "Chinese with default font",
			text:            "中文",
			fontPath:        "",
			shouldHaveGlyph: false,
		},
		{
			name:            "Japanese with default font",
			text:            "ひらがなカタカナ",
			fontPath:        "",
			shouldHaveGlyph: false,
		},
		{
			name:            "Korean with Noto Sans CJK",
			text:            "한글",
			fontPath:        cjkFontPath,
			shouldHaveGlyph: true,
		},
		{
			name:            "Chinese with Noto Sans CJK",
			text:            "中文",
			fontPath:        cjkFontPath,
			shouldHaveGlyph: true,
		},
		{
			name:            "Japanese with Noto Sans CJK",
			text:            "ひらがなカタカナ",
			fontPath:        cjkFontPath,
			shouldHaveGlyph: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var cfg *config.Config
			if tt.fontPath != "" {
				if _, err := os.Stat(tt.fontPath); os.IsNotExist(err) {
					t.Skipf("Font file not found: %s", tt.fontPath)
				}
				cfg = &config.Config{
					LabelMaker: config.LabelMakerConf{
						RegularFontPath: &tt.fontPath,
					},
				}
			}

			font, err := loadFont(cfg, FontTypeRegular)
			require.NoError(t, err)
			require.NotNil(t, font)

			hasAllGlyphs := true
			for _, r := range tt.text {
				if font.Index(r) == 0 {
					hasAllGlyphs = false
					break
				}
			}

			if tt.shouldHaveGlyph {
				assert.True(t, hasAllGlyphs, "Font should render %s characters", tt.name)
			} else {
				assert.False(t, hasAllGlyphs, "Default font should not render %s characters", tt.name)
			}
		})
	}
}

func TestSplitCommandTemplate(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{"empty", "", nil},
		{"whitespace only", "   \t ", nil},
		{"simple", "lp -d printer file.png", []string{"lp", "-d", "printer", "file.png"}},
		{"collapses runs", "lp    -d   printer", []string{"lp", "-d", "printer"}},
		{
			"placeholder without inner space",
			"lp -t {{.TitleText}} {{.FileName}}",
			[]string{"lp", "-t", "{{.TitleText}}", "{{.FileName}}"},
		},
		{
			"placeholder with inner space stays one token",
			"lp -o {{ .FileName }}",
			[]string{"lp", "-o", "{{ .FileName }}"},
		},
		{
			"placeholder glued to literal stays one token",
			"convert prefix-{{.TitleText}}-suffix",
			[]string{"convert", "prefix-{{.TitleText}}-suffix"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, splitCommandTemplate(tt.in))
		})
	}
}

// TestPrintLabel_ArgumentInjection is the regression test for the argument
// injection where a user-controlled item name containing whitespace could
// smuggle extra argv entries into the print binary. The fix renders each argv
// token independently, so a malicious TitleText must arrive as a single
// argument.
func TestPrintLabel_ArgumentInjection(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("recorder script relies on a POSIX shell")
	}

	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args.txt")
	recorder := filepath.Join(dir, "recorder.sh")
	script := "#!/bin/sh\n: > '" + argsFile + "'\nfor a in \"$@\"; do printf '%s\\n' \"$a\" >> '" + argsFile + "'; done\n"
	require.NoError(t, os.WriteFile(recorder, []byte(script), 0o700))

	// The admin template separates two arguments: the (attacker-controlled)
	// title and the generated file name.
	printCommand := recorder + " {{.TitleText}} {{.FileName}}"

	cfg := &config.Config{}
	cfg.LabelMaker.PrintCommand = &printCommand

	const maliciousTitle = "evil title --output /etc/passwd"
	params := NewGenerateParams(400, 200, 10, 5, 32, maliciousTitle, "desc", "http://localhost/item/1", false, nil)

	require.NoError(t, PrintLabel(cfg, &params))

	raw, err := os.ReadFile(argsFile)
	require.NoError(t, err)
	got := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")

	// Exactly two arguments: the whole title as one entry, then the file name.
	require.Len(t, got, 2, "argv must not be split on whitespace inside the title")
	assert.Equal(t, maliciousTitle, got[0])
	assert.True(t, strings.HasSuffix(got[1], ".png"), "second arg should be the generated label file, got %q", got[1])
}

func TestWrapText_TrailingEmptyLineAtHeightLimit(t *testing.T) {
	regularFont, err := loadFont(nil, FontTypeRegular)
	require.NoError(t, err)

	face := truetype.NewFace(regularFont, &truetype.Options{
		Size: 12,
		DPI:  72,
	})
	tmpImg := image.NewRGBA(image.Rect(0, 0, 1, 1))
	ctx := createContext(regularFont, 12, tmpImg, 72)

	// The height limit is crossed on the trailing empty line, where
	// processedChars has already advanced past len(text).
	text := "Widget A\n"
	lines, remaining := wrapText(text, face, 200, 12, 12, ctx)

	assert.Equal(t, []string{"Widget A"}, lines)
	assert.Empty(t, remaining)
}

func TestFetchLabelDoesNotLogServiceURLOrContent(t *testing.T) {
	const control = "control-label-secret-9f2b"
	var buf bytes.Buffer
	previous := log.Logger
	log.Logger = zerolog.New(&buf)
	t.Cleanup(func() { log.Logger = previous })

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("label"))
	}))
	defer server.Close()

	cfg := &config.Config{}
	cfg.Web.MaxUploadSize = 1
	params := GenerateParameters{
		Width: 100, Height: 100, QrSize: 10, Margin: 1, ComponentPadding: 1,
		TitleText: "Title " + control, DescriptionText: "Desc " + control,
		TitleFontSize: 10, DescriptionFontSize: 10, Dpi: 72,
		URL: "https://example.test/item?token=" + control,
	}
	var out bytes.Buffer
	err := fetchLabelFromURL(&out, server.URL+"/label?secret="+control, &params, cfg)
	require.NoError(t, err)
	assert.NotContains(t, buf.String(), control)
	assert.NotContains(t, buf.String(), server.URL)

	err = fetchLabelFromURL(&out, "://"+control, &params, cfg)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), control)
}

func TestLabelContent_LegacyDescriptionTextCompatibility(t *testing.T) {
	item := NewGenerateParamsWithContent(526, 200, 32, 32, 32, LabelContent{
		Title:    "Cordless drill",
		Location: testAttic,
	}, "https://atlas.example/item/1", true, nil)
	assert.Equal(t, "Cordless drill", item.TitleText)
	assert.Equal(t, "\nLocation: Attic", item.DescriptionText)

	asset := NewGenerateParamsWithContent(526, 200, 32, 32, 32, LabelContent{
		Title:    "000-007",
		Name:     "Cordless drill",
		Location: testAttic,
	}, "https://atlas.example/a/000-007", true, nil)
	assert.Equal(t, "000-007", asset.TitleText)
	assert.Equal(t, "Cordless drill\nLocation: Attic", asset.DescriptionText)

	location := NewGenerateParamsWithContent(526, 200, 32, 32, 32, LabelContent{
		Title: testAttic,
		Name:  "Homebox Location",
	}, "https://atlas.example/location/1", true, nil)
	assert.Equal(t, testAttic, location.TitleText)
	assert.Equal(t, "Homebox Location", location.DescriptionText)
}

func TestPlanLabelLayout_SectionsFlagsAndOrder(t *testing.T) {
	regularFont, err := loadFont(nil, FontTypeRegular)
	require.NoError(t, err)
	boldFont, err := loadFont(nil, FontTypeBold)
	require.NoError(t, err)

	content := LabelContent{
		Title:           "000-007",
		Name:            "Cordless drill",
		Description:     "18 V brushless",
		Tags:            []string{"Zeta", "alpha", "Beta"},
		Location:        testAttic,
		ShowDescription: true,
		ShowTags:        true,
		ShowLocation:    true,
	}
	params := NewGenerateParamsWithContent(526, 200, 32, 32, 32, content, "https://atlas.example/a/000-007", true, nil)
	fonts := newLabelFonts(&params, regularFont, boldFont)
	plan := planLabelLayout(&params, fonts)

	var lines []plannedLabelLine
	lines = append(lines, plan.titleLines...)
	lines = append(lines, plan.rightLines...)
	lines = append(lines, plan.bottomLines...)
	require.NotEmpty(t, lines)
	assert.Equal(t, "000-007", lines[0].text)
	assert.Equal(t, labelStyleTitle, lines[0].style)

	var texts []string
	var tagLine, locationLine *plannedLabelLine
	for i := range lines {
		texts = append(texts, lines[i].text)
		assert.NotContains(t, lines[i].text, "Location:")
		if lines[i].icon == iconTag {
			tagLine = &lines[i]
		}
		if lines[i].icon == iconLocation {
			locationLine = &lines[i]
		}
	}
	require.NotNil(t, tagLine)
	require.NotNil(t, locationLine)
	assert.Equal(t, "alpha, Beta, Zeta", tagLine.text)
	assert.Positive(t, tagLine.indent)
	assert.Equal(t, testAttic, locationLine.text)
	assert.Positive(t, locationLine.indent)
	assert.Contains(t, texts, "Cordless drill")
	assert.Contains(t, texts, "18 V brushless")
	assert.Less(t, fonts.sizes[labelStyleBody], fonts.sizes[labelStyleName])

	// Tags and location are rendered only when enabled; empty sections vanish.
	content.ShowDescription = false
	content.ShowTags = false
	content.ShowLocation = false
	params = NewGenerateParamsWithContent(526, 200, 32, 32, 32, content, "https://atlas.example/a/000-007", true, nil)
	plan = planLabelLayout(&params, newLabelFonts(&params, regularFont, boldFont))
	lines = append(append([]plannedLabelLine{}, plan.titleLines...), plan.rightLines...)
	lines = append(lines, plan.bottomLines...)
	for _, line := range lines {
		assert.NotEqual(t, iconTag, line.icon)
		assert.NotEqual(t, iconLocation, line.icon)
		assert.NotEqual(t, "18 V brushless", line.text)
	}

	empty := NewGenerateParamsWithContent(526, 200, 32, 32, 32, LabelContent{
		Title:           "Empty details",
		ShowDescription: true,
		ShowTags:        true,
		ShowLocation:    true,
	}, "https://atlas.example/item/1", true, nil)
	plan = planLabelLayout(&empty, newLabelFonts(&empty, regularFont, boldFont))
	require.Len(t, plan.titleLines, 1)
	assert.Empty(t, plan.rightLines)
	assert.Empty(t, plan.bottomLines)
}

func TestPlanLabelLayout_LocationLineHangingIndentAndOverflow(t *testing.T) {
	regularFont, err := loadFont(nil, FontTypeRegular)
	require.NoError(t, err)
	boldFont, err := loadFont(nil, FontTypeBold)
	require.NoError(t, err)

	longLocation := "Very long storage location name that wraps across several lines"
	params := NewGenerateParamsWithContent(420, 160, 20, 24, 26, LabelContent{
		Title:           "Long item name with enough words to wrap around the code",
		Description:     strings.Repeat("detailed description text ", 14),
		Tags:            []string{"Camping equipment", "Outdoor", "Tools"},
		Location:        longLocation,
		ShowDescription: true,
		ShowTags:        true,
		ShowLocation:    true,
	}, "https://atlas.example/item/1", true, nil)
	fonts := newLabelFonts(&params, regularFont, boldFont)
	plan := planLabelLayout(&params, fonts)
	assert.NotEmpty(t, plan.bottomLines, "long content must overflow below the QR code")
	assert.Greater(t, plan.totalHeight, params.QrSize+params.Margin*2)

	tagIcons, locationIcons := 0, 0
	continuationWithIndent := 0
	for _, line := range append(append([]plannedLabelLine{}, plan.rightLines...), plan.bottomLines...) {
		switch line.icon {
		case iconTag:
			tagIcons++
			assert.Positive(t, line.indent)
		case iconLocation:
			locationIcons++
			assert.Positive(t, line.indent)
		default:
			if line.indent > 0 {
				continuationWithIndent++
			}
		}
	}
	assert.Equal(t, 1, tagIcons, "the tag icon appears once on the first wrapped line")
	assert.Equal(t, 1, locationIcons, "the location icon appears once on the first wrapped line")
	assert.Positive(t, continuationWithIndent, "wrapped lines beside an icon keep the hanging indent")

	var buf bytes.Buffer
	require.NoError(t, GenerateLabel(&buf, &params, nil))
	img, err := png.Decode(bytes.NewReader(buf.Bytes()))
	require.NoError(t, err)
	assert.Equal(t, params.Width, img.Bounds().Dx())
	assert.Equal(t, plan.totalHeight, img.Bounds().Dy())

	params.DynamicLength = false
	buf.Reset()
	require.NoError(t, GenerateLabel(&buf, &params, nil))
	img, err = png.Decode(bytes.NewReader(buf.Bytes()))
	require.NoError(t, err)
	assert.Equal(t, params.Height, img.Bounds().Dy())
}

func TestDrawLabelIcon_DistinctMonochromeContours(t *testing.T) {
	tagImage := image.NewRGBA(image.Rect(0, 0, tagIconGlyphSize, tagIconGlyphSize))
	drawLabelIcon(tagImage, iconTag, 0, 0, tagIconGlyphSize)
	locationImage := image.NewRGBA(image.Rect(0, 0, tagIconGlyphSize, tagIconGlyphSize))
	drawLabelIcon(locationImage, iconLocation, 0, 0, tagIconGlyphSize)

	countDark := func(img *image.RGBA) int {
		count := 0
		for y := 0; y < img.Bounds().Dy(); y++ {
			for x := 0; x < img.Bounds().Dx(); x++ {
				r, g, b, a := img.At(x, y).RGBA()
				if a == 0xffff && r == 0 && g == 0 && b == 0 {
					count++
				}
			}
		}
		return count
	}
	assert.Positive(t, countDark(tagImage))
	assert.Positive(t, countDark(locationImage))
	assert.NotEqual(t, countDark(tagImage), countDark(locationImage))
}

const tagIconGlyphSize = 24

func TestFetchLabelFromURL_ForwardsStructuredParameters(t *testing.T) {
	var captured url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured = r.URL.Query()
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("label"))
	}))
	defer server.Close()

	params := NewGenerateParamsWithContent(526, 200, 32, 32, 32, LabelContent{
		Title:           "000-007",
		Name:            "Cordless drill",
		Description:     "18 V brushless",
		Tags:            []string{"Zeta", "alpha"},
		Location:        testAttic,
		ShowDescription: true,
		ShowTags:        true,
		ShowLocation:    false,
	}, "https://atlas.example/a/000-007", true, nil)
	var out bytes.Buffer
	require.NoError(t, fetchLabelFromURL(&out, server.URL, &params, nil))

	assert.Equal(t, "000-007", captured.Get("TitleText"))
	assert.Contains(t, captured.Get("DescriptionText"), "Cordless drill")
	assert.Equal(t, "true", captured.Get("ShowDescription"))
	assert.Equal(t, "true", captured.Get("ShowTags"))
	assert.Equal(t, "false", captured.Get("ShowLocation"))
	assert.Equal(t, "18 V brushless", captured.Get("Description"))
	assert.Equal(t, "alpha,Zeta", captured.Get("Tags"))
	assert.Equal(t, testAttic, captured.Get("Location"))
}
