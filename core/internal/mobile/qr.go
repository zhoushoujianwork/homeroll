package mobile

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Pure-Go dependency-free ISO/IEC 18004 Byte-mode QR Code encoder (ECC Level M, Versions 1..16).
// Renders crisp inline SVG with a 4-module quiet zone so any iOS/Android camera or scanner decodes it reliably.

type qrVersionSpec struct {
	version    int
	dataCW     int // total data codewords at Level M
	ecPerBlock int // EC codewords per RS block at Level M
	g1Blocks   int
	g1Data     int
	g2Blocks   int
	g2Data     int
	align      []int
}

// ISO/IEC 18004 Table 9 (Error Correction Level M) + Annex E Table E.1 (Alignment Patterns) for Versions 1..16.
var qrSpecsM = []qrVersionSpec{
	{version: 1, dataCW: 16, ecPerBlock: 10, g1Blocks: 1, g1Data: 16, g2Blocks: 0, g2Data: 0, align: nil},
	{version: 2, dataCW: 28, ecPerBlock: 16, g1Blocks: 1, g1Data: 28, g2Blocks: 0, g2Data: 0, align: []int{6, 18}},
	{version: 3, dataCW: 44, ecPerBlock: 26, g1Blocks: 1, g1Data: 44, g2Blocks: 0, g2Data: 0, align: []int{6, 22}},
	{version: 4, dataCW: 64, ecPerBlock: 18, g1Blocks: 2, g1Data: 32, g2Blocks: 0, g2Data: 0, align: []int{6, 26}},
	{version: 5, dataCW: 86, ecPerBlock: 24, g1Blocks: 2, g1Data: 43, g2Blocks: 0, g2Data: 0, align: []int{6, 30}},
	{version: 6, dataCW: 108, ecPerBlock: 16, g1Blocks: 4, g1Data: 27, g2Blocks: 0, g2Data: 0, align: []int{6, 34}},
	{version: 7, dataCW: 124, ecPerBlock: 18, g1Blocks: 4, g1Data: 31, g2Blocks: 0, g2Data: 0, align: []int{6, 22, 38}},
	{version: 8, dataCW: 154, ecPerBlock: 22, g1Blocks: 2, g1Data: 38, g2Blocks: 2, g2Data: 39, align: []int{6, 24, 42}},
	{version: 9, dataCW: 182, ecPerBlock: 22, g1Blocks: 3, g1Data: 36, g2Blocks: 2, g2Data: 37, align: []int{6, 26, 46}},
	{version: 10, dataCW: 216, ecPerBlock: 26, g1Blocks: 4, g1Data: 43, g2Blocks: 1, g2Data: 44, align: []int{6, 28, 50}},
	{version: 11, dataCW: 254, ecPerBlock: 30, g1Blocks: 1, g1Data: 50, g2Blocks: 4, g2Data: 51, align: []int{6, 30, 54}},
	{version: 12, dataCW: 290, ecPerBlock: 22, g1Blocks: 6, g1Data: 36, g2Blocks: 2, g2Data: 37, align: []int{6, 32, 58}},
	{version: 13, dataCW: 334, ecPerBlock: 22, g1Blocks: 8, g1Data: 37, g2Blocks: 1, g2Data: 38, align: []int{6, 34, 62}},
	{version: 14, dataCW: 365, ecPerBlock: 24, g1Blocks: 4, g1Data: 40, g2Blocks: 5, g2Data: 41, align: []int{6, 26, 46, 66}},
	{version: 15, dataCW: 415, ecPerBlock: 24, g1Blocks: 5, g1Data: 41, g2Blocks: 5, g2Data: 42, align: []int{6, 26, 48, 70}},
	{version: 16, dataCW: 453, ecPerBlock: 28, g1Blocks: 7, g1Data: 45, g2Blocks: 3, g2Data: 46, align: []int{6, 26, 50, 74}},
}

// GF(256) lookup tables with primitive polynomial 0x11D (x^8 + x^4 + x^3 + x^2 + 1).
var (
	gfExp [512]byte
	gfLog [256]byte
)

func init() {
	x := 1
	for i := 0; i < 255; i++ {
		gfExp[i] = byte(x)
		gfLog[x] = byte(i)
		x <<= 1
		if x&0x100 != 0 {
			x ^= 0x11D
		}
	}
	for i := 255; i < 512; i++ {
		gfExp[i] = gfExp[i-255]
	}
}

func gfMul(a, b byte) byte {
	if a == 0 || b == 0 {
		return 0
	}
	return gfExp[int(gfLog[a])+int(gfLog[b])]
}

