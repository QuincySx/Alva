//go:build desktop

package hubdesktop

import (
	"errors"

	"github.com/egoist/mygo/ui"
)

// qrMatrix is a square QR code matrix (ISO/IEC 18004, Byte mode, ECC Level L,
// Versions 1..10, up to 271 UTF-8 bytes) rendered directly via MyGo ui.Painter
// with zero third-party dependencies.
type qrMatrix struct {
	size    int
	modules []bool
}

func (m qrMatrix) at(x, y int) bool {
	if x < 0 || y < 0 || x >= m.size || y >= m.size {
		return false
	}
	return m.modules[y*m.size+x]
}

type qrVersionSpec struct {
	version    int
	dataBytes  int
	ecPerBlock int
	g1Blocks   int
	g1Data     int
	g2Blocks   int
	g2Data     int
	align      []int
	verInfo    uint32
}

var qrSpecsL = []qrVersionSpec{
	{version: 1, dataBytes: 19, ecPerBlock: 7, g1Blocks: 1, g1Data: 19},
	{version: 2, dataBytes: 34, ecPerBlock: 10, g1Blocks: 1, g1Data: 34, align: []int{6, 18}},
	{version: 3, dataBytes: 55, ecPerBlock: 15, g1Blocks: 1, g1Data: 55, align: []int{6, 22}},
	{version: 4, dataBytes: 80, ecPerBlock: 20, g1Blocks: 1, g1Data: 80, align: []int{6, 26}},
	{version: 5, dataBytes: 108, ecPerBlock: 26, g1Blocks: 1, g1Data: 108, align: []int{6, 30}},
	{version: 6, dataBytes: 136, ecPerBlock: 18, g1Blocks: 2, g1Data: 68, align: []int{6, 34}},
	{version: 7, dataBytes: 156, ecPerBlock: 20, g1Blocks: 2, g1Data: 78, align: []int{6, 22, 38}, verInfo: 0x07c94},
	{version: 8, dataBytes: 194, ecPerBlock: 24, g1Blocks: 2, g1Data: 97, align: []int{6, 24, 42}, verInfo: 0x085bc},
	{version: 9, dataBytes: 232, ecPerBlock: 30, g1Blocks: 2, g1Data: 116, align: []int{6, 26, 46}, verInfo: 0x09a99},
	{version: 10, dataBytes: 274, ecPerBlock: 18, g1Blocks: 2, g1Data: 68, g2Blocks: 2, g2Data: 69, align: []int{6, 28, 50}, verInfo: 0x0a4d3},
}

var qrFormatL = [8]uint16{0x77c4, 0x72f3, 0x7daa, 0x789d, 0x662f, 0x6318, 0x6c41, 0x6976}

