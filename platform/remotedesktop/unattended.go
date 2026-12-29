package remotedesktop

import (
	"errors"
	"fmt"
	"sync"

	"github.com/QuincySx/Alva/platform/system/caffeinate"
)

// VirtualDisplaySpec configures an isolated software display (480..4096px)
// where background AI or remote desktop windows can continue compositing even
// while the user's physical display is covered by a privacy veil or off.
type VirtualDisplaySpec struct {
	Enabled bool   `json:"enabled"`
	Name    string `json:"name"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	HiDPI   bool   `json:"hidpi"`
}

// Validate normalizes and bounds VirtualDisplaySpec to safe Apple Silicon limits.
func (v *VirtualDisplaySpec) Validate() error {
	if !v.Enabled {
		return nil
	}
	if v.Name == "" {
		v.Name = "Alva AI Display"
	}
	if v.Width == 0 {
		v.Width = 1440
	}
	if v.Height == 0 {
		v.Height = 900
	}
	if v.Width < 480 || v.Width > 4096 || v.Height < 480 || v.Height > 4096 {
		return fmt.Errorf("virtual display dimensions %dx%d out of [480..4096] bounds", v.Width, v.Height)
	}
	return nil
}

// HostPowerState captures real-time macOS power/clamshell/lock conditions so
// Alva reports honest GUI availability instead of failing silently with black frames.
type HostPowerState struct {
	OnACPower         bool   `json:"onAcPower"`
	ClamshellClosed   bool   `json:"clamshellClosed"`
	ScreenLocked      bool   `json:"screenLocked"`
	DisplayAsleep     bool   `json:"displayAsleep"`
	CanCaptureGUI     bool   `json:"canCaptureGui"`
	RecommendedAction string `json:"recommendedAction,omitempty"`
}

// UnattendedPolicy configures away/lid-closed/privacy-veil behavior.
type UnattendedPolicy struct {
	KeepAwakeOnAC       bool               `json:"keepAwakeOnAc"`
	KeepAwakeOnBattery  bool               `json:"keepAwakeOnBattery"`
	PrivacyVeilEnabled  bool               `json:"privacyVeilEnabled"`
	VirtualDisplay      VirtualDisplaySpec `json:"virtualDisplay"`
}

// UnattendedStatus summarizes active privacy veil, virtual display, and power assertions.
type UnattendedStatus struct {
	VeilActive           bool           `json:"veilActive"`
	VirtualDisplayActive bool           `json:"virtualDisplayActive"`
	VirtualDisplayID     uint32         `json:"virtualDisplayId,omitempty"`
	PowerAssertionActive bool           `json:"powerAssertionActive"`
	HostState            HostPowerState `json:"hostState"`
}

// UnattendedController coordinates anti-sleep assertions, away privacy veil
// (instant lock-on-physical-input), and virtual display lifecycle.
type UnattendedController struct {
	mu                   sync.Mutex
	policy               UnattendedPolicy
	caff                 *caffeinate.Controller
	veilActive           bool
	virtualDisplayActive bool
	virtualDisplayID     uint32

	probeFn          func() HostPowerState
	lockScreenFn     func() error
	spawnVirtualFn   func(VirtualDisplaySpec) (uint32, func(), error)
	stopVirtualFn    func()
	onVeilShowFn     func() error
	onVeilHideFn     func()
}

func NewUnattendedController(caff *caffeinate.Controller) *UnattendedController {
	if caff == nil {
		caff = caffeinate.NewController()
	}
	return &UnattendedController{
		caff:           caff,
		probeFn:        platformProbeHostPowerState,
		lockScreenFn:   platformLockScreenImmediate,
		spawnVirtualFn: platformSpawnVirtualDisplay,
		onVeilShowFn:   func() error { return nil },
		onVeilHideFn:   func() {},
	}
}

// ApplyPolicy updates and validates unattended settings.
func (u *UnattendedController) ApplyPolicy(p UnattendedPolicy) error {
	if err := p.VirtualDisplay.Validate(); err != nil {
		return err
	}
	u.mu.Lock()
	u.policy = p
	u.mu.Unlock()
	return nil
}

// EnterPrivacyVeil activates the away privacy veil instead of triggering true
// macOS LoginWindow lock, holding ModeDisplayAwake so GUI/VirtualDisplay capture
// stays alive while preventing shoulder surfing.
func (u *UnattendedController) EnterPrivacyVeil() (UnattendedStatus, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.policy.PrivacyVeilEnabled {
		return u.statusLocked(), errors.New("privacy veil is disabled in policy")
	}
	if err := u.caff.Acquire("privacy-veil", caffeinate.ModeDisplayAwake); err != nil {
		return u.statusLocked(), err
	}
	if u.onVeilShowFn != nil {
		if err := u.onVeilShowFn(); err != nil {
			u.caff.Release("privacy-veil")
			return u.statusLocked(), err
		}
	}
	u.veilActive = true
	return u.statusLocked(), nil
}

// OnPhysicalInputDuringVeil is triggered on any local keyboard/mouse activity
// while the privacy veil is up: it immediately removes the veil, releases the
// display-awake lease, and locks the macOS screen for physical security.
func (u *UnattendedController) OnPhysicalInputDuringVeil() error {
	u.mu.Lock()
	if !u.veilActive {
		u.mu.Unlock()
		return nil
	}
	u.veilActive = false
	hideFn := u.onVeilHideFn
	lockFn := u.lockScreenFn
	u.mu.Unlock()

	if hideFn != nil {
		hideFn()
	}
	u.caff.Release("privacy-veil")
	if lockFn != nil {
		return lockFn()
	}
	return nil
}

// EnableVirtualDisplay starts an isolated software display per VirtualDisplaySpec.
func (u *UnattendedController) EnableVirtualDisplay() (uint32, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.policy.VirtualDisplay.Enabled {
		return 0, errors.New("virtual display is disabled in policy")
	}
	if u.virtualDisplayActive {
		return u.virtualDisplayID, nil
	}
	id, stopFn, err := u.spawnVirtualFn(u.policy.VirtualDisplay)
	if err != nil {
		return 0, err
	}
	u.virtualDisplayID = id
	u.stopVirtualFn = stopFn
	u.virtualDisplayActive = true
	return id, nil
}

// DisableVirtualDisplay cleanly destroys any active virtual display.
func (u *UnattendedController) DisableVirtualDisplay() {
	u.mu.Lock()
	stopFn := u.stopVirtualFn
	u.stopVirtualFn = nil
	u.virtualDisplayActive = false
	u.virtualDisplayID = 0
	u.mu.Unlock()
	if stopFn != nil {
		stopFn()
	}
}

// Status returns a live unattended & macOS power/lock diagnostic snapshot.
func (u *UnattendedController) Status() UnattendedStatus {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.statusLocked()
}

func (u *UnattendedController) statusLocked() UnattendedStatus {
	active, _ := u.caff.Active()
	var host HostPowerState
	if u.probeFn != nil {
		host = u.probeFn()
	}
	return UnattendedStatus{
		VeilActive:           u.veilActive,
		VirtualDisplayActive: u.virtualDisplayActive,
		VirtualDisplayID:     u.virtualDisplayID,
		PowerAssertionActive: active,
		HostState:            host,
	}
}

// Close tears down virtual display, privacy veil, and power assertions cleanly.
func (u *UnattendedController) Close() {
	u.DisableVirtualDisplay()
	u.mu.Lock()
	wasVeil := u.veilActive
	u.veilActive = false
	hideFn := u.onVeilHideFn
	u.mu.Unlock()
	if wasVeil && hideFn != nil {
		hideFn()
	}
	u.caff.Release("privacy-veil")
}

// EvaluateHostPowerAdvice computes honest GUI capture capability and actionable
// operator guidance from raw macOS power/lock signals.
func EvaluateHostPowerAdvice(onAC, clamshellClosed, screenLocked, displayAsleep bool) HostPowerState {
	st := HostPowerState{
		OnACPower:       onAC,
		ClamshellClosed: clamshellClosed,
		ScreenLocked:    screenLocked,
		DisplayAsleep:   displayAsleep,
		CanCaptureGUI:   true,
	}
	switch {
	case screenLocked:
		st.CanCaptureGUI = false
		st.RecommendedAction = "macOS 已进入系统锁屏，图形会话被系统挂起（CLI/TUI/Relay 仍可用）；离开期间如需继续远程桌面或 Computer Use，请启用「离开隐私屏代替锁屏」。"
	case clamshellClosed && !onAC:
		st.CanCaptureGUI = false
		st.RecommendedAction = "笔记本合盖且未接电源，系统随时可能强制休眠；请接通电源并启用防休眠与独立虚拟屏。"
	case displayAsleep:
		st.CanCaptureGUI = false
		st.RecommendedAction = "物理屏已息屏停止合成；请启用独立虚拟屏或离开隐私屏保持图形帧活跃。"
	}
	return st
}
