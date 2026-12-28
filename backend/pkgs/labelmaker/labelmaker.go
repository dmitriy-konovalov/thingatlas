// Package labelmaker provides functionality for generating and printing labels for items, locations and assets stored in Homebox
package labelmaker

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"text/template"
	"time"
	"unicode"

	"github.com/golang/freetype"
	"github.com/golang/freetype/truetype"
	"github.com/rs/zerolog/log"
	"github.com/skip2/go-qrcode"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gomedium"
)

type FontType int

const (
	FontTypeRegular FontType = iota
	FontTypeBold
)

// LabelContent is the structured content of one single label. Title is the
// bold heading, Name is an optional regular line below the heading (the item
// name on an asset label or "Homebox Location" on a location label),
// Description is the entity description, Tags are tag names and Location is
// the direct parent location name. The visibility flags are applied by the
// built-in renderer and are forwarded to an external label service.
type LabelContent struct {
	Title           string
	Name            string
	Description     string
	Tags            []string
	Location        string
	ShowDescription bool
	ShowTags        bool
	ShowLocation    bool
}

// LegacyDescriptionText returns the pre-structured DescriptionText value for
// compatibility with external label services and PRINT_COMMAND templates.
func (c LabelContent) LegacyDescriptionText() string {
	text := c.Name
	if c.Location != "" {
		text += fmt.Sprintf("\nLocation: %s", c.Location)
	}
	return text
}

type GenerateParameters struct {
	Width                 int
	Height                int
	QrSize                int
	Margin                int
	ComponentPadding      int
	TitleText             string
	TitleFontSize         float64
	DescriptionText       string
	DescriptionFontSize   float64
	AdditionalInformation *string
	Dpi                   float64
	URL                   string
	DynamicLength         bool
	Content               *LabelContent
}

func (p *GenerateParameters) Validate() error {
	if p.Width <= 0 {
		return fmt.Errorf("invalid width")
	}
	if p.Height <= 0 {
		return fmt.Errorf("invalid height")
	}
	if p.Margin < 0 {
		return fmt.Errorf("invalid margin")
	}
	if p.ComponentPadding < 0 {
		return fmt.Errorf("invalid component padding")
	}
	return nil
}

func NewGenerateParams(width int, height int, margin int, padding int, fontSize float64, title string, description string, url string, dynamicLength bool, additionalInformation *string) GenerateParameters {
	return GenerateParameters{
		Width:                 width,
		Height:                height,
		QrSize:                height - (padding * 2),
		Margin:                margin,
		ComponentPadding:      padding,
		TitleText:             title,
		DescriptionText:       description,
		TitleFontSize:         fontSize,
		DescriptionFontSize:   fontSize * 0.8,
		Dpi:                   72,
		URL:                   url,
		AdditionalInformation: additionalInformation,
		DynamicLength:         dynamicLength,
	}
}

// NewGenerateParamsWithContent builds parameters for the structured label
// renderer while populating the legacy TitleText/DescriptionText fields for
// external label services and PRINT_COMMAND compatibility.
func NewGenerateParamsWithContent(width int, height int, margin int, padding int, fontSize float64, content LabelContent, url string, dynamicLength bool, additionalInformation *string) GenerateParameters {
	params := NewGenerateParams(width, height, margin, padding, fontSize, content.Title, content.LegacyDescriptionText(), url, dynamicLength, additionalInformation)
	params.Content = &content
	return params
}

func sortedTagNames(tags []string) []string {
	names := make([]string, 0, len(tags))
	for _, tag := range tags {
		if trimmed := strings.TrimSpace(tag); trimmed != "" {
			names = append(names, trimmed)
		}
	}
	sort.SliceStable(names, func(i, j int) bool {
		left := strings.ToLower(names[i])
		right := strings.ToLower(names[j])
		if left == right {
			return names[i] < names[j]
		}
		return left < right
	})
	return names
}

type labelIconKind int

const (
	iconNone labelIconKind = iota
	iconTag
	iconLocation
)

const iconRowEmpty = "........................"

