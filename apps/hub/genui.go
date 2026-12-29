package hub

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ActionSheet contains only visible data. Neither action nor choice carries
// a hidden prompt, URL, tool name, or executable payload.
type ActionSheet struct {
	ID, Title        string
	Facts            [][2]string
	Choice           string
	Options, Actions []string
}

func ValidActionLabel(s string) bool {
	return s != "" && len(s) <= 64 && utf8.ValidString(s) && strings.TrimSpace(s) == s && !strings.ContainsAny(s, "|\u2028\u2029") && strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) < 0
}

func ParseActionSheet(source string) (ActionSheet, bool) {
	return parseActionSheet(source, false)
}

// PreviewActionSheet accepts only terminated lines. It deliberately omits
// all action and option labels until a complete reply passes validation.
func PreviewActionSheet(text string) (ActionSheet, bool) {
	const fence = "```alva-ui\n"
	start := strings.LastIndex(text, fence)
	if start < 0 || start > 0 && text[start-1] != '\n' {
		return ActionSheet{}, false
	}
	body := text[start+len(fence):]
	if len(body) > 2053 {
		return ActionSheet{}, false
	}
	body, _, ok := strings.Cut(body, "\n```")
	if !ok {
		end := strings.LastIndexByte(body, '\n')
		if end < 0 {
			return ActionSheet{}, false
		}
		body = body[:end]
	}
	return parseActionSheet(body, true)
}

func parseActionSheet(source string, preview bool) (ActionSheet, bool) {
	var sheet ActionSheet
	if len(source) > 2048 {
		return sheet, false
	}
	lines := strings.Split(strings.TrimSpace(source), "\n")
	if len(lines) > 14 {
		return sheet, false
	}
	seen := map[string]bool{}
	for i, line := range lines {
		fields := strings.Split(strings.TrimSuffix(line, "\r"), "|")
		for _, v := range fields {
			if !ValidActionLabel(v) {
				return ActionSheet{}, false
			}
		}
		if i == 0 {
			if len(fields) != 3 || fields[0] != "v1" || len(fields[1]) > 32 || strings.Trim(fields[1], "abcdefghijklmnopqrstuvwxyz0123456789_-") != "" {
				return ActionSheet{}, false
			}
			sheet.ID, sheet.Title = fields[1], fields[2]
			continue
		}
		switch fields[0] {
		case "fact":
			if len(fields) != 3 || len(sheet.Facts) >= 8 || seen["f:"+fields[1]] {
				return ActionSheet{}, false
			}
			seen["f:"+fields[1]] = true
			sheet.Facts = append(sheet.Facts, [2]string{fields[1], fields[2]})
		case "choose":
			if len(fields) < 4 || len(fields) > 8 || sheet.Choice != "" {
				return ActionSheet{}, false
			}
			sheet.Choice, sheet.Options = fields[1], fields[2:]
			for _, o := range sheet.Options {
				if seen["o:"+o] {
					return ActionSheet{}, false
				}
				seen["o:"+o] = true
			}
		case "ask":
			if len(fields) != 2 || len(sheet.Actions) >= 4 || seen["a:"+fields[1]] {
				return ActionSheet{}, false
			}
			seen["a:"+fields[1]] = true
			sheet.Actions = append(sheet.Actions, fields[1])
		default:
			return ActionSheet{}, false
		}
	}
	if preview {
		return ActionSheet{ID: sheet.ID, Title: sheet.Title, Facts: sheet.Facts}, true
	}
	return sheet, len(sheet.Actions) > 0
}

// LastActionSheetFence returns the body of the last complete standalone
// ```alva-ui fenced block in text (allowing trailing closing prose after the
// fence). Prose and earlier examples are left to the usual markdown renderer.
func LastActionSheetFence(text string) (string, bool) {
	const fence = "```alva-ui\n"
	text = strings.ReplaceAll(text, "\r\n", "\n")
	search := text
	for {
		start := strings.LastIndex(search, fence)
		if start < 0 {
			return "", false
		}
		if start > 0 && search[start-1] != '\n' {
			search = search[:start]
			continue
		}
		rest := text[start+len(fence):]
		end := strings.Index(rest, "\n```")
		if end < 0 {
			search = search[:start]
			continue
		}
		after := rest[end+len("\n```"):]
		if after != "" && after[0] != '\n' && after[0] != ' ' && after[0] != '\t' {
			search = search[:start]
			continue
		}
		return rest[:end], true
	}
}

