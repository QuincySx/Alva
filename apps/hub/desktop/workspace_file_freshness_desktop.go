//go:build desktop

package hubdesktop

import (
	"context"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
)

const workspaceFileRefreshInterval = 2 * time.Second

type workspaceFileFreshness struct {
	next       time.Time
	cancel     context.CancelFunc
	recovering bool
	fileWatch  workspacePreviewWatch
}

type workspacePreviewWatch struct {
	session, branch, relative string
	stop                      context.CancelFunc
	events                    chan struct{}
	retry                     time.Time
}

func (w *workspacePreviewWatch) close() {
	if w.stop != nil {
		w.stop()
	}
	*w = workspacePreviewWatch{}
}

// At most one descriptor per active preview. Use a one-slot mailbox so a
// writer cannot flood the UI. A replaced inode needs a fresh subscription.
func (p *NativePage) previewChanged(w *workspacePreviewWatch, tab *hub.WorkspaceTab, now time.Time) bool {
	relative, session, branch := workspacePreviewPath(tab), p.selected, tab.BranchID
	if w.relative != relative || w.session != session || w.branch != branch {
		w.close()
		w.relative, w.session, w.branch = relative, session, branch
	}
	if w.events == nil && !now.Before(w.retry) {
		ctx, cancel := context.WithCancel(p.ctx)
		events := make(chan struct{}, 1)
		w.events, w.stop = events, cancel
		go func() {
			defer close(events)
			defer cancel()
			_ = p.api().WatchWorkspaceFile(ctx, session, branch, relative, func() {
				select {
				case events <- struct{}{}:
				default:
				}
			})
		}()
	}
	select {
	case _, ok := <-w.events:
		if !ok {
			w.stop = nil
			w.events = nil
			w.retry = now.Add(workspaceFileRefreshInterval)
		}
		return true
	default:
		return false
	}
}

func (r *workspaceFileFreshness) stop() {
	r.fileWatch.close()
	if r.cancel != nil {
		r.cancel()
	}
	// A canceled check still occupies its slot until the actual read returns.
	r.next, r.recovering = time.Time{}, false
}

func (p *NativePage) workspaceVisibleFilePreview() *hub.WorkspaceTab {
	if !p.workspaceResourcesVisible() || p.isWorkspaceSettings() || p.workspaceFileDiffOpen() ||
		p.selected == "" || p.detail.Session.ID != p.selected || p.detail.Session.Workspace == "" {
		return nil
	}
	tab := p.workspaceActiveFilePreview()
	if tab == nil || tab.BranchID != p.detail.Session.ActiveBranchID {
		return nil
	}
	return tab
}

func (p *NativePage) pollWorkspaceFile(now time.Time) {
	p.pollWorkspaceDirectories(now)
	p.syncWorkspaceFileMedia()
	tab := p.workspaceVisibleFilePreview()
	r := &p.resources
	refresh, body := &r.fileRefresh, r.page.Body
	if tab == nil {
		refresh.fileWatch.close()
		return
	}
	if refresh.cancel != nil || r.loading ||
		body.Binary && (r.raw || !workspaceFileIsImage(body) && workspaceFileMediaFormat(body) == workspaceFileMediaNone) ||
		!refresh.recovering && (r.problem != "" || body.Title == "" && tab.Kind != "git-file") {
		return
	}
	// The first read pins and validates the preview before subscribing.
	event := !refresh.next.IsZero() && !refresh.recovering && p.previewChanged(&refresh.fileWatch, tab, now)
	if !event && now.Before(refresh.next) {
		return
	}
	ctx, cancel := context.WithCancel(p.ctx)
	refresh.cancel, refresh.next = cancel, now.Add(workspaceFileRefreshInterval)
	epoch, session, workspace := r.epoch, p.selected, p.detail.Session.Workspace
	location, relative, recovering := *tab, workspacePreviewPath(tab), refresh.recovering
	problem := r.problem
	if location.File == nil {
		location.File = r.filePages[tab.ID].source
	}
	go func() {
		defer cancel()
		pinned, err := p.pinWorkspaceFilePreview(ctx, session, location)
		unchanged := !event && err == nil && location.File != nil && *pinned.File == *location.File && !recovering
		var next workspaceFileRead
		var picture workspaceFileImage
		if err == nil && !unchanged {
			next.page, err = p.readWorkspaceFileThrough(ctx, session, pinned, body.NextOffset)
		}
		if err == nil && !unchanged && workspaceFileIsImage(next.page.Body) {
			picture, next.imageProblem, err = p.readWorkspaceFilePicture(ctx, session, pinned, workspaceFileImage{})
		}
		p.dispatch(func() {
			refresh.cancel = nil
			if r.epoch != epoch {
				return
			}
			current := p.workspaceVisibleFilePreview()
			if current == nil || current.ID != location.ID || current.BranchID != location.BranchID || workspacePreviewPath(current) != relative ||
				p.selected != session || r.session != session || p.detail.Session.Workspace != workspace || r.problem != problem || unchanged {
				return
			}
			if err != nil {
				p.workspaceFileReadProblem(err, true)
				return
			}
			s := p.workspaceResourceSession()
			version := s.changed
			savePin := p.workspaceActiveResource().Kind == "file" && (current.File == nil || *current.File != *pinned.File)
			if next.page.Body.Binary {
				r.raw, r.fileMode = false, 0
			}
			p.acceptWorkspaceFileRead(current, &pinned, next, picture)
			p.observeWorkspaceResources()
			if savePin && s.changed == version {
				p.changedWorkspaceResources()
			}
		})
	}()
}

// Read from the start, retaining the extent of an expanded preview when the
// file still has that much text. Every chunk checks the same source before
// the complete replacement is published.
func (p *NativePage) readWorkspaceFileThrough(ctx context.Context, session string, pinned hub.WorkspaceTab, through int64) (product.WorkspaceResourcePage, error) {
	pinned.Offset = 0
	page, err := p.readWorkspaceFilePreview(ctx, session, pinned, false)
	if err != nil || page.Body.Binary || !page.Body.HasMore || page.Body.NextOffset >= through {
		return page, err
	}
	media := page.Body.MediaType
	data := make([]byte, 0, through)
	for {
		data = append(data, page.Body.Data...)
		if !page.Body.HasMore || page.Body.Limited || page.Body.NextOffset >= through {
			page.Body.Data, page.Body.Offset = data, 0
			page.Body.Binary, page.Body.MediaType = false, media
			return page, nil
		}
		pinned.Offset = page.Body.NextOffset
		page, err = p.readWorkspaceFilePreview(ctx, session, pinned, false)
		if err != nil {
			return product.WorkspaceResourcePage{}, err
		}
	}
}
