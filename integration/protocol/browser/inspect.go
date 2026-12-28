package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"unicode/utf8"

	"github.com/chromedp/chromedp"
)

// PickedElement describes a DOM element selected via live point inspection or
// the Chrome-DevTools-style interactive overlay picker.
type PickedElement struct {
	Tag      string      `json:"tag"`
	Selector string      `json:"selector"`
	Text     string      `json:"text,omitempty"`
	HTML     string      `json:"html,omitempty"`
	Href     string      `json:"href,omitempty"`
	Bounds   ElementRect `json:"bounds"`
}

// ElementRect is the viewport CSS-pixel bounding box of a picked element.
type ElementRect struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

const (
	maxPickedTextBytes = 2 << 10
	maxPickedHTMLBytes = 4 << 10
	pickerHostID       = "__alva_element_picker_host"
)

// selectorAndExtractJS builds a concise unique CSS selector and bounded
// metadata payload for one DOM element without mutating page state.
const selectorAndExtractJS = `
function __alvaExtract(el) {
  if (!el || el.nodeType !== 1) return null;
  function cssEsc(s) {
    if (window.CSS && typeof CSS.escape === "function") return CSS.escape(s);
    return String(s).replace(/[^a-zA-Z0-9_-]/g, ch => "\\" + ch);
  }
  function uniqueSelector(node) {
    if (node.id && /^[a-zA-Z][\w-]*$/.test(node.id)) {
      const byId = "#" + cssEsc(node.id);
      if (document.querySelectorAll(byId).length === 1) return byId;
    }
    const parts = [];
    let cur = node;
    for (let depth = 0; cur && cur.nodeType === 1 && depth < 8; depth++) {
      let tag = cur.tagName.toLowerCase();
      if (cur.id && /^[a-zA-Z][\w-]*$/.test(cur.id)) {
        const cand = "#" + cssEsc(cur.id);
        if (document.querySelectorAll(cand).length === 1) {
          parts.unshift(cand);
          break;
        }
      }
      if (cur.parentElement) {
        const siblings = Array.from(cur.parentElement.children).filter(c => c.tagName === cur.tagName);
        if (siblings.length > 1) {
          tag += ":nth-of-type(" + (siblings.indexOf(cur) + 1) + ")";
        }
      }
      parts.unshift(tag);
      const joined = parts.join(" > ");
      if (document.querySelectorAll(joined).length === 1) return joined;
      if (tag === "body" || tag === "html") break;
      cur = cur.parentElement;
    }
    return parts.join(" > ");
  }
  function clipUTF8(str, maxBytes) {
    const enc = new TextEncoder();
    const s = String(str || "");
    if (enc.encode(s).length <= maxBytes) return s;
    let lo = 0, hi = s.length;
    while (lo < hi) {
      const mid = (lo + hi + 1) >> 1;
      if (enc.encode(s.slice(0, mid)).length <= maxBytes) lo = mid;
      else hi = mid - 1;
    }
    return s.slice(0, lo);
  }
  const r = el.getBoundingClientRect();
  return {
    tag: el.tagName.toLowerCase(),
    selector: uniqueSelector(el),
    text: clipUTF8((el.innerText || el.textContent || "").trim(), 2048),
    html: clipUTF8(el.outerHTML || "", 4096),
    href: el.tagName.toLowerCase() === "a" ? String(el.getAttribute("href") || "") : "",
    bounds: { x: r.left, y: r.top, width: r.width, height: r.height }
  };
}`

func validatePickedElement(el *PickedElement) error {
	if el == nil {
		return nil
	}
	if el.Tag == "" || el.Selector == "" || len(el.Selector) > 2048 || !utf8.ValidString(el.Selector) {
		return errors.New("invalid picked element metadata")
	}
	if len(el.Text) > maxPickedTextBytes || len(el.HTML) > maxPickedHTMLBytes || !utf8.ValidString(el.Text) || !utf8.ValidString(el.HTML) {
		return errors.New("picked element payload exceeds UTF-8 bounds")
	}
	return nil
}

// InspectAt returns the DOM element located at viewport CSS coordinates (x, y)
// along with its shortest unique CSS selector, bounds, and bounded content.
func (c *Client) InspectAt(ctx context.Context, x, y float64) (PickedElement, error) {
	if math.IsNaN(x) || math.IsInf(x, 0) || math.IsNaN(y) || math.IsInf(y, 0) || x < 0 || y < 0 {
		return PickedElement{}, errors.New("invalid viewport coordinates")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	target, err := c.active()
	if err != nil {
		return PickedElement{}, err
	}
	op, finish := operation(ctx, target)
	defer finish()
	expr := fmt.Sprintf(`(()=>{%s;const host=document.getElementById(%q);const prev=host?host.style.pointerEvents:"";if(host)host.style.pointerEvents="none";const el=document.elementFromPoint(%g,%g);if(host)host.style.pointerEvents=prev;return el?JSON.stringify(__alvaExtract(el)):""})()`, selectorAndExtractJS, pickerHostID, x, y)
	raw, err := chromedp.Run(op, chromedp.Evaluate[string](expr))
	if err != nil {
		return PickedElement{}, err
	}
	if raw == "" {
		return PickedElement{}, errors.New("no DOM element at coordinates")
	}
	var out PickedElement
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return PickedElement{}, err
	}
	if err := validatePickedElement(&out); err != nil {
		return PickedElement{}, err
	}
	return out, nil
}

