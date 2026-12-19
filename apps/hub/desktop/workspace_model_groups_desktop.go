//go:build desktop

package hubdesktop

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

type modelGroupInput struct {
	ID   string
	Name string
}

type modelGroupBucket struct {
	Label string
	Count int
}

type modelGroupMode uint8

const (
	modelGroupNone modelGroupMode = iota
	modelGroupByVendor
	modelGroupBySeries
)

type modelGroupClassification struct {
	Mode    modelGroupMode
	Buckets []modelGroupBucket
}

func (c modelGroupClassification) Active() bool {
	return c.Mode != modelGroupNone && len(c.Buckets) >= 2
}

func (c modelGroupClassification) LabelFor(id, name string) string {
	switch c.Mode {
	case modelGroupByVendor:
		return modelVendorGroup(id, name)
	case modelGroupBySeries:
		return modelSeriesGroup(id, name)
	default:
		return ""
	}
}

// modelVendorGroup extracts a clean vendor / product-line bucket for mixed
// catalogs such as OpenRouter (e.g. "anthropic/claude-sonnet-4" -> "Claude",
// "openai/gpt-5.4" -> "GPT", "deepseek/deepseek-r1" -> "DeepSeek").
func modelVendorGroup(modelID, displayName string) string {
	id := strings.ToLower(strings.TrimSpace(modelID))
	name := strings.ToLower(strings.TrimSpace(displayName))
	prefix := ""
	if slash := strings.IndexByte(id, '/'); slash > 0 {
		prefix = id[:slash]
	}
	switch prefix {
	case "anthropic":
		return "Claude"
	case "openai":
		return "GPT"
	case "google":
		return "Gemini"
	case "deepseek":
		return "DeepSeek"
	case "qwen":
		return "Qwen"
	case "meta-llama", "meta":
		return "Llama"
	case "x-ai", "xai":
		return "Grok"
	case "mistralai", "mistral":
		return "Mistral"
	case "moonshotai", "moonshot":
		return "Kimi"
	case "z-ai", "zhipu", "thudm":
		return "GLM"
	case "minimax":
		return "MiniMax"
	case "cohere":
		return "Cohere"
	case "perplexity":
		return "Perplexity"
	case "amazon":
		return "Nova"
	case "nvidia":
		return "NVIDIA"
	case "bytedance", "bytedance-seed":
		return "Doubao"
	}
	combined := id + " " + name
	switch {
	case strings.Contains(combined, "claude"):
		return "Claude"
	case strings.Contains(combined, "gpt") || strings.Contains(combined, "chatgpt") || isOpenAIReasoningModel(id):
		return "GPT"
	case strings.Contains(combined, "gemini") || strings.Contains(combined, "gemma"):
		return "Gemini"
	case strings.Contains(combined, "deepseek"):
		return "DeepSeek"
	case strings.Contains(combined, "qwen") || strings.Contains(combined, "qwq"):
		return "Qwen"
	case strings.Contains(combined, "llama"):
		return "Llama"
	case strings.Contains(combined, "grok"):
		return "Grok"
	case strings.Contains(combined, "mistral") || strings.Contains(combined, "codestral") || strings.Contains(combined, "pixtral"):
		return "Mistral"
	case strings.Contains(combined, "kimi") || strings.Contains(combined, "moonshot"):
		return "Kimi"
	case strings.Contains(combined, "glm"):
		return "GLM"
	case strings.Contains(combined, "minimax"):
		return "MiniMax"
	}
	if prefix != "" {
		return titleCaseVendor(prefix)
	}
	return "其他"
}

func isOpenAIReasoningModel(id string) bool {
	base := id
	if slash := strings.LastIndexByte(base, '/'); slash >= 0 {
		base = base[slash+1:]
	}
	for _, p := range []string{"o1", "o3", "o4"} {
		if base == p || strings.HasPrefix(base, p+"-") || strings.HasPrefix(base, p+".") {
			return true
		}
	}
	return false
}

func titleCaseVendor(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "其他"
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool { return r == '-' || r == '_' || r == ' ' })
	for i, part := range parts {
		runes := []rune(part)
		if len(runes) > 0 {
			runes[0] = unicode.ToUpper(runes[0])
			parts[i] = string(runes)
		}
	}
	return strings.Join(parts, " ")
}

