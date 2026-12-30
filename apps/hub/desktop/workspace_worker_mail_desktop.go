//go:build desktop

package hubdesktop

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
)

// The two entry points (a private bot and a main session) share the same
// participant address. Never infer either identity from a displayed name.
type workerAddress struct{ lead, team, worker string }

type workerNote struct {
	body, problem string
	posting       bool
	posted        uint64
}

type workerThreadView struct {
	addr                         workerAddress
	session, name                string
	note                         *workerNote
	snapshot                     product.WorkerThread
	items                        []hub.TeamMessage
	scroll                       ui.ScrollState
	width, height                float32
	moreBefore, browsing, unseen bool
	next                         time.Time
	cancel                       context.CancelFunc
	generation                   uint64
	problem                      string
}

const workerThreadLimit = 48

func (p *NativePage) newWorkerThread(lead, team, worker, session, name string) *workerThreadView {
	if lead == "" || team == "" || worker == "" || session == "" {
		return nil
	}
	addr := workerAddress{lead, team, worker}
	note := p.workerNotes[addr]
	if note == nil {
		note = &workerNote{}
		if p.workerNotes == nil {
			p.workerNotes = make(map[workerAddress]*workerNote)
		}
		p.workerNotes[addr] = note
	}
	v := &workerThreadView{addr: addr, session: session, name: name, note: note}
	p.readWorkerThread(v, 0, 0)
	return v
}

func (v *workerThreadView) stop() {
	if v == nil {
		return
	}
	v.generation++
	if v.cancel != nil {
		v.cancel()
		v.cancel = nil
	}
}

func (v *workerThreadView) newest() uint64 {
	if len(v.items) == 0 {
		return 0
	}
	return v.items[len(v.items)-1].Sequence
}

func (p *NativePage) pollWorkerThread(v *workerThreadView) {
	if v == nil || v.cancel != nil {
		return
	}
	if v.note.posted > v.newest() && v.problem == "" {
		p.readWorkerThread(v, 0, 0)
		return
	}
	if !time.Now().Before(v.next) {
		p.readWorkerThread(v, v.newest(), 0)
	}
}

func (p *NativePage) readWorkerThread(v *workerThreadView, after, before uint64) {
	if v == nil {
		return
	}
	v.stop()
	epoch, addr, api := v.generation, v.addr, p.rawAPI()
	ctx, cancel := context.WithCancel(p.ctx)
	v.cancel = cancel
	go func() {
		defer cancel()
		snap, err := api.WorkerThread(ctx, addr.lead, addr.team, addr.worker, after, before)
		p.dispatch(func() {
			if v.generation != epoch {
				return
			}
			v.cancel = nil
			v.next = time.Now().Add(1500 * time.Millisecond)
			page := snap.Page
			if err == nil && (page.Team.ID != addr.team || page.Team.LeadSessionID != addr.lead || page.Member.ID != addr.worker || page.Member.SessionID != v.session) {
				err = hub.ErrNotFound
			}
			if err != nil {
				v.problem = "暂时无法读取成员消息"
				if errors.Is(err, hub.ErrNotFound) {
					v.snapshot = product.WorkerThread{}
					v.items = nil
					v.moreBefore, v.browsing, v.unseen = false, false, false
					v.problem = "该成员不属于当前会话"
				}
				return
			}
			v.problem = ""
			v.snapshot = snap
			v.name = page.Member.Name
			if snap.Pump.Active || page.Member.Status == hub.Running {
				v.next = time.Now().Add(300 * time.Millisecond)
			}
			v.merge(page, after, before)
			if v.note.posted <= v.newest() {
				v.note.posted = 0
			}
		})
	}()
}

func (v *workerThreadView) merge(page hub.TeamThreadPage, after, before uint64) {
	switch {
	case before != 0:
		v.browsing = true
		v.items = append(page.Messages, v.items...)
		v.moreBefore = page.MoreBefore
		if len(v.items) > workerThreadLimit {
			v.items = v.items[:workerThreadLimit:workerThreadLimit]
		}
		v.scroll.Y = 0
	case after == 0:
		v.items = page.Messages
		v.moreBefore, v.browsing, v.unseen = page.MoreBefore, false, false
		v.scroll.Y = math.MaxFloat32
	case len(page.Messages) == 0:
		return
	case v.browsing || v.scroll.MaxY-v.scroll.Y > 12:
		// Keep the visible range still while the user reads older messages.
		// Continue observing the pending count and task status above.
		v.unseen = true
	default:
		v.items = append(v.items, page.Messages...)
		if len(v.items) > workerThreadLimit {
			v.moreBefore = true
			v.items = v.items[len(v.items)-workerThreadLimit:]
		}
		v.scroll.Y = math.MaxFloat32
		if page.MoreAfter {
			v.next = time.Time{}
		}
	}
}

func (v *workerThreadView) writable() bool {
	return v != nil && v.problem == "" && v.snapshot.Page.Team.Status == "active" && v.snapshot.Page.Member.Lifecycle != hub.WorkerArchived && !v.note.posting
}

// Posting is an explicit, single side effect owned by the page. Closing
// the reader cannot cancel, duplicate or redirect an admitted note.
func (p *NativePage) postWorkerNote(v *workerThreadView) {
	if !v.writable() {
		return
	}
	addr, note, api := v.addr, v.note, p.rawAPI()
	body := strings.TrimSpace(note.body)
	if body == "" {
		return
	}
	if hub.ValidateTeamMessage("", body) != nil {
		note.problem = "留言不能超过 4096 字节"
		return
	}
	note.posting, note.problem = true, ""
	go func() {
		msg, err := api.PostWorkerNote(p.ctx, addr.lead, addr.team, addr.worker, body)
		p.dispatch(func() {
			note.posting = false
			if err != nil {
				note.problem = "未确认送达，请核对消息记录"
				if errors.Is(err, hub.ErrWorkerDormant) || errors.Is(err, hub.ErrNotFound) {
					note.problem = "成员已不可用"
				}
				return
			}
			note.posted = msg.Sequence
			if strings.TrimSpace(note.body) == body {
				note.body = ""
			}
			if v == p.splitChat.thread || v == p.companions.privatePanel.thread || v == p.botState().thread {
				p.pollWorkerThread(v)
			}
		})
	}()
}
