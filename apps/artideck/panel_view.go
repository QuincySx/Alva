package artideck

import "fmt"

// DeclarativePanelView matches the `alva.panel.v1` JSON schema rendered natively
// by Alva's pure-MyGo declarative right-panel renderer.
type DeclarativePanelView struct {
	Schema     string         `json:"schema"`
	PluginID   string         `json:"plugin_id"`
	Title      string         `json:"title"`
	Revision   string         `json:"revision,omitempty"`
	Items      []PanelItem    `json:"items,omitempty"`
	SelectedID string         `json:"selected_id,omitempty"`
	Sections   []PanelSection `json:"sections,omitempty"`
	Actions    []PanelAction  `json:"actions,omitempty"`
}

type PanelItem struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Badge    string `json:"badge,omitempty"`
	Subtitle string `json:"subtitle,omitempty"`
	Revision uint64 `json:"revision,omitempty"`
	Status   string `json:"status,omitempty"`
}

type PanelSection struct {
	ID      string        `json:"id"`
	Kind    string        `json:"kind"` // option_group | question | node_board | metric_grid | check_list | markdown
	Title   string        `json:"title"`
	Body    string        `json:"body,omitempty"`
	Options []PanelOption `json:"options,omitempty"`
	Bullets []string      `json:"bullets,omitempty"`
	Metrics []PanelMetric `json:"metrics,omitempty"`
	Checks  []PanelCheck  `json:"checks,omitempty"`
	Nodes   []PanelNode   `json:"nodes,omitempty"`
	Edges   []BoardEdge   `json:"edges,omitempty"`
}

type PanelOption struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Recommended bool   `json:"recommended,omitempty"`
	Accent      string `json:"accent,omitempty"`
}

type PanelMetric struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Tone  string `json:"tone,omitempty"`
}

type PanelCheck struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

type PanelNode struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Group string `json:"group,omitempty"`
	Tone  string `json:"tone,omitempty"`
	Note  string `json:"note,omitempty"`
}

type PanelAction struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Kind  string `json:"kind"` // stage_draft | submit_feedback | submit_and_send
}

// PanelView builds a bounded `alva.panel.v1` view snapshot of <root>/.alva-deck/.
func PanelView(root string) (DeclarativePanelView, error) {
	items, err := List(root)
	if err != nil {
		return DeclarativePanelView{}, err
	}
	digest, err := Digest(root)
	if err != nil {
		return DeclarativePanelView{}, err
	}
	view := DeclarativePanelView{
		Schema:   DeclarativePanelSchema,
		PluginID: "artideck",
		Title:    "协作工件",
		Revision: digest,
		Actions: []PanelAction{
			{ID: "stage_draft", Label: "写入草稿", Kind: "stage_draft"},
			{ID: "submit_feedback", Label: "提交反馈", Kind: "submit_feedback"},
			{ID: "submit_and_send", Label: "提交并发送", Kind: "submit_and_send"},
		},
	}
	for _, it := range items {
		status := "pending"
		if it.AppliedSeq > 0 && it.AppliedSeq >= it.LatestSeq {
			status = "applied"
		} else if it.AckedSeq > 0 && it.AckedSeq >= it.LatestSeq {
			status = "delivered"
		} else if it.Submitted {
			status = "submitted"
		}
		view.Items = append(view.Items, PanelItem{
			ID:       it.ID,
			Title:    it.Title,
			Badge:    KindLabel(it.Kind),
			Subtitle: it.Summary,
			Revision: it.Revision,
			Status:   status,
		})
	}
	if len(items) == 0 {
		return view, nil
	}
	first, err := Read(root, items[0].ID)
	if err != nil {
		return view, nil
	}
	view.SelectedID = first.ID
	view.Sections = artifactToPanelSections(first)
	return view, nil
}

func artifactToPanelSections(a Artifact) []PanelSection {
	var sections []PanelSection
	switch a.Kind {
	case KindArtboard:
		for _, g := range a.Groups {
			opts := make([]PanelOption, 0, len(g.Options))
			for _, o := range g.Options {
				opts = append(opts, PanelOption{
					ID:          o.ID,
					Label:       o.Label,
					Description: o.Subtitle,
					Recommended: o.Recommended,
					Accent:      o.Accent,
				})
			}
			sections = append(sections, PanelSection{
				ID:      g.ID,
				Kind:    "option_group",
				Title:   g.Title,
				Body:    g.Prompt,
				Options: opts,
			})
		}
	case KindDecision:
		for i, s := range a.Sections {
			sections = append(sections, PanelSection{
				ID:      fmt.Sprintf("sec-%d", i+1),
				Kind:    "markdown",
				Title:   s.Title,
				Body:    s.Body,
				Bullets: s.Bullets,
			})
		}
		for _, q := range a.Questions {
			opts := make([]PanelOption, 0, len(q.Options))
			for _, o := range q.Options {
				opts = append(opts, PanelOption{
					ID:          o.ID,
					Label:       o.Label,
					Description: o.Description,
					Recommended: o.ID == q.Recommended,
				})
			}
			sections = append(sections, PanelSection{
				ID:      q.ID,
				Kind:    "question",
				Title:   q.Prompt,
				Options: opts,
			})
		}
	case KindWhiteboard:
		nodes := make([]PanelNode, 0, len(a.Nodes))
		for _, n := range a.Nodes {
			nodes = append(nodes, PanelNode{
				ID:    n.ID,
				Label: n.Label,
				Group: n.Group,
				Tone:  n.Tone,
				Note:  n.Note,
			})
		}
		sections = append(sections, PanelSection{
			ID:    a.ID + "-board",
			Kind:  "node_board",
			Title: a.Title,
			Nodes: nodes,
			Edges: a.Edges,
		})
	case KindReport:
		if len(a.Metrics) > 0 {
			metrics := make([]PanelMetric, 0, len(a.Metrics))
			for _, m := range a.Metrics {
				metrics = append(metrics, PanelMetric{Label: m.Label, Value: m.Value, Tone: m.Tone})
			}
			sections = append(sections, PanelSection{
				ID:      a.ID + "-metrics",
				Kind:    "metric_grid",
				Title:   "指标概览",
				Metrics: metrics,
			})
		}
		if len(a.Checks) > 0 {
			checks := make([]PanelCheck, 0, len(a.Checks))
			for _, c := range a.Checks {
				checks = append(checks, PanelCheck{ID: c.ID, Name: c.Name, Status: c.Status, Detail: c.Detail})
			}
			sections = append(sections, PanelSection{
				ID:     a.ID + "-checks",
				Kind:   "check_list",
				Title:  "检查项",
				Checks: checks,
			})
		}
	}
	return sections
}