// The two 24x24 bitmaps are shared with the browser offline renderer so the
// same monochrome tag and location-pin contours appear online and offline.
var tagIconRows = [24]string{
	iconRowEmpty,
	iconRowEmpty,
	iconRowEmpty,
	iconRowEmpty,
	"...#########............",
	"...#.......##...........",
	"...#..###...##..........",
	"...#.#####...##.........",
	"...#.#####....##........",
	"...#..###......##.......",
	"...#............##......",
	"...##............##.....",
	"....##...........##.....",
	".....##.........##......",
	"......##.......##.......",
	".......##.....##........",
	"........##...##.........",
	".........##.##..........",
	"..........###...........",
	"...........#............",
	iconRowEmpty,
	iconRowEmpty,
	iconRowEmpty,
	iconRowEmpty,
}

var locationIconRows = [24]string{
	iconRowEmpty,
	iconRowEmpty,
	"..........####..........",
	"........########........",
	".......##......##.......",
	"......##........##......",
	"......#..........#......",
	".....##...####...##.....",
	".....##...####...##.....",
	".....##...####...##.....",
	".....##...####...##.....",
	"......#..........#......",
	"......##........##......",
	".......##......##.......",
	".......##########.......",
	"........########........",
	"........##....##........",
	".........##..##.........",
	".........##..##.........",
	"..........####..........",
	"..........####..........",
	"...........##...........",
	iconRowEmpty,
	iconRowEmpty,
}

type labelTextStyle int

const (
	labelStyleTitle labelTextStyle = iota
	labelStyleName
	labelStyleBody
	styleCount
)

type labelBlock struct {
	text  string
	style labelTextStyle
	icon  labelIconKind
}

type plannedLabelLine struct {
	text   string
	style  labelTextStyle
	indent int
	icon   labelIconKind
}

type labelLayoutPlan struct {
	titleLines   []plannedLabelLine
	rightLines   []plannedLabelLine
	bottomLines  []plannedLabelLine
	totalHeight  int
	bottomStartY int
	iconSize     int
	iconGap      int
}

type labelFonts struct {
	fonts     [styleCount]*truetype.Font
	sizes     [styleCount]float64
	faces     [styleCount]font.Face
	contexts  [styleCount]*freetype.Context
	lineSpace [styleCount]int
}

func newLabelFonts(params *GenerateParameters, regularFont, boldFont *truetype.Font) *labelFonts {
	nameSize := params.TitleFontSize * 0.9
	if nameSize <= 0 {
		nameSize = params.TitleFontSize
	}
	bodySize := params.DescriptionFontSize
	if bodySize <= 0 {
		bodySize = params.TitleFontSize * 0.8
	}

	fonts := &labelFonts{}
	fonts.fonts[labelStyleTitle] = boldFont
	fonts.fonts[labelStyleName] = regularFont
	fonts.fonts[labelStyleBody] = regularFont
	fonts.sizes[labelStyleTitle] = params.TitleFontSize
	fonts.sizes[labelStyleName] = nameSize
	fonts.sizes[labelStyleBody] = bodySize

	tmpImg := image.NewRGBA(image.Rect(0, 0, 1, 1))
	for style := labelStyleTitle; style < styleCount; style++ {
		fonts.faces[style] = truetype.NewFace(fonts.fonts[style], &truetype.Options{
			Size: fonts.sizes[style],
			DPI:  params.Dpi,
		})
		fonts.contexts[style] = createContext(fonts.fonts[style], fonts.sizes[style], tmpImg, params.Dpi)
		fonts.lineSpace[style] = fonts.contexts[style].PointToFixed(fonts.sizes[style]).Round()
	}
	return fonts
}

func buildLabelBlocks(params *GenerateParameters) []labelBlock {
	if params.Content == nil {
		text := params.DescriptionText
		if params.AdditionalInformation != nil {
			text += "\n" + *params.AdditionalInformation
		}
		if text == "" {
			return nil
		}
		return []labelBlock{{text: text, style: labelStyleBody}}
	}

	content := params.Content
	var blocks []labelBlock
	if name := strings.TrimSpace(content.Name); name != "" {
		blocks = append(blocks, labelBlock{text: name, style: labelStyleName})
	}
	if content.ShowDescription {
		if description := strings.TrimSpace(content.Description); description != "" {
			blocks = append(blocks, labelBlock{text: description, style: labelStyleBody})
		}
	}
	if content.ShowTags {
		tags := sortedTagNames(content.Tags)
		if len(tags) > 0 {
			blocks = append(blocks, labelBlock{text: strings.Join(tags, ", "), style: labelStyleBody, icon: iconTag})
		}
	}
	if content.ShowLocation {
		if location := strings.TrimSpace(content.Location); location != "" {
			blocks = append(blocks, labelBlock{text: location, style: labelStyleBody, icon: iconLocation})
		}
	}
	if params.AdditionalInformation != nil {
		if additional := strings.TrimSpace(*params.AdditionalInformation); additional != "" {
			blocks = append(blocks, labelBlock{text: additional, style: labelStyleBody})
		}
	}
	return blocks
}

