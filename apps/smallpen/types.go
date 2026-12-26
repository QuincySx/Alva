package smallpen

import "time"

// PackageSummary describes one discovered *.smallpen design package.
type PackageSummary struct {
	ID              string `json:"id,omitempty"`
	Name            string `json:"name"`
	Title           string `json:"title"`
	RelPath         string `json:"rel_path"`
	Appearance      string `json:"appearance,omitempty"`
	Viewport        string `json:"viewport,omitempty"`
	PageCount       int    `json:"page_count"`
	ComponentCount  int    `json:"component_count"`
	TokenCount      int    `json:"token_count"`
	OpenReviewCount int    `json:"open_review_count"`
}

// PackageDetail is the full parsed representation of one *.smallpen package.
type PackageDetail struct {
	Summary    PackageSummary  `json:"summary"`
	Tokens     TokenSet        `json:"tokens"`
	Components []ComponentInfo `json:"components"`
	Pages      []PageInfo      `json:"pages"`
	Reviews    []ReviewNote    `json:"reviews"`
}

// TokenSet holds light, dark, and viewport-specific CSS custom properties from tokens.css.
type TokenSet struct {
	Light             []Token            `json:"light"`
	Dark              []Token            `json:"dark"`
	ViewportOverrides map[string][]Token `json:"viewport_overrides,omitempty"`
}

// Token is one CSS custom property extracted from tokens.css.
type Token struct {
	Name     string `json:"name"`
	Value    string `json:"value"`
	Category string `json:"category"`
	IsColor  bool   `json:"is_color,omitempty"`
}

// PropSpec describes a declared prop axis on an <sp-component>.
type PropSpec struct {
	Name   string   `json:"name"`
	Values []string `json:"values,omitempty"`
}

// ComponentInfo describes one parsed components/*.html definition.
type ComponentInfo struct {
	Name     string     `json:"name"`
	RelPath  string     `json:"rel_path"`
	Props    []PropSpec `json:"props,omitempty"`
	Variants []string   `json:"variants,omitempty"`
	Uses     []string   `json:"uses,omitempty"`
	Nodes    []NodeInfo `json:"nodes,omitempty"`
}

// PageInfo describes one parsed pages/**/*.html screen.
type PageInfo struct {
	Name     string     `json:"name"`
	Group    string     `json:"group,omitempty"`
	Title    string     `json:"title,omitempty"`
	RelPath  string     `json:"rel_path"`
	Canvas   string     `json:"canvas,omitempty"`
	Flow     string     `json:"flow,omitempty"`
	Viewport string     `json:"viewport,omitempty"`
	Uses     []string   `json:"uses,omitempty"`
	Links    []LinkInfo `json:"links,omitempty"`
	Nodes    []NodeInfo `json:"nodes,omitempty"`
}

// NodeInfo is a lightweight structural node inside a page or component.
type NodeInfo struct {
	Tag       string `json:"tag"`
	Name      string `json:"name,omitempty"`
	Component string `json:"component,omitempty"`
	Props     string `json:"props,omitempty"`
	Text      string `json:"text,omitempty"`
	Click     string `json:"click,omitempty"`
	Depth     int    `json:"depth"`
}

// LinkInfo captures a data-click navigation or overlay link inside a page.
type LinkInfo struct {
	From    string `json:"from,omitempty"`
	Target  string `json:"target"`
	Overlay bool   `json:"overlay,omitempty"`
}

// ItemDetail is returned by ReadItem for a specific page or component.
type ItemDetail struct {
	Kind      string         `json:"kind"`
	Name      string         `json:"name"`
	RelPath   string         `json:"rel_path"`
	Page      *PageInfo      `json:"page,omitempty"`
	Component *ComponentInfo `json:"component,omitempty"`
	Source    string         `json:"source,omitempty"`
	Truncated bool           `json:"truncated,omitempty"`
}

// ReviewNote is one companion review annotation persisted in <pkg>/.alva-reviews.json.
type ReviewNote struct {
	ID         string     `json:"id"`
	TargetKind string     `json:"target_kind"`
	Target     string     `json:"target"`
	Author     string     `json:"author,omitempty"`
	Body       string     `json:"body"`
	Resolved   bool       `json:"resolved"`
	CreatedAt  time.Time  `json:"created_at"`
	ResolvedAt *time.Time `json:"resolved_at,omitempty"`
}
