//go:build desktop && !darwin

package hubdesktop

type notchMetrics struct {
	topY             float64
	notchCX          float64
	notchW           float64
	barH             float64
	hasPhysicalNotch bool
}

func notchSupportedPlatform() bool                             { return false }
func measureNotchScreen() (notchMetrics, bool)                 { return notchMetrics{}, false }
func prepareNotchNativeWindow(string) (uintptr, bool)          { return 0, false }
func setNotchNativeFrame(uintptr, notchMetrics, float64, float64) {}
func setNotchNativeClickThrough(uintptr, bool)                 {}
func orderNotchFront(uintptr)                                  {}