func planLabelLayout(params *GenerateParameters, fonts *labelFonts) labelLayoutPlan {
	maxWidth := params.Width - (params.Margin * 2) - params.ComponentPadding
	rightWidth := maxWidth - params.QrSize
	if rightWidth < 1 {
		rightWidth = 1
	}
	if maxWidth < 1 {
		maxWidth = 1
	}

	titleSpacing := fonts.lineSpace[labelStyleTitle]
	titleLines, _ := wrapText(params.TitleText, fonts.faces[labelStyleTitle], rightWidth, -1, titleSpacing, fonts.contexts[labelStyleTitle])
	titleHeight := titleSpacing * len(titleLines)

	iconSize := int(fonts.sizes[labelStyleBody] + 0.5)
	if iconSize < 12 {
		iconSize = 12
	}
	iconGap := int(fonts.sizes[labelStyleBody]*0.25 + 0.5)
	if iconGap < 2 {
		iconGap = 2
	}
	iconIndent := iconSize + iconGap

	plan := labelLayoutPlan{
		iconSize: iconSize,
		iconGap:  iconGap,
	}
	for _, line := range titleLines {
		plan.titleLines = append(plan.titleLines, plannedLabelLine{text: line, style: labelStyleTitle})
	}

	rightRemainingHeight := params.QrSize - titleHeight
	bottomMode := false
	for _, block := range buildLabelBlocks(params) {
		prefix := 0
		if block.icon != iconNone {
			prefix = iconIndent
		}
		style := block.style
		spacing := fonts.lineSpace[style]
		widthClamp := func(width int) int {
			if width < 1 {
				return 1
			}
			return width
		}

		if bottomMode {
			lines, _ := wrapText(block.text, fonts.faces[style], widthClamp(maxWidth-prefix), -1, spacing, fonts.contexts[style])
			for index, line := range lines {
				planned := plannedLabelLine{text: line, style: style, indent: prefix}
				if index == 0 && block.icon != iconNone {
					planned.icon = block.icon
				}
				plan.bottomLines = append(plan.bottomLines, planned)
			}
			continue
		}

		lines, remaining := wrapText(block.text, fonts.faces[style], widthClamp(rightWidth-prefix), rightRemainingHeight, spacing, fonts.contexts[style])
		emitted := 0
		for index, line := range lines {
			planned := plannedLabelLine{text: line, style: style, indent: prefix}
			if index == 0 && block.icon != iconNone {
				planned.icon = block.icon
			}
			plan.rightLines = append(plan.rightLines, planned)
			rightRemainingHeight -= spacing
			emitted++
		}
		if remaining != "" {
			bottomMode = true
			bottomLines, _ := wrapText(remaining, fonts.faces[style], widthClamp(maxWidth-prefix), -1, spacing, fonts.contexts[style])
			for index, line := range bottomLines {
				planned := plannedLabelLine{text: line, style: style, indent: prefix}
				if emitted == 0 && index == 0 && block.icon != iconNone {
					planned.icon = block.icon
				}
				plan.bottomLines = append(plan.bottomLines, planned)
			}
		}
	}

	totalHeight := params.Margin
	totalHeight += titleHeight
	totalHeight += params.ComponentPadding / 4
	for _, line := range plan.rightLines {
		totalHeight += fonts.lineSpace[line.style]
	}
	if len(plan.bottomLines) > 0 {
		totalHeight = max(params.Margin+params.QrSize+params.ComponentPadding/2, totalHeight)
		plan.bottomStartY = totalHeight
		for _, line := range plan.bottomLines {
			totalHeight += fonts.lineSpace[line.style]
		}
		totalHeight += params.Margin
	}
	plan.totalHeight = totalHeight
	return plan
}

