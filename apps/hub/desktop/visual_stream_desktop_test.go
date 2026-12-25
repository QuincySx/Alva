//go:build desktop

package hubdesktop

import (
	"strings"
	"testing"
	"time"
)

const visualStart = "页面如下：\n\n```alva-visual\n"

func TestVisualStreamCoalescesAndCommits(t *testing.T) {
	p, v, f := htmlPage(t, visualStart+"<h1>第一段</h1>", true, 1060, 810)
	last := func() string {
		f.mu.Lock()
		defer f.mu.Unlock()
		if len(f.patches) == 0 {
			return ""
		}
		return f.patches[len(f.patches)-1]
	}
	v.Advance(3 * time.Second)
	v.Frame()
	settleHTML(t, v, "streaming shell", func() bool { return strings.Contains(last(), "第一段") && p.html.height == 180 })
	if p.html.visual != nil || p.html.offer != "" {
		t.Fatal("interactive before commit")
	}
	key := p.html.liveKey
	for i := 1; i < 30; i++ {
		p.html.stream.push("<h1>第一段</h1>" + strings.Repeat("x", i))
	}
	{
		i := 30
		replaceTranscript(t, p, chartHistory(p.selected, visualStart+"<h1>第一段</h1>"+strings.Repeat("x", i), true)...)
		p.applyDetail()
		v.Frame()
		v.Advance(2 * time.Second)
		v.Frame()
	}
	settleHTML(t, v, "latest bytes", func() bool { return strings.Contains(last(), strings.Repeat("x", 30)) })
	if len(f.log()) != 1 {
		t.Fatal("reopened for deltas", f.log())
	}
	replaceTranscript(t, p, chartHistory(p.selected, visualStart+htmlFixture+"\n```", false)...)
	p.applyDetail()
	v.Frame()
	v.Advance(4 * time.Second)
	v.Frame()
	settleHTML(t, v, "final document", func() bool { return p.html.state == htmlLive && p.html.stream == nil && p.html.visual != nil })
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.documents) != 2 || f.documents[0] != visualShell || !strings.Contains(f.documents[1], htmlFixture) || len(f.patches) >= 31 || f.maxAlive != 1 || p.html.liveKey != key {
		t.Fatal("lifecycle", f.events, len(f.patches), f.maxAlive, key, p.html.liveKey)
	}
}
func TestVisualStreamStopsOnFailure(t *testing.T) {
	p, v, f := htmlPage(t, visualStart+"<p>first", true, 1000, 780)
	v.Advance(3 * time.Second)
	v.Frame()
	settleHTML(t, v, "stream", func() bool { return p.html.state == htmlLive })
	replaceTranscript(t, p, chartHistory(p.selected, "生成已取消", false)...)
	p.applyDetail()
	v.Frame()
	v.Advance(2 * time.Second)
	v.Frame()
	settleHTML(t, v, "release", func() bool { return p.html.state == htmlIdle && p.html.alive.Load() == 0 })
	if len(f.log()) != 2 || len(p.html.snapshots) > 0 {
		t.Fatal(f.log())
	}
}
func TestVisualHeightCacheSurvivesEviction(t *testing.T) {
	h := newTranscriptHTML(nil)
	key := htmlBlockKey{session: "s", branch: "b", row: "r", block: 1}
	h.liveKey = key
	h.state = htmlLive
	h.epoch = 1
	h.resized(1, 417.1, true, time.Millisecond)
	h.resized(0, 25, false, 0)
	if h.startingHeight(key) != 418 {
		t.Fatal(h.heights)
	}
	other := key
	other.branch = "other"
	if h.startingHeight(other) != htmlPreviewInitialHeight {
		t.Fatal("branch bleed")
	}
	for i := 0; i < visualHeightLimit+40; i++ {
		other.block = i
		h.rememberHeight(other, 100)
		h.startingHeight(key)
	}
	if len(h.heights) != visualHeightLimit || h.startingHeight(key) != 418 {
		t.Fatal("cache bound")
	}
	other.block = 0
	if h.startingHeight(other) != htmlPreviewInitialHeight {
		t.Fatal("oldest retained")
	}
}
