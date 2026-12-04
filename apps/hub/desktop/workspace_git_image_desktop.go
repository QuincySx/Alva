// INPUT: Git review service, literal repository image revisions and the projectfiles raster comparator.
// OUTPUT: Interactive before/after images and a full-resolution pixel-change mask.
// POS: [L7 Hub UI] Shares a cancellable image comparison across Git, pinned diff and project-file readers.
//go:build desktop

package hubdesktop

import (
	"context"
	"crypto/sha256"
	"fmt"
	"image"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/projectfiles"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

type workspaceGitImages struct {
	hashes                [2][32]byte
	before, after, mask   *ui.Bitmap
	beforeSize, afterSize image.Point
	changed               int
	highlight             bool
}

func readWorkspaceGitComparison(ctx context.Context, svc *product.GitReviewService, session string, request hub.GitDiffRequest, cached *workspaceGitImages) (hub.GitFileDiff, *workspaceGitImages, error) {
	diff, err := svc.Diff(ctx, session, request)
	if err != nil || diff.Images == nil {
		return diff, nil, err
	}
	pair := diff.Images
	diff.Images = nil
	hashes := [2][32]byte{sha256.Sum256(pair.Before), sha256.Sum256(pair.After)}
	if cached != nil && cached.hashes == hashes {
		return diff, cached, nil
	}
	result, err := projectfiles.CompareRasters(ctx, pair.Before, pair.After)
	if err != nil {
		return diff, nil, fmt.Errorf("无法对比图片：%w", err)
	}
	view := &workspaceGitImages{hashes: hashes, beforeSize: result.BeforeSize, afterSize: result.AfterSize, changed: result.Changed, mask: ui.NewBitmap(result.Mask)}
	if result.Before != nil {
		view.before = ui.NewBitmap(result.Before)
	}
	if result.After != nil {
		view.after = ui.NewBitmap(result.After)
	}
	return diff, view, nil
}

func (v *workspaceGitImages) build(c *ui.Context) {
	ui.Column(c.Key("git-images")).Label("图片差异").FillWidth().Grow(1).MinHeight(0).Padding(theme.Space2).Gap(theme.Space2).Children(func() {
		ui.Row(c.Key("compare-mode")).AlignItems(ui.Center).Gap(theme.Space2).FillWidth().Children(func() {
			label := "差异高亮"
			if v.highlight {
				label = "并排查看"
			}
			kit.Button(c, label, kit.ButtonProps{Kind: kit.Ghost, OnClick: func() { v.highlight = !v.highlight }})
			ui.Text(c, fmt.Sprintf("%d 个像素变化", v.changed)).TextColor(c.Theme().TextMuted)
		})
		if v.highlight {
			ui.Image(c.Key("mask"), v.mask).Label("变化区域").FillWidth().Grow(1).MinHeight(0).Fit(ui.Contain)
			return
		}
		ui.Row(c.Key("images")).FillWidth().Grow(1).MinHeight(0).Gap(theme.Space2).Children(func() {
			for _, side := range []struct {
				label string
				bmp   *ui.Bitmap
				size  image.Point
			}{{"修改前", v.before, v.beforeSize}, {"修改后", v.after, v.afterSize}} {
				ui.Column(c.Key(side.label)).Width(0).Grow(1).MinWidth(0).FillHeight().Children(func() {
					text := side.label
					if side.bmp != nil {
						text += fmt.Sprintf(" · %d × %d", side.size.X, side.size.Y)
					}
					ui.Text(c, text).TextColor(c.Theme().TextMuted)
					if side.bmp != nil {
						ui.Image(c.Key("raster"), side.bmp).Label(side.label + "图片").FillWidth().Grow(1).MinHeight(0).Fit(ui.Contain)
					} else {
						ui.Text(c, "无此文件")
					}
				})
			}
		})
	})
}