func drawLabelIcon(img *image.RGBA, icon labelIconKind, x, y, size int) {
	var rows [24]string
	switch icon {
	case iconTag:
		rows = tagIconRows
	case iconLocation:
		rows = locationIconRows
	default:
		return
	}
	cell := float64(size) / 24.0
	black := &image.Uniform{C: color.Black}
	for row := 0; row < 24; row++ {
		for column := 0; column < 24; column++ {
			if rows[row][column] != '#' {
				continue
			}
			x0 := x + int(float64(column)*cell+0.5)
			x1 := x + int(float64(column+1)*cell+0.5)
			y0 := y + int(float64(row)*cell+0.5)
			y1 := y + int(float64(row+1)*cell+0.5)
			if x1 <= x0 {
				x1 = x0 + 1
			}
			if y1 <= y0 {
				y1 = y0 + 1
			}
			draw.Draw(img, image.Rect(x0, y0, x1, y1), black, image.Point{}, draw.Over)
		}
	}
}

func drawPlannedLine(img *image.RGBA, contexts *[styleCount]*freetype.Context, fonts *labelFonts, line plannedLabelLine, baseX, y, iconSize int) (int, error) {
	spacing := fonts.lineSpace[line.style]
	if line.icon != iconNone {
		iconY := y + max(0, (spacing-iconSize)/2)
		drawLabelIcon(img, line.icon, baseX, iconY, iconSize)
	}
	pt := freetype.Pt(baseX+line.indent, y+spacing)
	if _, err := contexts[line.style].DrawString(line.text, pt); err != nil {
		return y, err
	}
	return y + spacing, nil
}

func measureString(text string, face font.Face, ctx *freetype.Context) int {
	width := 0
	for _, r := range text {
		awidth, _ := face.GlyphAdvance(r)
		width += awidth.Round()
	}
	return ctx.PointToFixed(float64(width)).Round()
}

func wrapText(text string, face font.Face, maxWidth int, maxHeight int, lineHeight int, ctx *freetype.Context) ([]string, string) {
	lines := strings.Split(text, "\n")
	unlimitedHeight := maxHeight == -1
	var wrappedLines []string
	currentHeight := 0
	processedChars := 0

	for _, line := range lines {
		words := strings.Fields(line)
		if len(words) == 0 {
			wrappedLines = append(wrappedLines, "")
			processedChars += 1
			if !unlimitedHeight {
				currentHeight += lineHeight
				if currentHeight > maxHeight {
					return wrappedLines[:len(wrappedLines)-1], text[min(processedChars, len(text)):]
				}
			}
			continue
		}

		currentLine := words[0]
		for _, word := range words[1:] {
			testLine := currentLine + " " + word
			width := measureString(testLine, face, ctx)

			if width <= maxWidth {
				currentLine = testLine
			} else {
				wrappedLines = append(wrappedLines, currentLine)
				processedChars += len(currentLine) + 1
				if !unlimitedHeight {
					currentHeight += lineHeight
					if currentHeight > maxHeight {
						return wrappedLines[:len(wrappedLines)-1], text[processedChars-len(currentLine)-1:]
					}
				}
				currentLine = word
			}
		}

		wrappedLines = append(wrappedLines, currentLine)
		processedChars += len(currentLine) + 1
		if !unlimitedHeight {
			currentHeight += lineHeight
			if currentHeight > maxHeight {
				return wrappedLines[:len(wrappedLines)-1], text[processedChars-len(currentLine)-1:]
			}
		}
	}

	return wrappedLines, ""
}