// rsGeneratorPoly computes prod_{i=0}^{ecCount-1} (x - alpha^i) in GF(256).
// Returned slice has length ecCount+1 with leading coefficient 1 at index 0.
func rsGeneratorPoly(ecCount int) []byte {
	gen := []byte{1}
	for i := 0; i < ecCount; i++ {
		next := make([]byte, len(gen)+1)
		factor := gfExp[i]
		for j, coef := range gen {
			next[j] ^= coef
			next[j+1] ^= gfMul(coef, factor)
		}
		gen = next
	}
	return gen
}

// rsComputeEC returns ecCount Reed-Solomon error correction codewords for data.
func rsComputeEC(data []byte, ecCount int) []byte {
	gen := rsGeneratorPoly(ecCount)
	rem := make([]byte, ecCount)
	for _, b := range data {
		factor := b ^ rem[0]
		copy(rem, rem[1:])
		rem[ecCount-1] = 0
		if factor != 0 {
			for i := 0; i < ecCount; i++ {
				rem[i] ^= gfMul(gen[i+1], factor)
			}
		}
	}
	return rem
}

// QRCode holds an encoded square boolean module matrix (true = dark, false = light).
type QRCode struct {
	Version int
	Size    int
	Modules [][]bool
}

// EncodeQRCode encodes payload in Byte mode at ECC Level M (selecting the smallest version 1..16).
func EncodeQRCode(payload string) (*QRCode, error) {
	raw := []byte(payload)
	if len(raw) == 0 {
		return nil, errors.New("qr payload is empty")
	}

	var spec *qrVersionSpec
	for i := range qrSpecsM {
		s := &qrSpecsM[i]
		countBits := 8
		if s.version >= 10 {
			countBits = 16
		}
		neededBits := 4 + countBits + len(raw)*8
		if neededBits <= s.dataCW*8 {
			spec = s
			break
		}
	}
	if spec == nil {
		return nil, fmt.Errorf("qr payload length %d exceeds version 16 Level M capacity (450 bytes)", len(raw))
	}

	dataCW := encodeByteModeCodewords(raw, spec)
	allCW := interleaveAndAddEC(dataCW, spec)

	size := 17 + 4*spec.version
	base := newQRMatrix(size)
	placeFunctionPatterns(base, spec)
	placeDataBits(base, allCW)

	bestMask := 0
	bestPenalty := int(^uint(0) >> 1)
	var bestGrid [][]bool

	for mask := 0; mask < 8; mask++ {
		cand := applyMaskAndMetadata(base, spec, mask)
		pen := evaluatePenalty(cand)
		if pen < bestPenalty {
			bestPenalty = pen
			bestMask = mask
			bestGrid = cand
		}
	}
	_ = bestMask

	return &QRCode{
		Version: spec.version,
		Size:    size,
		Modules: bestGrid,
	}, nil
}

// RenderQRCodeSVG encodes payload as an ECC-M QR Code and returns an inline <svg> with a 4-module quiet zone.
func RenderQRCodeSVG(payload string) (string, error) {
	qr, err := EncodeQRCode(payload)
	if err != nil {
		return "", err
	}
	return qr.SVG(4), nil
}

// SVG renders the QR matrix as a compact crisp inline SVG with the requested quiet zone in modules.
func (q *QRCode) SVG(quietZone int) string {
	if quietZone < 0 {
		quietZone = 0
	}
	total := q.Size + quietZone*2
	var b strings.Builder
	b.Grow(q.Size * q.Size * 3)
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 `)
	b.WriteString(strconv.Itoa(total))
	b.WriteByte(' ')
	b.WriteString(strconv.Itoa(total))
	b.WriteString(`" shape-rendering="crispEdges" role="img" aria-label="RollMori Pairing QR Code"><rect width="100%" height="100%" fill="#ffffff"/><path fill="#000000" d="`)

	for r := 0; r < q.Size; r++ {
		row := q.Modules[r]
		c := 0
		for c < q.Size {
			if !row[c] {
				c++
				continue
			}
			start := c
			for c < q.Size && row[c] {
				c++
			}
			runLen := c - start
			b.WriteByte('M')
			b.WriteString(strconv.Itoa(start + quietZone))
			b.WriteByte(' ')
			b.WriteString(strconv.Itoa(r + quietZone))
			b.WriteByte('h')
			b.WriteString(strconv.Itoa(runLen))
			b.WriteString("v1h-")
			b.WriteString(strconv.Itoa(runLen))
			b.WriteByte('z')
		}
	}
	b.WriteString(`"/></svg>`)
	return b.String()
}

