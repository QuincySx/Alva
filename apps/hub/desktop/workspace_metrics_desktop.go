// INPUT: The single normal-density Alva Foundation typography and control scale.
// OUTPUT: Shared native presentation values for text, icons, controls and navigation rows.
// POS: [L7 Hub UI] Fixed design mapping; no new preference, density mode or execution behavior.
//go:build desktop

package hubdesktop

import "github.com/QuincySx/Alva/apps/ui/kit/theme"

const (
	workspaceFontCaption         float32 = theme.FontSizeCaption
	workspaceFontBody            float32 = theme.FontSizeBody
	workspaceFontSubtitle        float32 = theme.FontSizeSubtitle
	workspaceFontHeading         float32 = theme.FontSizeHeading
	workspaceFontDisplay         float32 = theme.FontSizeDisplay
	workspaceControlHeight       float32 = theme.ControlHeight
	workspaceIconControlSize     float32 = theme.ControlIcon
	workspaceIconSize            float32 = theme.IconSize
	workspaceIconSmall           float32 = theme.IconSmall
	workspaceNavigationRowHeight float32 = theme.ControlRow
	workspaceReadingLineHeight   float32 = theme.LineReading
)