// EnableElementPickerOverlay attaches or removes an isolated Shadow-DOM
// Chrome-DevTools-style element picker overlay on the active page.
// While active, hovering outlines elements in blue with a tag/selector chip,
// clicking captures the element (blocking default link navigation), and
// Escape cleanly exits the overlay.
func (c *Client) EnableElementPickerOverlay(ctx context.Context, enabled bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	target, err := c.active()
	if err != nil {
		return err
	}
	op, finish := operation(ctx, target)
	defer finish()
	if !enabled {
		expr := fmt.Sprintf(`(()=>{if(window.__alvaPickerCleanup){window.__alvaPickerCleanup();delete window.__alvaPickerCleanup;}const h=document.getElementById(%q);if(h)h.remove();delete window.__alvaLastPickedElement;return true})()`, pickerHostID)
		_, err = chromedp.Run(op, chromedp.Evaluate[bool](expr))
		return err
	}
	expr := fmt.Sprintf(`(()=>{
if(window.__alvaPickerCleanup){window.__alvaPickerCleanup();}
%s
const host=document.createElement("div");
host.id=%q;
host.style.cssText="position:fixed;inset:0;z-index:2147483647;pointer-events:none;";
const shadow=host.attachShadow({mode:"closed"});
const box=document.createElement("div");
box.style.cssText="position:fixed;border:1.5px solid #2563EB;background:rgba(37,99,235,0.10);border-radius:3px;pointer-events:none;display:none;box-sizing:border-box;";
const label=document.createElement("div");
label.style.cssText="position:fixed;background:#2563EB;color:#fff;font:600 11px/1.3 ui-monospace,SFMono-Regular,Menlo,monospace;padding:2px 6px;border-radius:3px;pointer-events:none;display:none;white-space:nowrap;max-width:360px;overflow:hidden;text-overflow:ellipsis;";
shadow.appendChild(box);
shadow.appendChild(label);
document.documentElement.appendChild(host);
let hovered=null;
function updateOverlay(el){
  if(!el||el===host||el===document.documentElement){box.style.display="none";label.style.display="none";hovered=null;return;}
  hovered=el;
  const r=el.getBoundingClientRect();
  box.style.display="block";
  box.style.left=r.left+"px";box.style.top=r.top+"px";box.style.width=r.width+"px";box.style.height=r.height+"px";
  const info=__alvaExtract(el);
  label.textContent=info.tag+(info.selector&&info.selector!==info.tag?" "+info.selector:"")+" · "+Math.round(r.width)+"×"+Math.round(r.height);
  label.style.display="block";
  label.style.left=Math.max(4,Math.min(window.innerWidth-200,r.left))+"px";
  label.style.top=(r.top>=22?r.top-20:r.bottom+4)+"px";
}
function onMove(e){
  const el=document.elementFromPoint(e.clientX,e.clientY);
  updateOverlay(el);
}
function onClick(e){
  e.preventDefault();e.stopPropagation();e.stopImmediatePropagation();
  const el=document.elementFromPoint(e.clientX,e.clientY)||hovered;
  if(el&&el!==host){window.__alvaLastPickedElement=JSON.stringify(__alvaExtract(el));}
  cleanup();
}
function onKey(e){
  if(e.key==="Escape"){e.preventDefault();e.stopPropagation();cleanup();}
}
function cleanup(){
  window.removeEventListener("mousemove",onMove,true);
  window.removeEventListener("click",onClick,true);
  window.removeEventListener("keydown",onKey,true);
  host.remove();
  delete window.__alvaPickerCleanup;
}
window.addEventListener("mousemove",onMove,true);
window.addEventListener("click",onClick,true);
window.addEventListener("keydown",onKey,true);
window.__alvaPickerCleanup=cleanup;
return true})()`, selectorAndExtractJS, pickerHostID)
	_, err = chromedp.Run(op, chromedp.Evaluate[bool](expr))
	return err
}

// ConsumePickedElement reads and clears the last element clicked via the
// interactive picker overlay. Returns nil if the user has not picked one yet.
func (c *Client) ConsumePickedElement(ctx context.Context) (*PickedElement, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	target, err := c.active()
	if err != nil {
		return nil, err
	}
	op, finish := operation(ctx, target)
	defer finish()
	raw, err := chromedp.Run(op, chromedp.Evaluate[string](`(()=>{const v=window.__alvaLastPickedElement||"";if(v)delete window.__alvaLastPickedElement;return v})()`))
	if err != nil {
		return nil, err
	}
	if raw == "" {
		return nil, nil
	}
	var out PickedElement
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	if err := validatePickedElement(&out); err != nil {
		return nil, err
	}
	return &out, nil
}