type bitBuffer struct {
	bits []bool
}

func (bb *bitBuffer) appendBits(val uint32, length int) {
	for i := length - 1; i >= 0; i-- {
		bb.bits = append(bb.bits, (val&(1<<uint(i))) != 0)
	}
}

func encodeByteModeCodewords(raw []byte, spec *qrVersionSpec) []byte {
	capBits := spec.dataCW * 8
	var bb bitBuffer
	bb.bits = make([]bool, 0, capBits)

	// Mode indicator: Byte mode = 0100
	bb.appendBits(0x4, 4)

	// Character count indicator: 8 bits (V1..V9) or 16 bits (V10..V16)
	countBits := 8
	if spec.version >= 10 {
		countBits = 16
	}
	bb.appendBits(uint32(len(raw)), countBits)

	// Payload bytes
	for _, b := range raw {
		bb.appendBits(uint32(b), 8)
	}

	// Terminator (up to 4 zero bits)
	termLen := capBits - len(bb.bits)
	if termLen > 4 {
		termLen = 4
	}
	for i := 0; i < termLen; i++ {
		bb.bits = append(bb.bits, false)
	}

	// Pad to next byte boundary
	for len(bb.bits)%8 != 0 {
		bb.bits = append(bb.bits, false)
	}

	// Pack bits into bytes
	cw := make([]byte, 0, spec.dataCW)
	for i := 0; i < len(bb.bits); i += 8 {
		var v byte
		for j := 0; j < 8; j++ {
			v <<= 1
			if bb.bits[i+j] {
				v |= 1
			}
		}
		cw = append(cw, v)
	}

	// Pad codewords alternating 0xEC, 0x11
	pad := []byte{0xEC, 0x11}
	for i := 0; len(cw) < spec.dataCW; i++ {
		cw = append(cw, pad[i%2])
	}
	return cw
}

func interleaveAndAddEC(dataCW []byte, spec *qrVersionSpec) []byte {
	totalBlocks := spec.g1Blocks + spec.g2Blocks
	dataBlocks := make([][]byte, totalBlocks)
	ecBlocks := make([][]byte, totalBlocks)

	offset := 0
	maxDataLen := spec.g1Data
	if spec.g2Blocks > 0 && spec.g2Data > maxDataLen {
		maxDataLen = spec.g2Data
	}

	for b := 0; b < totalBlocks; b++ {
		blockLen := spec.g1Data
		if b >= spec.g1Blocks {
			blockLen = spec.g2Data
		}
		blk := make([]byte, blockLen)
		copy(blk, dataCW[offset:offset+blockLen])
		offset += blockLen
		dataBlocks[b] = blk
		ecBlocks[b] = rsComputeEC(blk, spec.ecPerBlock)
	}

	out := make([]byte, 0, spec.dataCW+totalBlocks*spec.ecPerBlock)
	for i := 0; i < maxDataLen; i++ {
		for b := 0; b < totalBlocks; b++ {
			if i < len(dataBlocks[b]) {
				out = append(out, dataBlocks[b][i])
			}
		}
	}
	for i := 0; i < spec.ecPerBlock; i++ {
		for b := 0; b < totalBlocks; b++ {
			out = append(out, ecBlocks[b][i])
		}
	}
	return out
}

type qrMatrix struct {
	size   int
	dark   [][]bool
	isFunc [][]bool
}

func newQRMatrix(size int) *qrMatrix {
	dark := make([][]bool, size)
	isFunc := make([][]bool, size)
	for i := 0; i < size; i++ {
		dark[i] = make([]bool, size)
		isFunc[i] = make([]bool, size)
	}
	return &qrMatrix{size: size, dark: dark, isFunc: isFunc}
}

func (m *qrMatrix) setFunc(r, c int, v bool) {
	if r < 0 || r >= m.size || c < 0 || c >= m.size {
		return
	}
	m.dark[r][c] = v
	m.isFunc[r][c] = true
}