func loadFont(cfg *config.Config, fontType FontType) (*truetype.Font, error) {
	var fontPath *string
	var fallbackData []byte

	switch fontType {
	case FontTypeRegular:
		if cfg != nil && cfg.LabelMaker.RegularFontPath != nil {
			fontPath = cfg.LabelMaker.RegularFontPath
		}
		fallbackData = gomedium.TTF
	case FontTypeBold:
		if cfg != nil && cfg.LabelMaker.BoldFontPath != nil {
			fontPath = cfg.LabelMaker.BoldFontPath
		}
		fallbackData = gobold.TTF
	default:
		return nil, fmt.Errorf("unknown font type: %d", fontType)
	}

	if fontPath != nil && *fontPath != "" {
		data, err := os.ReadFile(*fontPath)
		if err != nil {
			log.Warn().Str("event", oplog.EventLabelmaker).Str("code", "font_load_failed").Str("error_type", oplog.ErrorType(err)).Msg("failed to load font, using fallback font")
		} else {
			font, err := truetype.Parse(data)
			if err != nil {
				log.Warn().Str("event", oplog.EventLabelmaker).Str("code", "font_parse_failed").Str("error_type", oplog.ErrorType(err)).Msg("failed to parse font, using fallback font")
			} else {
				log.Info().Str("event", oplog.EventLabelmaker).Str("code", "font_loaded").Msg("successfully loaded font")
				return font, nil
			}
		}
	}

	font, err := truetype.Parse(fallbackData)
	if err != nil {
		return nil, err
	}

	return font, nil
}

func GenerateLabel(w io.Writer, params *GenerateParameters, cfg *config.Config) error {
	if err := params.Validate(); err != nil {
		return err
	}

	// If LabelServiceUrl is configured, fetch the label from the URL instead of generating it
	if cfg != nil && cfg.LabelMaker.LabelServiceUrl != nil && *cfg.LabelMaker.LabelServiceUrl != "" {
		log.Info().Str("event", oplog.EventLabelmaker).Str("code", "label_service_configured").Msg("label service configured")

		return fetchLabelFromURL(w, *cfg.LabelMaker.LabelServiceUrl, params, cfg)
	}

	regularFont, err := loadFont(cfg, FontTypeRegular)
	if err != nil {
		return err
	}

	boldFont, err := loadFont(cfg, FontTypeBold)
	if err != nil {
		return err
	}

	// Create QR code
	qr, err := qrcode.New(params.URL, qrcode.Medium)
	if err != nil {
		return err
	}
	qr.DisableBorder = true
	qrImage := qr.Image(params.QrSize)

	fonts := newLabelFonts(params, regularFont, boldFont)
	plan := planLabelLayout(params, fonts)

	requiredHeight := params.Height
	if params.DynamicLength {
		requiredHeight = max(plan.totalHeight, params.QrSize+(params.Margin*2))
	}

	// Create the actual image with calculated height
	bounds := image.Rect(0, 0, params.Width, requiredHeight)
	img := image.NewRGBA(bounds)
	draw.Draw(img, bounds, &image.Uniform{C: color.White}, image.Point{}, draw.Src)

	// Draw QR code onto the image
	draw.Draw(img,
		image.Rect(params.Margin, params.Margin, params.QrSize+params.Margin, params.QrSize+params.Margin),
		qrImage,
		image.Point{},
		draw.Over)

	var contexts [styleCount]*freetype.Context
	for style := labelStyleTitle; style < styleCount; style++ {
		contexts[style] = createContext(fonts.fonts[style], fonts.sizes[style], img, params.Dpi)
	}

	textXRight := params.Margin + params.ComponentPadding + params.QrSize
	textY := params.Margin - 8

	// Draw title
	for _, line := range plan.titleLines {
		textY, err = drawPlannedLine(img, &contexts, fonts, line, textXRight, textY, plan.iconSize)
		if err != nil {
			return err
		}
	}

	// Draw structured content right from QR Code
	textY += params.ComponentPadding / 4
	for _, line := range plan.rightLines {
		textY, err = drawPlannedLine(img, &contexts, fonts, line, textXRight, textY, plan.iconSize)
		if err != nil {
			return err
		}
	}

	// Draw overflow below QR Code
	bottomY := plan.bottomStartY
	for _, line := range plan.bottomLines {
		bottomY, err = drawPlannedLine(img, &contexts, fonts, line, params.Margin, bottomY, plan.iconSize)
		if err != nil {
			return err
		}
	}

	return png.Encode(w, img)
}

// Helper function to create freetype context
func createContext(font *truetype.Font, size float64, img *image.RGBA, dpi float64) *freetype.Context {
	c := freetype.NewContext()
	c.SetDPI(dpi)
	c.SetFont(font)
	c.SetFontSize(size)
	c.SetClip(img.Bounds())
	c.SetDst(img)
	c.SetSrc(image.NewUniform(color.Black))
	return c
}