func encodeQRCode(text string) (qrMatrix, error) {
	payload := []byte(text)
	if len(payload) == 0 {
		return qrMatrix{}, errors.New("empty QR payload")
	}
	var spec *qrVersionSpec
	for i := range qrSpecsL {
		s := &qrSpecsL[i]
		// Byte mode header: 4 bits mode + 8 bits count (V1-9) or 16 bits count (V10+).
		headerBits := 4 + 8
		if s.version >= 10 {
			headerBits = 4 + 16
		}
		if headerBits+len(payload)*8 <= s.dataBytes*8 {
			spec = s
			break
		}
	}
	if spec == nil {
		return qrMatrix{}, errors.New("QR payload exceeds version 10 capacity")
	}

	// Build bit stream: 0100 (byte mode), char count, data bytes, terminator, pad.
	bits := make([]byte, 0, spec.dataBytes*8)
	appendBits := func(val uint32, n int) {
		for i := n - 1; i >= 0; i-- {
			bits = append(bits, byte((val>>i)&1))
		}
	}
	appendBits(0b0100, 4)
	if spec.version >= 10 {
		appendBits(uint32(len(payload)), 16)
	} else {
		appendBits(uint32(len(payload)), 8)
	}
	for _, b := range payload {
		appendBits(uint32(b), 8)
	}
	capBits := spec.dataBytes * 8
	for i := 0; i < 4 && len(bits) < capBits; i++ {
		bits = append(bits, 0)
	}
	for len(bits)%8 != 0 {
		bits = append(bits, 0)
	}
	data := make([]byte, len(bits)/8)
	for i := range data {
		var b byte
		for j := 0; j < 8; j++ {
			b = (b << 1) | bits[i*8+j]
		}
		data[i] = b
	}
	for pad := 0; len(data) < spec.dataBytes; pad++ {
		if pad%2 == 0 {
			data = append(data, 0xEC)
		} else {
			data = append(data, 0x11)
		}
	}

	// Split into RS blocks & compute EC bytes.
	totalBlocks := spec.g1Blocks + spec.g2Blocks
	dataBlocks := make([][]byte, 0, totalBlocks)
	ecBlocks := make([][]byte, 0, totalBlocks)
	pos := 0
	for i := 0; i < spec.g1Blocks; i++ {
		blk := data[pos : pos+spec.g1Data]
		pos += spec.g1Data
		dataBlocks = append(dataBlocks, blk)
		ecBlocks = append(ecBlocks, qrRSCompute(blk, spec.ecPerBlock))
	}
	for i := 0; i < spec.g2Blocks; i++ {
		blk := data[pos : pos+spec.g2Data]
		pos += spec.g2Data
		dataBlocks = append(dataBlocks, blk)
		ecBlocks = append(ecBlocks, qrRSCompute(blk, spec.ecPerBlock))
	}

	// Interleave data then EC codewords.
	maxData := max(spec.g1Data, spec.g2Data)
	stream := make([]byte, 0, spec.dataBytes+totalBlocks*spec.ecPerBlock)
	for i := 0; i < maxData; i++ {
		for _, blk := range dataBlocks {
			if i < len(blk) {
				stream = append(stream, blk[i])
			}
		}
	}
	for i := 0; i < spec.ecPerBlock; i++ {
		for _, ec := range ecBlocks {
			stream = append(stream, ec[i])
		}
	}

	size := spec.version*4 + 17
	base := make([]bool, size*size)
	fn := make([]bool, size*size)
	setFn := func(x, y int, dark bool) {
		base[y*size+x] = dark
		fn[y*size+x] = true
	}

	// Finder patterns + separators.
	drawFinder := func(cx, cy int) {
		for dy := -4; dy <= 4; dy++ {
			for dx := -4; dx <= 4; dx++ {
				x, y := cx+dx, cy+dy
				if x < 0 || y < 0 || x >= size || y >= size {
					continue
				}
				adx, ady := dx, dy
				if adx < 0 {
					adx = -adx
				}
				if ady < 0 {
					ady = -ady
				}
				dist := max(adx, ady)
				setFn(x, y, dist != 2 && dist != 4)
			}
		}
	}
	drawFinder(3, 3)
	drawFinder(size-4, 3)
	drawFinder(3, size-4)

	// Alignment patterns.
	for _, cy := range spec.align {
		for _, cx := range spec.align {
			if fn[cy*size+cx] {
				continue
			}
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					adx, ady := dx, dy
					if adx < 0 {
						adx = -adx
					}
					if ady < 0 {
						ady = -ady
					}
					setFn(cx+dx, cy+dy, max(adx, ady) != 1)
				}
			}
		}
	}

	// Timing patterns & dark module.
	for i := 8; i < size-8; i++ {
		if !fn[6*size+i] {
			setFn(i, 6, i%2 == 0)
		}
		if !fn[i*size+6] {
			setFn(6, i, i%2 == 0)
		}
	}
	setFn(8, size-8, true)

	// Reserve format info cells.
	for i := 0; i < 9; i++ {
		if i != 6 {
			setFn(8, i, false)
			setFn(i, 8, false)
		}
	}
	for i := 0; i < 8; i++ {
		setFn(size-1-i, 8, false)
		if i < 7 {
			setFn(8, size-1-i, false)
		}
	}

	// Version info for V7+.
	if spec.version >= 7 {
		for i := 0; i < 18; i++ {
			bit := ((spec.verInfo >> i) & 1) == 1
			a, b := size-11+i%3, i/3
			setFn(a, b, bit)
			setFn(b, a, bit)
		}
	}

	// Place data bits in zigzag columns right-to-left.
	bitIdx := 0
	totalBits := len(stream) * 8
	upward := true
	for right := size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for step := 0; step < size; step++ {
			y := step
			if upward {
				y = size - 1 - step
			}
			for j := 0; j < 2; j++ {
				x := right - j
				if fn[y*size+x] {
					continue
				}
				var dark bool
				if bitIdx < totalBits {
					dark = ((stream[bitIdx/8] >> (7 - bitIdx%8)) & 1) == 1
					bitIdx++
				}
				base[y*size+x] = dark
			}
		}
		upward = !upward
	}

	// Try masks 0..7 and select lowest penalty.
	bestScore := int(^uint(0) >> 1)
	var best []bool
	for mask := 0; mask < 8; mask++ {
		cand := make([]bool, len(base))
		copy(cand, base)
		for y := 0; y < size; y++ {
			for x := 0; x < size; x++ {
				if fn[y*size+x] {
					continue
				}
				if qrMaskInvert(mask, x, y) {
					cand[y*size+x] = !cand[y*size+x]
				}
			}
		}
		qrApplyFormat(cand, size, qrFormatL[mask])
		score := qrPenalty(cand, size)
		if score < bestScore {
			bestScore = score
			best = cand
		}
	}
	return qrMatrix{size: size, modules: best}, nil
}