func placeFunctionPatterns(m *qrMatrix, spec *qrVersionSpec) {
	size := m.size

	// 1. Finder patterns + 1-module separators
	placeFinder := func(top, left int) {
		for dr := -1; dr <= 7; dr++ {
			for dc := -1; dc <= 7; dc++ {
				r, c := top+dr, left+dc
				if r < 0 || r >= size || c < 0 || c >= size {
					continue
				}
				dark := false
				if dr >= 0 && dr <= 6 && dc >= 0 && dc <= 6 {
					if dr == 0 || dr == 6 || dc == 0 || dc == 6 || (dr >= 2 && dr <= 4 && dc >= 2 && dc <= 4) {
						dark = true
					}
				}
				m.setFunc(r, c, dark)
			}
		}
	}
	placeFinder(0, 0)
	placeFinder(0, size-7)
	placeFinder(size-7, 0)

	// 2. Alignment patterns (skip the 3 corners overlapping finder patterns)
	if len(spec.align) > 0 {
		for _, cr := range spec.align {
			for _, cc := range spec.align {
				if (cr < 9 && cc < 9) || (cr < 9 && cc >= size-8) || (cr >= size-8 && cc < 9) {
					continue
				}
				for dr := -2; dr <= 2; dr++ {
					for dc := -2; dc <= 2; dc++ {
						dist := dr
						if dist < 0 {
							dist = -dist
						}
						dcAbs := dc
						if dcAbs < 0 {
							dcAbs = -dcAbs
						}
						if dcAbs > dist {
							dist = dcAbs
						}
						m.setFunc(cr+dr, cc+dc, dist != 1)
					}
				}
			}
		}
	}

	// 3. Timing patterns (row 6 and col 6)
	for i := 8; i < size-8; i++ {
		dark := i%2 == 0
		if !m.isFunc[6][i] {
			m.setFunc(6, i, dark)
		}
		if !m.isFunc[i][6] {
			m.setFunc(i, 6, dark)
		}
	}

	// 4. Dark module at (4*version + 9, 8) == (size - 8, 8)
	m.setFunc(size-8, 8, true)

	// 5. Reserve format info areas (filled during mask evaluation)
	for i := 0; i <= 8; i++ {
		if i != 6 {
			m.setFunc(8, i, false)
			m.setFunc(i, 8, false)
		}
	}
	for i := size - 8; i < size; i++ {
		m.setFunc(8, i, false)
	}
	for i := size - 7; i < size; i++ {
		m.setFunc(i, 8, false)
	}

	// 6. Reserve version info areas for versions >= 7
	if spec.version >= 7 {
		for i := 0; i < 6; i++ {
			for j := 0; j < 3; j++ {
				m.setFunc(i, size-11+j, false)
				m.setFunc(size-11+j, i, false)
			}
		}
	}
}

func placeDataBits(m *qrMatrix, codewords []byte) {
	size := m.size
	bitIdx := 0
	totalBits := len(codewords) * 8
	upward := true

	for col := size - 1; col >= 1; col -= 2 {
		if col == 6 {
			col = 5
		}
		for i := 0; i < size; i++ {
			row := i
			if upward {
				row = size - 1 - i
			}
			for dx := 0; dx < 2; dx++ {
				c := col - dx
				if m.isFunc[row][c] {
					continue
				}
				dark := false
				if bitIdx < totalBits {
					dark = ((codewords[bitIdx/8] >> uint(7-(bitIdx%8))) & 1) != 0
					bitIdx++
				}
				m.dark[row][c] = dark
			}
		}
		upward = !upward
	}
}

func applyMaskAndMetadata(base *qrMatrix, spec *qrVersionSpec, mask int) [][]bool {
	size := base.size
	grid := make([][]bool, size)
	for r := 0; r < size; r++ {
		grid[r] = make([]bool, size)
		for c := 0; c < size; c++ {
			v := base.dark[r][c]
			if !base.isFunc[r][c] && maskMatch(mask, r, c) {
				v = !v
			}
			grid[r][c] = v
		}
	}

	// Write format info (ECC Level M = 0b00, 3-bit mask)
	fmtBits := computeFormatBitsM(mask)
	// Copy 1 (around top-left finder)
	for i := 0; i <= 5; i++ {
		grid[8][i] = ((fmtBits >> uint(14-i)) & 1) != 0
	}
	grid[8][7] = ((fmtBits >> 8) & 1) != 0
	grid[8][8] = ((fmtBits >> 7) & 1) != 0
	grid[7][8] = ((fmtBits >> 6) & 1) != 0
	for i := 0; i <= 5; i++ {
		grid[5-i][8] = ((fmtBits >> uint(5-i)) & 1) != 0
	}

	// Copy 2 (bottom-left and top-right)
	for i := 0; i <= 6; i++ {
		grid[size-1-i][8] = ((fmtBits >> uint(14-i)) & 1) != 0
	}
	for i := 0; i <= 7; i++ {
		grid[8][size-8+i] = ((fmtBits >> uint(7-i)) & 1) != 0
	}

	// Write version info for Version >= 7
	if spec.version >= 7 {
		verBits := computeVersionBits(spec.version)
		for i := 0; i < 18; i++ {
			bit := ((verBits >> uint(i)) & 1) != 0
			r := i / 3
			c := size - 11 + (i % 3)
			grid[r][c] = bit
			grid[c][r] = bit
		}
	}

	return grid
}