// Only the last complete fence may supply controls. Prose and other
// examples are always left to the usual markdown renderer.
func ReplyActionSheet(text string) (ActionSheet, bool) {
	body, ok := LastActionSheetFence(text)
	if !ok {
		return ActionSheet{}, false
	}
	return ParseActionSheet(body)
}

// SavedActions stores just the explicitly chosen labels. No transcript,
// parameters, selected target, HTML, or permissions persist with a shortcut.
type SavedActions string
type ActionPreference struct {
	Label  string
	Remove bool
}

func (s SavedActions) Labels() []string {
	if s == "" {
		return nil
	}
	return strings.Split(string(s), "\n")
}
func (s SavedActions) validate() error {
	labels := s.Labels()
	if len(labels) > 12 {
		return ErrInvalidPreferences
	}
	seen := map[string]bool{}
	for _, label := range labels {
		if seen[label] || !ValidActionLabel(label) {
			return ErrInvalidPreferences
		}
		seen[label] = true
	}
	return nil
}
func (s SavedActions) change(update ActionPreference) (SavedActions, error) {
	if !ValidActionLabel(update.Label) {
		return s, ErrInvalidPreferences
	}
	labels := s.Labels()
	for i, label := range labels {
		if label == update.Label {
			if update.Remove {
				labels = append(labels[:i], labels[i+1:]...)
			}
			return SavedActions(strings.Join(labels, "\n")), nil
		}
	}
	if update.Remove {
		return s, nil
	}
	v := SavedActions(strings.Join(append(labels, update.Label), "\n"))
	return v, v.validate()
}

// ActionKits are user-installed, data-only panel plugins. The manifest is
// built by the host, never evaluated. Equal content has a stable identity.
type ActionKits string
type KitUpdate struct {
	Manifest string
	Remove   bool
}
type ActionKit struct {
	Manifest, Title, PluginID, Kind string
	Actions                         []string
}

func ParseActionKit(manifest string) (ActionKit, bool) {
	if len(manifest) > 324 {
		return ActionKit{}, false
	}
	fields := strings.Split(manifest, "|")
	if len(fields) < 2 || len(fields) > 5 {
		return ActionKit{}, false
	}
	seen := map[string]bool{}
	for i, label := range fields {
		if !ValidActionLabel(label) || seen[label] {
			return ActionKit{}, false
		}
		if i > 0 {
			seen[label] = true
		}
	}
	sum := sha256.Sum256([]byte(manifest))
	slug := fmt.Sprintf("actions-%x", sum[:12])
	return ActionKit{manifest, fields[0], "right." + slug, WorkspacePluginKindPrefix + slug, fields[1:]}, true
}
func (s ActionKits) List() []ActionKit {
	if s == "" || len(s) > 2600 {
		return nil
	}
	lines := strings.Split(string(s), "\n")
	if len(lines) > 8 {
		return nil
	}
	kits := make([]ActionKit, 0, len(lines))
	titles := map[string]bool{}
	for _, line := range lines {
		kit, ok := ParseActionKit(line)
		if !ok || titles[kit.Title] {
			return nil
		}
		titles[kit.Title] = true
		kits = append(kits, kit)
	}
	return kits
}
func (p *Preferences) applyKit(u KitUpdate) error {
	kit, ok := ParseActionKit(u.Manifest)
	if !ok {
		return ErrInvalidPreferences
	}
	var lines []string
	for _, old := range p.ActionKits.List() {
		if old.Manifest != kit.Manifest {
			lines = append(lines, old.Manifest)
		}
	}
	if !u.Remove {
		lines = append(lines, kit.Manifest)
	}
	next := ActionKits(strings.Join(lines, "\n"))
	if next != "" && next.List() == nil {
		return ErrInvalidPreferences
	}
	p.ActionKits = next
	if u.Remove {
		var err error
		p.PinnedPanels, err = p.PinnedPanels.change(PanelPin{Kind: kit.Kind})
		if err != nil {
			return err
		}
		p.DisabledUIPlugins, err = p.DisabledUIPlugins.change(UIPluginPreference{ID: kit.PluginID, Enabled: true})
		return err
	}
	return nil
}