func qrMaskInvert(mask, x, y int) bool {
	switch mask {
	case 0:
		return (x+y)%2 == 0
	case 1:
		return y%2 == 0
	case 2:
		return x%3 == 0
	case 3:
		return (x+y)%3 == 0
	case 4:
		return (y/2+x/3)%2 == 0
	case 5:
		return (x*y)%2+(x*y)%3 == 0
	case 6:
		return ((x*y)%2+(x*y)%3)%2 == 0
	case 7:
		return ((x+y)%2+(x*y)%3)%2 == 0
	default:
		return false
	}
}

func qrApplyFormat(m []bool, size int, bits uint16) {
	bit := func(i int) bool { return ((bits >> i) & 1) == 1 }
	for i := 0; i <= 5; i++ {
		m[i*size+8] = bit(i)
	}
	m[7*size+8] = bit(6)
	m[8*size+8] = bit(7)
	m[8*size+7] = bit(8)
	for i := 9; i < 15; i++ {
		m[8*size+(14-i)] = bit(i)
	}
	for i := 0; i < 8; i++ {
		m[8*size+(size-1-i)] = bit(i)
	}
	for i := 8; i < 15; i++ {
		m[(size-15+i)*size+8] = bit(i)
	}
	m[(size-8)*size+8] = true
}

func qrPenalty(m []bool, size int) int {
	score := 0
	// Rule 1: 5+ consecutive same-color modules in rows/cols.
	for y := 0; y < size; y++ {
		run, prev := 1, m[y*size]
		for x := 1; x < size; x++ {
			if m[y*size+x] == prev {
				run++
				if run == 5 {
					score += 3
				} else if run > 5 {
					score++
				}
			} else {
				prev, run = m[y*size+x], 1
			}
		}
	}
	for x := 0; x < size; x++ {
		run, prev := 1, m[x]
		for y := 1; y < size; y++ {
			if m[y*size+x] == prev {
				run++
				if run == 5 {
					score += 3
				} else if run > 5 {
					score++
				}
			} else {
				prev, run = m[y*size+x], 1
			}
		}
	}
	// Rule 2: 2x2 same-color blocks.
	for y := 0; y < size-1; y++ {
		for x := 0; x < size-1; x++ {
			c := m[y*size+x]
			if m[y*size+x+1] == c && m[(y+1)*size+x] == c && m[(y+1)*size+x+1] == c {
				score += 3
			}
		}
	}
	// Rule 4: dark ratio balance.
	dark := 0
	for _, v := range m {
		if v {
			dark++
		}
	}
	pct := dark * 100 / len(m)
	diff := pct - 50
	if diff < 0 {
		diff = -diff
	}
	score += (diff / 5) * 10
	return score
}

func qrGFMul(x, y byte) byte {
	var z byte
	for i := 7; i >= 0; i-- {
		if z&0x80 != 0 {
			z = (z << 1) ^ 0x1D
		} else {
			z <<= 1
		}
		if (y>>i)&1 != 0 {
			z ^= x
		}
	}
	return z
}

func qrRSCompute(data []byte, degree int) []byte {
	gen := make([]byte, degree)
	gen[degree-1] = 1
	root := byte(1)
	for i := 0; i < degree; i++ {
		for j := 0; j < degree; j++ {
			gen[j] = qrGFMul(gen[j], root)
			if j+1 < degree {
				gen[j] ^= gen[j+1]
			}
		}
		root = qrGFMul(root, 0x02)
	}
	rem := make([]byte, degree)
	for _, b := range data {
		factor := b ^ rem[0]
		copy(rem, rem[1:])
		rem[degree-1] = 0
		for j := 0; j < degree; j++ {
			rem[j] ^= qrGFMul(gen[j], factor)
		}
	}
	return rem
}

// buildQRCodeWidget paints a crisp high-contrast scannable QR code card with
// a 4-module white quiet zone.
func buildQRCodeWidget(c *ui.Context, key, payload string, size float32) {
	mat, err := encodeQRCode(payload)
	if err != nil {
		return
	}
	ui.Box(c.Key(key)).Label("Remote pairing QR code").Size(size, size).Radius(12).Background(ui.RGB(255, 255, 255)).Shrink(0).
		Draw(func(pt *ui.Painter, r ui.Rect) {
			const quiet = 4
			total := float32(mat.size + quiet*2)
			cell := min(r.W, r.H) / total
			ox := r.X + (r.W-cell*total)/2
			oy := r.Y + (r.H-cell*total)/2
			black := ui.RGB(12, 12, 16)
			for y := 0; y < mat.size; y++ {
				for x := 0; x < mat.size; x++ {
					if mat.at(x, y) {
						pt.Fill(ui.Rect{
							X: ox + float32(x+quiet)*cell,
							Y: oy + float32(y+quiet)*cell,
							W: cell + 0.25,
							H: cell + 0.25,
						}, black, 0)
					}
				}
			}
		})
}
