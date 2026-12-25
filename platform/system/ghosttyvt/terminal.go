//go:build !novt

package ghosttyvt

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"sync"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

const Enabled = true

//go:embed ghostty-vt.wasm
var wasm []byte

var verifyModule = sync.OnceValue(func() error {
	if fmt.Sprintf("%x", sha256.Sum256(wasm)) != "88a0576be140e0e2202b8308973f72dc4a218a0802f3223593fadcb816a2101b" {
		return errors.New("libghostty-vt 1.1.0 校验失败")
	}
	return nil
})

// A single compiled program, but a private linear memory and no host
// imports, filesystem, network or write-back callbacks for each view.
var load = sync.OnceValues(func() (*library, error) {
	if err := verifyModule(); err != nil {
		return nil, err
	}
	ctx := context.Background()
	r := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfig().WithMemoryLimitPages(1024))
	code, err := r.CompileModule(ctx, wasm)
	if err != nil {
		r.Close(ctx)
		return nil, err
	}
	return &library{r, code}, nil
})

type library struct {
	runtime wazero.Runtime
	code    wazero.CompiledModule
}

// Terminal is owned by one observer. Close discards the entire Wasm heap,
// including the terminal, its render state and all scratch allocations.
type Terminal struct {
	mod                             api.Module
	fns                             map[string]api.Function
	stack                           [6]uint64
	base, term, render, iter, cells uint32
	cols, rows                      int
	err                             error
}

const (
	// Scratch offsets, aligned for the wasm32 ABI. render.h's iterator and
	// cell handles must be passed by reference to their parent getters.
	iterSlot     = 8
	cellsSlot    = 12
	cellsView    = 16
	styleSlot    = 32
	cursorSlot   = 48
	colorsSlot   = 80
	clusterSlot  = 864
	clusterBytes = 880
	clusterCap   = 1024
	inputOffset  = 2048
	inputCap     = 64 << 10

	optKittyImageStorage = 16
	optModeDefault       = 34
	modeGraphemeCluster  = 2027
	unsupported          = -8
)

func validateSize(cols, rows int) error {
	if cols < 1 || rows < 1 || cols > 1024 || rows > 512 || cols*rows > 196608 {
		return errors.New("终端网格尺寸超出范围")
	}
	return nil
}

func New(cols, rows int) (*Terminal, error) {
	if err := validateSize(cols, rows); err != nil {
		return nil, err
	}
	lib, err := load()
	if err != nil {
		return nil, err
	}
	m, err := lib.runtime.InstantiateModule(context.Background(), lib.code, wazero.NewModuleConfig().WithName(""))
	if err != nil {
		return nil, err
	}
	t := &Terminal{mod: m, cols: cols, rows: rows, fns: make(map[string]api.Function)}
	t.base = t.call("wasm_alloc", inputOffset+inputCap)
	if t.base == 0 {
		t.Close()
		return nil, errors.New("libghostty-vt 内存不足")
	}
	t.check("terminal_new", 0, t.base, uint32(cols), uint32(rows))
	t.check("render_state_new", 0, t.base+4)
	t.check("render_state_row_iterator_new", 0, t.base+iterSlot)
	t.check("render_state_row_cells_new", 0, t.base+cellsSlot)
	if t.err != nil {
		err = t.err
		t.Close()
		return nil, err
	}
	t.term, _ = m.Memory().ReadUint32Le(t.base)
	t.render, _ = m.Memory().ReadUint32Le(t.base + 4)
	t.iter, _ = m.Memory().ReadUint32Le(t.base + iterSlot)
	t.cells, _ = m.Memory().ReadUint32Le(t.base + cellsSlot)
	if t.term == 0 || t.render == 0 || t.iter == 0 || t.cells == 0 {
		t.Close()
		return nil, errors.New("libghostty-vt 初始化失败")
	}
	// Disable image storage. Enable Unicode grapheme clustering locally so
	// variation selectors and joined emoji occupy the same cells as the host.
	m.Memory().WriteUint64Le(t.base+inputOffset, 0)
	// GHOSTTY_UNSUPPORTED means this build already excludes Kitty graphics.
	if status := int32(t.call("terminal_set", t.term, optKittyImageStorage, t.base+inputOffset)); status != 0 && status != unsupported {
		t.Close()
		return nil, fmt.Errorf("libghostty-vt 禁用图像失败 (%d)", status)
	}
	// GhosttyTerminalModeConfig { uint16_t mode, bool value }. Setting the
	// reset default also keeps joined emoji aligned after a program sends RIS.
	m.Memory().WriteUint32Le(t.base+inputOffset, modeGraphemeCluster|1<<16)
	t.check("terminal_set", t.term, optModeDefault, t.base+inputOffset)
	if t.err != nil {
		err = t.err
		t.Close()
		return nil, err
	}
	return t, nil
}

// A trap or ABI error invalidates the whole instance. Remember the first
// failure and stop crossing the Wasm boundary until the owner closes it.
func (t *Terminal) call(name string, args ...uint32) uint32 {
	if t.err != nil {
		return 0
	}
	f := t.fns[name]
	if f == nil {
		f = t.mod.ExportedFunction("ghostty_" + name)
		if f == nil {
			t.err = fmt.Errorf("libghostty-vt 缺少 %s", name)
			return 0
		}
		t.fns[name] = f
	}
	for i, v := range args {
		t.stack[i] = uint64(v)
	}
	if err := f.CallWithStack(context.Background(), t.stack[:]); err != nil {
		t.err = fmt.Errorf("libghostty-vt %s: %w", name, err)
		return 0
	}
	return uint32(t.stack[0])
}

func (t *Terminal) check(name string, args ...uint32) {
	if status := t.call(name, args...); status != 0 {
		t.err = fmt.Errorf("libghostty-vt %s (%d)", name, int32(status))
	}
}

func (t *Terminal) Close() {
	if t.mod != nil {
		t.mod.Close(context.Background())
		t.mod = nil
		t.fns = nil
		t.err = errors.New("终端已关闭")
	}
}

func (t *Terminal) Feed(data []byte) error {
	for len(data) > 0 && t.err == nil {
		n := min(len(data), inputCap)
		if !t.mod.Memory().Write(t.base+inputOffset, data[:n]) {
			return errors.New("libghostty-vt 写入缓冲区无效")
		}
		t.call("terminal_vt_write", t.term, t.base+inputOffset, uint32(n))
		data = data[n:]
	}
	return t.err
}

func (t *Terminal) Resize(cols, rows int) error {
	if err := validateSize(cols, rows); err != nil {
		return err
	}
	if t.cols != cols || t.rows != rows {
		t.check("terminal_resize", t.term, uint32(cols), uint32(rows), 0, 0)
		if t.err == nil {
			t.cols, t.rows = cols, rows
		}
	}
	return t.err
}

// Module returns an independent copy of the pinned, import-free viewer module.
func ModuleAvailable() bool { return verifyModule() == nil }
func Module() []byte {
	if verifyModule() != nil {
		return nil
	}
	return append([]byte(nil), wasm...)
}