// fetchLabelFromURL fetches an image from the specified URL and writes it to the writer
func fetchLabelFromURL(w io.Writer, serviceURL string, params *GenerateParameters, cfg *config.Config) error {
	// Parse the base URL
	baseURL, err := url.Parse(serviceURL)
	if err != nil {
		return fmt.Errorf("failed to parse label service URL")
	}

	// Build query parameters with the same attributes passed to print command
	query := url.Values{}
	query.Set("Width", fmt.Sprintf("%d", params.Width))
	query.Set("Height", fmt.Sprintf("%d", params.Height))
	query.Set("QrSize", fmt.Sprintf("%d", params.QrSize))
	query.Set("Margin", fmt.Sprintf("%d", params.Margin))
	query.Set("ComponentPadding", fmt.Sprintf("%d", params.ComponentPadding))
	query.Set("TitleText", params.TitleText)
	query.Set("TitleFontSize", fmt.Sprintf("%f", params.TitleFontSize))
	query.Set("DescriptionText", params.DescriptionText)
	query.Set("DescriptionFontSize", fmt.Sprintf("%f", params.DescriptionFontSize))
	query.Set("Dpi", fmt.Sprintf("%f", params.Dpi))
	query.Set("URL", params.URL)
	query.Set("DynamicLength", fmt.Sprintf("%t", params.DynamicLength))

	// Add AdditionalInformation if it exists
	if params.AdditionalInformation != nil {
		query.Set("AdditionalInformation", *params.AdditionalInformation)
	}

	// Structured content is additive: existing services keep reading
	// TitleText and DescriptionText, while new services can use the
	// visibility flags and structured description, tags and location.
	if params.Content != nil {
		query.Set("ShowDescription", fmt.Sprintf("%t", params.Content.ShowDescription))
		query.Set("ShowTags", fmt.Sprintf("%t", params.Content.ShowTags))
		query.Set("ShowLocation", fmt.Sprintf("%t", params.Content.ShowLocation))
		query.Set("Description", params.Content.Description)
		query.Set("Tags", strings.Join(sortedTagNames(params.Content.Tags), ","))
		query.Set("Location", params.Content.Location)
	}

	// Set the query parameters
	baseURL.RawQuery = query.Encode()
	finalServiceURL := baseURL.String()

	log.Info().Str("event", oplog.EventLabelmaker).Str("code", "label_fetch_started").Msg("fetching label from service")

	// Use configured timeout or default to 30 seconds
	timeout := 30 * time.Second
	if cfg != nil && cfg.LabelMaker.LabelServiceTimeout != nil {
		timeout = *cfg.LabelMaker.LabelServiceTimeout
	}

	// Create HTTP client with configurable timeout
	client := &http.Client{
		Timeout: timeout,
	}

	// Create HTTP request with custom headers
	req, err := http.NewRequest("GET", finalServiceURL, nil)
	if err != nil {
		return fmt.Errorf("failed to create label service request")
	}

	// Set custom headers
	req.Header.Set("User-Agent", "Homebox-LabelMaker/1.0")
	req.Header.Set("Accept", "image/*")

	// Make HTTP request to the label service
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to fetch label from service")
	}

	// Check if the response status is OK
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("label service returned status %d", resp.StatusCode)
	}

	// Check if the response is an image
	contentType := resp.Header.Get("Content-Type")
	if !strings.HasPrefix(contentType, "image/") {
		return fmt.Errorf("label service returned invalid content type")
	}

	// Set default max response size (10MB)
	maxResponseSize := int64(10 << 20)
	if cfg != nil {
		maxResponseSize = cfg.Web.MaxUploadSize << 20
	}
	limitedReader := io.LimitReader(resp.Body, maxResponseSize)

	// Copy the response body to the writer
	_, err = io.Copy(w, limitedReader)
	if err != nil {
		return fmt.Errorf("failed to write fetched label data: %w", err)
	}

	if err := resp.Body.Close(); err != nil {
		log.Warn().Str("event", oplog.EventLabelmaker).Str("code", "response_close_failed").Str("error_type", oplog.ErrorType(err)).Msg("failed to close response body")
	}

	return nil
}

