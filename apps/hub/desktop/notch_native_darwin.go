//go:build desktop && darwin

package hubdesktop

import (
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

type notchMetrics struct {
	topY             float64
	notchCX          float64
	notchW           float64
	barH             float64
	hasPhysicalNotch bool
}

type notchNSPoint struct{ X, Y float64 }
type notchNSSize struct{ W, H float64 }
type notchNSRect struct {
	Origin notchNSPoint
	Size   notchNSSize
}
type notchNSEdgeInsets struct{ Top, Left, Bottom, Right float64 }

const (
	notchSimulatedWidthRatio = 0.14
	notchSimulatedMinWidth   = 160.0
	notchSimulatedMaxWidth   = 240.0
	// NSMainMenuWindowLevel (24) + 3 puts the panel cleanly over the menu bar / notch.
	notchWindowLevel         = 27
	notchCollectionBehavior  = (1 << 0) | (1 << 4) | (1 << 6) | (1 << 8) // CanJoinAllSpaces | Stationary | IgnoresCycle | FullScreenAuxiliary
	notchNonActivatingStyle  = 1 << 7
)

var (
	notchAppKitOnce sync.Once
	notchPanelClass objc.Class
)

func ensureNotchAppKit() {
	notchAppKitOnce.Do(func() {
		_, _ = purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	})
}

func notchSimulatedWidth(screenW float64) float64 {
	w := screenW * notchSimulatedWidthRatio
	if w < notchSimulatedMinWidth {
		return notchSimulatedMinWidth
	}
	if w > notchSimulatedMaxWidth {
		return notchSimulatedMaxWidth
	}
	return w
}

func notchScreenHasPhysicalNotch(screen objc.ID) bool {
	if screen == 0 {
		return false
	}
	selLeft := objc.RegisterName("auxiliaryTopLeftArea")
	selRight := objc.RegisterName("auxiliaryTopRightArea")
	if !objc.Send[bool](screen, objc.RegisterName("respondsToSelector:"), selLeft) {
		return false
	}
	left := objc.Send[notchNSRect](screen, selLeft)
	right := objc.Send[notchNSRect](screen, selRight)
	return left.Size.W > 0 || right.Size.W > 0
}

func measureNotchFromScreen(screen objc.ID) notchMetrics {
	frame := objc.Send[notchNSRect](screen, objc.RegisterName("frame"))
	visible := objc.Send[notchNSRect](screen, objc.RegisterName("visibleFrame"))

	var auxLeft, auxRight float64
	selLeft := objc.RegisterName("auxiliaryTopLeftArea")
	selRight := objc.RegisterName("auxiliaryTopRightArea")
	if objc.Send[bool](screen, objc.RegisterName("respondsToSelector:"), selLeft) {
		auxLeft = objc.Send[notchNSRect](screen, selLeft).Size.W
		auxRight = objc.Send[notchNSRect](screen, selRight).Size.W
	}
	hasNotch := auxLeft > 0 || auxRight > 0

	var notchW, notchCX float64
	if hasNotch {
		leftEdge := frame.Origin.X + auxLeft
		rightEdge := frame.Origin.X + frame.Size.W - auxRight
		notchW = frame.Size.W - auxLeft - auxRight
		notchCX = (leftEdge + rightEdge) / 2.0
	} else {
		notchW = notchSimulatedWidth(frame.Size.W)
		notchCX = frame.Origin.X + frame.Size.W/2.0
	}

	var safeTop float64
	selSafe := objc.RegisterName("safeAreaInsets")
	if objc.Send[bool](screen, objc.RegisterName("respondsToSelector:"), selSafe) {
		safeTop = objc.Send[notchNSEdgeInsets](screen, selSafe).Top
	}
	menuH := frame.Origin.Y + frame.Size.H - (visible.Origin.Y + visible.Size.H)
	barH := safeTop
	if barH <= 0 {
		if menuH > 5 {
			barH = menuH
		} else {
			barH = 28.0
		}
	}

	return notchMetrics{
		topY:             frame.Origin.Y + frame.Size.H,
		notchCX:          notchCX,
		notchW:           notchW,
		barH:             barH,
		hasPhysicalNotch: hasNotch,
	}
}

// measureNotchScreen runs on the macOS main thread and returns metrics for the
// physical notched display when present, falling back to the main display.
func measureNotchScreen() (notchMetrics, bool) {
	ensureNotchAppKit()
	screenCls := objc.GetClass("NSScreen")
	if screenCls == 0 {
		return notchMetrics{}, false
	}
	screens := objc.ID(screenCls).Send(objc.RegisterName("screens"))
	if screens != 0 {
		count := objc.Send[uintptr](screens, objc.RegisterName("count"))
		selAt := objc.RegisterName("objectAtIndex:")
		for i := uintptr(0); i < count; i++ {
			s := screens.Send(selAt, i)
			if notchScreenHasPhysicalNotch(s) {
				return measureNotchFromScreen(s), true
			}
		}
	}
	main := objc.ID(screenCls).Send(objc.RegisterName("mainScreen"))
	if main == 0 {
		return notchMetrics{}, false
	}
	return measureNotchFromScreen(main), true
}

func notchSupportedPlatform() bool { return true }

// prepareNotchNativeWindow locates our MyGo panel NSWindow by its unique title,
// installs an unconstrained constrainFrameRect:toScreen: subclass so AppKit lets
// it sit above the menu bar over the physical notch, and raises its level.
// Must run on the macOS main thread.
func prepareNotchNativeWindow(title string) (uintptr, bool) {
	ensureNotchAppKit()
	nsAppCls := objc.GetClass("NSApplication")
	if nsAppCls == 0 {
		return 0, false
	}
	nsApp := objc.ID(nsAppCls).Send(objc.RegisterName("sharedApplication"))
	if nsApp == 0 {
		return 0, false
	}
	windows := nsApp.Send(objc.RegisterName("windows"))
	if windows == 0 {
		return 0, false
	}
	count := objc.Send[uintptr](windows, objc.RegisterName("count"))
	selAt := objc.RegisterName("objectAtIndex:")
	selTitle := objc.RegisterName("title")
	selUTF8 := objc.RegisterName("UTF8String")

	var target objc.ID
	for i := uintptr(0); i < count; i++ {
		w := windows.Send(selAt, i)
		if w == 0 {
			continue
		}
		nsTitle := w.Send(selTitle)
		if nsTitle == 0 {
			continue
		}
		got := objc.Send[string](nsTitle, selUTF8)
		if got == title {
			target = w
			break
		}
	}
	if target == 0 {
		return 0, false
	}

	// Subclass the panel once to override constrainFrameRect:toScreen: so macOS
	// does not push the window down below the menu bar.
	if notchPanelClass == 0 {
		superCls := objc.Class(target.Send(objc.RegisterName("class")))
		if superCls != 0 {
			if existing := objc.GetClass("AlvaNotchPanelV1"); existing != 0 {
				notchPanelClass = existing
			} else if cls, err := objc.RegisterClass(
				"AlvaNotchPanelV1",
				superCls,
				nil,
				nil,
				[]objc.MethodDef{{
					Cmd: objc.RegisterName("constrainFrameRect:toScreen:"),
					Fn: func(_ objc.ID, _ objc.SEL, frame notchNSRect, _ objc.ID) notchNSRect {
						return frame
					},
				}},
			); err == nil {
				notchPanelClass = cls
			}
		}
	}
	if notchPanelClass != 0 {
		// object_setClass is available in libobjc.
		if libobjc, err := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_NOW); err == nil {
			var setClass func(objc.ID, objc.Class) objc.Class
			purego.RegisterLibFunc(&setClass, libobjc, "object_setClass")
			setClass(target, notchPanelClass)
		}
	}

	target.Send(objc.RegisterName("setHasShadow:"), false)
	target.Send(objc.RegisterName("setHidesOnDeactivate:"), false)
	target.Send(objc.RegisterName("setStyleMask:"), uintptr(notchNonActivatingStyle))
	target.Send(objc.RegisterName("setLevel:"), uintptr(notchWindowLevel))
	target.Send(objc.RegisterName("setCollectionBehavior:"), uintptr(notchCollectionBehavior))
	target.Send(objc.RegisterName("setIgnoresMouseEvents:"), true)
	return uintptr(target), true
}

func setNotchNativeFrame(handle uintptr, m notchMetrics, width, height float64) {
	if handle == 0 {
		return
	}
	if width < 1 {
		width = 1
	}
	if height < 1 {
		height = 1
	}
	frame := notchNSRect{
		Origin: notchNSPoint{
			X: m.notchCX - width/2.0,
			Y: m.topY - height,
		},
		Size: notchNSSize{
			W: width,
			H: height + notchTopBleed,
		},
	}
	objc.ID(handle).Send(objc.RegisterName("setFrame:display:"), frame, false)
}

func setNotchNativeClickThrough(handle uintptr, ignore bool) {
	if handle == 0 {
		return
	}
	objc.ID(handle).Send(objc.RegisterName("setIgnoresMouseEvents:"), ignore)
}

func orderNotchFront(handle uintptr) {
	if handle == 0 {
		return
	}
	objc.ID(handle).Send(objc.RegisterName("orderFrontRegardless"))
}