// modelSeriesGroup extracts a compact version/series bucket for single-brand or
// local subscription lists (e.g. "gpt-6.3-astra" -> "6.3", "gpt-6.2-sol" ->
// "6.2", "gpt-5.4" -> "5.4", "o3" -> "o 系列", "claude-opus-4-6" -> "4.6").
func modelSeriesGroup(modelID, displayName string) string {
	id := strings.ToLower(strings.TrimSpace(modelID))
	if id == "engine-default" {
		return "默认"
	}
	base := id
	if slash := strings.LastIndexByte(base, '/'); slash >= 0 {
		base = base[slash+1:]
	}
	if isOpenAIReasoningModel(base) {
		return "o 系列"
	}
	if strings.HasPrefix(base, "gpt-4o") {
		return "4o"
	}
	if ver := extractMajorMinor(base); ver != "" {
		return ver
	}
	if ver := extractMajorMinor(strings.ToLower(displayName)); ver != "" {
		return ver
	}
	switch {
	case strings.Contains(base, "opus"):
		return "Opus"
	case strings.Contains(base, "sonnet"):
		return "Sonnet"
	case strings.Contains(base, "haiku"):
		return "Haiku"
	case strings.Contains(base, "deepseek-r1"):
		return "R1"
	case strings.Contains(base, "deepseek-v3"):
		return "V3"
	case strings.Contains(base, "codex"):
		return "Codex"
	}
	return "其他"
}

// extractMajorMinor finds the first clean "X.Y" or Claude-style "-4-6" version
// token inside a model identifier (ignoring 8-digit date stamps like 20250514).
func extractMajorMinor(s string) string {
	n := len(s)
	for i := 0; i < n; i++ {
		if s[i] < '0' || s[i] > '9' {
			continue
		}
		if i > 0 && s[i-1] >= '0' && s[i-1] <= '9' {
			continue
		}
		// Must start at token boundary or right after a letter/separator.
		j := i
		for j < n && s[j] >= '0' && s[j] <= '9' {
			j++
		}
		majorLen := j - i
		if majorLen == 0 || majorLen > 2 {
			i = j
			continue
		}
		if j+1 < n && (s[j] == '.' || s[j] == '-') && s[j+1] >= '0' && s[j+1] <= '9' {
			sep := s[j]
			k := j + 1
			for k < n && s[k] >= '0' && s[k] <= '9' {
				k++
			}
			minorLen := k - (j + 1)
			// Avoid matching date tokens or trailing 4-digit years; for '-' separator
			// only treat single-digit minor (e.g. claude-sonnet-4-5 -> 4.5) as version.
			if minorLen == 1 || (sep == '.' && minorLen == 2) {
				if k < n && s[k] >= 'a' && s[k] <= 'z' && sep == '-' {
					i = k
					continue
				}
				return s[i:j] + "." + s[j+1:k]
			}
		}
		i = j
	}
	return ""
}

// classifyModelGroups chooses vendor grouping when a list spans multiple
// distinct vendors (e.g. OpenRouter: Claude, GPT, Gemini, DeepSeek), and falls
// back to version/series grouping for single-brand or local subscription lists
// (e.g. Codex: 6.3, 6.2, 6.1, 5.4, o 系列).
func classifyModelGroups(items []modelGroupInput, forceVendor bool) modelGroupClassification {
	if len(items) < 2 {
		return modelGroupClassification{}
	}
	vendorCounts := map[string]int{}
	hasSlash := false
	for _, item := range items {
		if item.ID == "engine-default" {
			continue
		}
		if strings.Contains(item.ID, "/") {
			hasSlash = true
		}
		vendorCounts[modelVendorGroup(item.ID, item.Name)]++
	}
	realVendors := 0
	for k := range vendorCounts {
		if k != "其他" {
			realVendors++
		}
	}
	if forceVendor || realVendors >= 2 || (hasSlash && len(vendorCounts) >= 2) {
		counts := map[string]int{}
		for _, item := range items {
			if item.ID == "engine-default" {
				continue
			}
			counts[modelVendorGroup(item.ID, item.Name)]++
		}
		if len(counts) >= 2 {
			return modelGroupClassification{Mode: modelGroupByVendor, Buckets: sortVendorBuckets(counts)}
		}
	}
	seriesCounts := map[string]int{}
	for _, item := range items {
		if item.ID == "engine-default" {
			continue
		}
		seriesCounts[modelSeriesGroup(item.ID, item.Name)]++
	}
	if len(seriesCounts) >= 2 {
		return modelGroupClassification{Mode: modelGroupBySeries, Buckets: sortSeriesBuckets(seriesCounts)}
	}
	return modelGroupClassification{}
}

var vendorDisplayRank = map[string]int{
	"Claude":   1,
	"GPT":      2,
	"Gemini":   3,
	"DeepSeek": 4,
	"Qwen":     5,
	"Grok":     6,
	"Llama":    7,
	"Mistral":  8,
	"Kimi":     9,
	"GLM":      10,
	"MiniMax":  11,
}