// splitCommandTemplate splits a print-command template into argv tokens on
// whitespace, treating any `{{ ... }}` template action as opaque so that
// whitespace *inside* an action (e.g. `{{ .FileName }}`) does not split the
// token. This lets the admin's spacing define argument boundaries up front,
// before any user-controlled value is substituted in.
func splitCommandTemplate(s string) []string {
	var (
		parts    []string
		cur      strings.Builder
		inAction bool
	)
	runes := []rune(s)
	for i := 0; i < len(runes); i++ {
		switch {
		case !inAction && i+1 < len(runes) && runes[i] == '{' && runes[i+1] == '{':
			inAction = true
			cur.WriteRune(runes[i])
			cur.WriteRune(runes[i+1])
			i++
		case inAction && i+1 < len(runes) && runes[i] == '}' && runes[i+1] == '}':
			inAction = false
			cur.WriteRune(runes[i])
			cur.WriteRune(runes[i+1])
			i++
		case !inAction && unicode.IsSpace(runes[i]):
			if cur.Len() > 0 {
				parts = append(parts, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(runes[i])
		}
	}
	if cur.Len() > 0 {
		parts = append(parts, cur.String())
	}
	return parts
}

func PrintLabel(cfg *config.Config, params *GenerateParameters) error {
	tmpFile := filepath.Join(os.TempDir(), fmt.Sprintf("label-%d.png", time.Now().UnixNano()))
	f, err := os.OpenFile(tmpFile, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer func() {
		_ = f.Close()
		if err := os.Remove(f.Name()); err != nil {
			log.Warn().Str("event", oplog.EventLabelmaker).Str("code", "temp_file_remove_failed").Str("error_type", oplog.ErrorType(err)).Msg("failed to remove temporary label file")
		}
	}()

	err = GenerateLabel(f, params, cfg)
	if err != nil {
		return err
	}

	if cfg.LabelMaker.PrintCommand == nil {
		return fmt.Errorf("no print command specified")
	}

	additionalInformation := func() string {
		if params.AdditionalInformation != nil {
			return *params.AdditionalInformation
		}
		return ""
	}()
	templateData := map[string]string{
		"FileName":              f.Name(),
		"Width":                 fmt.Sprintf("%d", params.Width),
		"Height":                fmt.Sprintf("%d", params.Height),
		"QrSize":                fmt.Sprintf("%d", params.QrSize),
		"Margin":                fmt.Sprintf("%d", params.Margin),
		"ComponentPadding":      fmt.Sprintf("%d", params.ComponentPadding),
		"TitleText":             params.TitleText,
		"TitleFontSize":         fmt.Sprintf("%f", params.TitleFontSize),
		"DescriptionText":       params.DescriptionText,
		"DescriptionFontSize":   fmt.Sprintf("%f", params.DescriptionFontSize),
		"AdditionalInformation": additionalInformation,
		"Dpi":                   fmt.Sprintf("%f", params.Dpi),
		"URL":                   params.URL,
		"DynamicLength":         fmt.Sprintf("%t", params.DynamicLength),
	}
	// SECURITY: split the admin-configured command into argv tokens *before*
	// substituting any values, then render each token independently. Several of
	// these fields (TitleText/DescriptionText, derived from item and location
	// names) are controlled by any authenticated user. If we rendered first and
	// split on whitespace afterwards, a user could embed spaces in an item name
	// to smuggle extra arguments into the print binary (argument injection).
	// Per-token rendering keeps every substituted value confined to the single
	// argv entry the admin placed it in, regardless of its contents.
	var commandParts []string
	for _, rawPart := range splitCommandTemplate(*cfg.LabelMaker.PrintCommand) {
		tmpl, err := template.New("command").Parse(rawPart)
		if err != nil {
			return fmt.Errorf("invalid print command template: %w", err)
		}
		builder := &strings.Builder{}
		if err := tmpl.Execute(builder, templateData); err != nil {
			return err
		}
		// Drop tokens that render empty so an unset placeholder doesn't become a
		// stray empty argument — matching the previous whitespace-collapsing
		// behavior without re-splitting rendered output.
		if rendered := builder.String(); rendered != "" {
			commandParts = append(commandParts, rendered)
		}
	}
	if len(commandParts) == 0 {
		return nil
	}

	command := exec.Command(commandParts[0], commandParts[1:]...)

	_, err = command.CombinedOutput()
	if err != nil {
		return err
	}

	return nil
}