func maskMatch(mask, r, c int) bool {
	switch mask {
	case 0:
		return (r+c)%2 == 0
	case 1:
		return r%2 == 0
	case 2:
		return c%3 == 0
	case 3:
		return (r+c)%3 == 0
	case 4:
		return ((r/2)+(c/3))%2 == 0
	case 5:
		return ((r*c)%2)+((r*c)%3) == 0
	case 6:
		return (((r*c)%2)+((r*c)%3))%2 == 0
	case 7:
		return (((r+c)%2)+((r*c)%3))%2 == 0
	default:
		return false
	}
}

func computeFormatBitsM(mask int) uint32 {
	// ECC Level M indicator is 00 (binary)
	d := uint32(mask & 0x7)
	rem := d << 10
	for i := 14; i >= 10; i-- {
		if (rem & (1 << uint(i))) != 0 {
			rem ^= 0x537 << uint(i-10)
		}
	}
	return ((d << 10) | rem) ^ 0x5412
}

func computeVersionBits(version int) uint32 {
	rem := uint32(version) << 12
	for i := 17; i >= 12; i-- {
		if (rem & (1 << uint(i))) != 0 {
			rem ^= 0x1F25 << uint(i-12)
		}
	}
	return (uint32(version) << 12) | rem
}

// evaluatePenalty implements ISO/IEC 18004 Section 7.8.3.1 (rules N1..N4).
func evaluatePenalty(grid [][]bool) int {
	size := len(grid)
	penalty := 0

	// N1: 5 or more consecutive same-color modules in rows and columns
	for r := 0; r < size; r++ {
		runColor := grid[r][0]
		runLen := 1
		for c := 1; c < size; c++ {
			if grid[r][c] == runColor {
				runLen++
			} else {
				if runLen >= 5 {
					penalty += 3 + (runLen - 5)
				}
				runColor = grid[r][c]
				runLen = 1
			}
		}
		if runLen >= 5 {
			penalty += 3 + (runLen - 5)
		}
	}
	for c := 0; c < size; c++ {
		runColor := grid[0][c]
		runLen := 1
		for r := 1; r < size; r++ {
			if grid[r][c] == runColor {
				runLen++
			} else {
				if runLen >= 5 {
					penalty += 3 + (runLen - 5)
				}
				runColor = grid[r][c]
				runLen = 1
			}
		}
		if runLen >= 5 {
			penalty += 3 + (runLen - 5)
		}
	}

	// N2: 2x2 same-color blocks
	for r := 0; r < size-1; r++ {
		for c := 0; c < size-1; c++ {
			v := grid[r][c]
			if grid[r][c+1] == v && grid[r+1][c] == v && grid[r+1][c+1] == v {
				penalty += 3
			}
		}
	}

	// N3: Finder-like 1:1:3:1:1 patterns with 4 light modules on either side
	pattern1 := [11]bool{true, false, true, true, true, false, true, false, false, false, false}
	pattern2 := [11]bool{false, false, false, false, true, false, true, true, true, false, true}
	for r := 0; r < size; r++ {
		for c := 0; c <= size-11; c++ {
			m1, m2 := true, true
			for k := 0; k < 11; k++ {
				if grid[r][c+k] != pattern1[k] {
					m1 = false
				}
				if grid[r][c+k] != pattern2[k] {
					m2 = false
				}
			}
			if m1 || m2 {
				penalty += 40
			}
		}
	}
	for c := 0; c < size; c++ {
		for r := 0; r <= size-11; r++ {
			m1, m2 := true, true
			for k := 0; k < 11; k++ {
				if grid[r+k][c] != pattern1[k] {
					m1 = false
				}
				if grid[r+k][c] != pattern2[k] {
					m2 = false
				}
			}
			if m1 || m2 {
				penalty += 40
			}
		}
	}

	// N4: Dark module balance deviation from 50%
	darkCount := 0
	for r := 0; r < size; r++ {
		for c := 0; c < size; c++ {
			if grid[r][c] {
				darkCount++
			}
		}
	}
	total := size * size
	// k = floor(|darkCount*20 - total*10| / total)
	diff := darkCount*20 - total*10
	if diff < 0 {
		diff = -diff
	}
	penalty += (diff / total) * 10

	return penalty
}