func sortVendorBuckets(counts map[string]int) []modelGroupBucket {
	out := make([]modelGroupBucket, 0, len(counts))
	for label, count := range counts {
		out = append(out, modelGroupBucket{Label: label, Count: count})
	}
	slices.SortFunc(out, func(a, b modelGroupBucket) int {
		if a.Label == "其他" && b.Label != "其他" {
			return 1
		}
		if b.Label == "其他" && a.Label != "其他" {
			return -1
		}
		ra, oa := vendorDisplayRank[a.Label]
		rb, ob := vendorDisplayRank[b.Label]
		if oa && ob && ra != rb {
			return cmp.Compare(ra, rb)
		}
		if oa != ob {
			if oa {
				return -1
			}
			return 1
		}
		if a.Count != b.Count {
			return cmp.Compare(b.Count, a.Count)
		}
		return cmp.Compare(a.Label, b.Label)
	})
	return out
}

func parseVersionRank(label string) (major, minor int, ok bool) {
	parts := strings.Split(label, ".")
	if len(parts) != 2 {
		return 0, 0, false
	}
	ma, err1 := strconv.Atoi(parts[0])
	mi, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return ma, mi, true
}

func sortSeriesBuckets(counts map[string]int) []modelGroupBucket {
	out := make([]modelGroupBucket, 0, len(counts))
	for label, count := range counts {
		out = append(out, modelGroupBucket{Label: label, Count: count})
	}
	slices.SortFunc(out, func(a, b modelGroupBucket) int {
		if a.Label == "其他" && b.Label != "其他" {
			return 1
		}
		if b.Label == "其他" && a.Label != "其他" {
			return -1
		}
		ma, mia, oka := parseVersionRank(a.Label)
		mb, mib, okb := parseVersionRank(b.Label)
		if oka && okb {
			if ma != mb {
				return cmp.Compare(mb, ma) // Newest major first (6.3 > 6.2 > 6.1 > 5.4)
			}
			return cmp.Compare(mib, mia)
		}
		if oka != okb {
			if oka {
				return -1
			}
			return 1
		}
		if a.Count != b.Count {
			return cmp.Compare(b.Count, a.Count)
		}
		return cmp.Compare(a.Label, b.Label)
	})
	return out
}

// buildModelGroupFilterBar renders a compact, wrapping row of vendor/series
// filter pills ("全部" + each bucket with count). Returns early when fewer than
// two buckets exist so short lists stay uncluttered.
func buildModelGroupFilterBar(c *ui.Context, key, label, selected string, groups modelGroupClassification, onSelect func(string)) {
	if !groups.Active() {
		return
	}
	t := c.Theme()
	ui.Row(c.Key(key)).Label(label).FillWidth().Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
		renderChip := func(chipKey, text, value string, count int) {
			active := selected == value
			btn := ui.ButtonBase(c.Key("grp-"+chipKey)).Label(label+": "+text).Role(ui.RoleRadio).Checked(active).
				Height(24).Padding(0, 9).Gap(4).Radius(theme.RadiusPill).AlignItems(ui.Center).Justify(ui.Center).
				FocusRing(false).OnClick(func() { onSelect(value) })
			if active {
				btn.Background(workspacePalette(c).selection).TextColor(t.Accent)
			} else if btn.Hovered() || btn.FocusVisible() {
				btn.Background(workspacePalette(c).hover).TextColor(t.Text)
			} else {
				btn.Background(workspacePalette(c).subtle).TextColor(t.TextMuted)
			}
			btn.DrawOver(func(painter *ui.Painter, bounds ui.Rect) {
				if btn.FocusVisible() {
					paintWorkspaceInputStroke(painter, bounds, theme.RadiusPill, t, t.Border, true, false)
					return
				}
				if active {
					painter.Stroke(bounds, t.Accent.Alpha(.35), theme.RadiusPill, 1)
				} else {
					painter.Stroke(bounds, t.Border.Alpha(.7), theme.RadiusPill, 1)
				}
			})
			btn.Children(func() {
				weight := 400
				if active {
					weight = 600
				}
				ui.Text(c, text).FontSize(workspaceFontCaption).FontWeight(weight).LineHeight(1.3).SingleLine()
				if count > 0 {
					countColor := t.TextMuted
					if active {
						countColor = t.Accent.Alpha(.75)
					}
					ui.Text(c, fmt.Sprintf("%d", count)).FontSize(10).LineHeight(1.2).TextColor(countColor).SingleLine()
				}
			})
		}
		renderChip("all", "全部", "", 0)
		for _, bucket := range groups.Buckets {
			renderChip(bucket.Label, bucket.Label, bucket.Label, bucket.Count)
		}
	})
}
