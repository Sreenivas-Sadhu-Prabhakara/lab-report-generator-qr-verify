package lab

import (
	"fmt"
	"strings"
)

// A QR encoder, in the standard library only.
//
// The tool needs a QR a phone camera will actually read, and a phone camera
// does not care how little code we wanted to write. So this is a real encoder
// for the one case the tool has: 8-bit byte mode, error-correction level M
// (the usual default, which tolerates about 15 per cent damage), versions 1 to
// 20, which carry up to 666 bytes — far more than a verification URL needs
// even with a long domain.
//
// Everything here follows ISO/IEC 18004: the Reed-Solomon code over GF(256)
// with primitive polynomial 0x11D, the block interleaving, the function
// patterns, the eight data masks chosen by the published penalty rules, and
// the BCH-protected format and version information. The tables below are
// cross-checked against the geometry in qr_test.go — the codeword count of
// every version is recomputed from the module layout rather than trusted — and
// a reader written independently of this encoder decodes every code the tests
// produce.

// QRLevel is the error-correction level. Only M is implemented.
const qrECLevelMBits = 0b00

// qrBlocks describes, for one version at level M, the Reed-Solomon block
// structure: error-correction codewords per block, then the two groups of
// blocks with their data codeword counts.
type qrBlocks struct {
	ecPerBlock int
	g1Blocks   int
	g1Data     int
	g2Blocks   int
	g2Data     int
}

func (b qrBlocks) totalData() int { return b.g1Blocks*b.g1Data + b.g2Blocks*b.g2Data }
func (b qrBlocks) totalCodewords() int {
	return b.totalData() + (b.g1Blocks+b.g2Blocks)*b.ecPerBlock
}

// qrBlockTable is indexed by version (1-based; index 0 unused).
var qrBlockTable = [21]qrBlocks{
	{},
	{10, 1, 16, 0, 0},   // 1
	{16, 1, 28, 0, 0},   // 2
	{26, 1, 44, 0, 0},   // 3
	{18, 2, 32, 0, 0},   // 4
	{24, 2, 43, 0, 0},   // 5
	{16, 4, 27, 0, 0},   // 6
	{18, 4, 31, 0, 0},   // 7
	{22, 2, 38, 2, 39},  // 8
	{22, 3, 36, 2, 37},  // 9
	{26, 4, 43, 1, 44},  // 10
	{30, 1, 50, 4, 51},  // 11
	{22, 6, 36, 2, 37},  // 12
	{22, 8, 37, 1, 38},  // 13
	{24, 4, 40, 5, 41},  // 14
	{24, 5, 41, 5, 42},  // 15
	{28, 7, 45, 3, 46},  // 16
	{28, 10, 46, 1, 47}, // 17
	{26, 9, 43, 4, 44},  // 18
	{26, 3, 44, 11, 45}, // 19
	{26, 3, 41, 13, 42}, // 20
}

// qrAlignment holds the alignment-pattern centre coordinates per version.
var qrAlignment = [21][]int{
	{},
	{},
	{6, 18},
	{6, 22},
	{6, 26},
	{6, 30},
	{6, 34},
	{6, 22, 38},
	{6, 24, 42},
	{6, 26, 46},
	{6, 28, 50},
	{6, 30, 54},
	{6, 32, 58},
	{6, 34, 62},
	{6, 26, 46, 66},
	{6, 26, 48, 70},
	{6, 26, 50, 74},
	{6, 30, 54, 78},
	{6, 30, 56, 82},
	{6, 30, 58, 86},
	{6, 34, 62, 90},
}

// qrRemainderBits are the padding bits after the last codeword, per version.
func qrRemainderBits(version int) int {
	switch {
	case version == 1:
		return 0
	case version <= 6:
		return 7
	case version <= 13:
		return 0
	default:
		return 3
	}
}

// qrCountBits is the width of the character-count indicator in byte mode.
func qrCountBits(version int) int {
	if version <= 9 {
		return 8
	}
	return 16
}

// QR is a finished symbol: a square of modules, dark or light.
type QR struct {
	Version int
	Mask    int
	Size    int
	modules []bool
}

// Dark reports whether the module at (x, y) is dark. Out-of-range is light, so
// a renderer can draw a quiet zone without bounds checks.
func (q *QR) Dark(x, y int) bool {
	if x < 0 || y < 0 || x >= q.Size || y >= q.Size {
		return false
	}
	return q.modules[y*q.Size+x]
}

func (q *QR) set(x, y int, dark bool) { q.modules[y*q.Size+x] = dark }

// EncodeQR builds a QR symbol for the bytes given, at error-correction level M,
// in the smallest version from 1 to 20 that holds them.
func EncodeQR(data []byte) (*QR, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("nothing to encode")
	}
	version := 0
	for v := 1; v <= 20; v++ {
		capacity := qrBlockTable[v].totalData() - 1 - qrCountBits(v)/8
		if len(data) <= capacity {
			version = v
			break
		}
	}
	if version == 0 {
		return nil, fmt.Errorf("%d bytes is more than this encoder's 666-byte limit", len(data))
	}

	codewords := qrCodewords(version, data)
	q := &QR{Version: version, Size: version*4 + 17, Mask: -1}
	q.modules = make([]bool, q.Size*q.Size)
	function := q.drawFunctionPatterns()
	q.writeVersionInfo() // does not depend on the mask, so it is in place before scoring
	q.placeCodewords(codewords, function)

	// Choose the mask by the published penalty rules, lowest penalty wins and
	// the lowest-numbered mask wins a tie.
	best, bestPenalty := 0, -1
	for mask := 0; mask < 8; mask++ {
		q.applyMask(mask, function)
		q.writeFormatInfo(mask)
		p := q.penalty()
		if bestPenalty < 0 || p < bestPenalty {
			best, bestPenalty = mask, p
		}
		q.applyMask(mask, function) // XOR again to undo
	}
	q.applyMask(best, function)
	q.writeFormatInfo(best)
	q.Mask = best
	return q, nil
}

// qrCodewords turns the payload into the final interleaved codeword stream.
func qrCodewords(version int, data []byte) []byte {
	blocks := qrBlockTable[version]
	countBits := qrCountBits(version)

	bits := newBitWriter()
	bits.write(0b0100, 4) // byte mode
	bits.write(uint(len(data)), countBits)
	for _, b := range data {
		bits.write(uint(b), 8)
	}
	capacityBits := blocks.totalData() * 8
	// Terminator: up to four zero bits, fewer if the symbol is nearly full.
	terminator := 4
	if remaining := capacityBits - bits.length(); remaining < terminator {
		terminator = remaining
	}
	bits.write(0, terminator)
	bits.padToByte()
	for i := 0; bits.length() < capacityBits; i++ {
		if i%2 == 0 {
			bits.write(0xEC, 8)
		} else {
			bits.write(0x11, 8)
		}
	}
	raw := bits.bytes()

	// Split into blocks, generating the error-correction codewords for each.
	dataBlocks := make([][]byte, 0, blocks.g1Blocks+blocks.g2Blocks)
	ecBlocks := make([][]byte, 0, blocks.g1Blocks+blocks.g2Blocks)
	at := 0
	add := func(count, size int) {
		for i := 0; i < count; i++ {
			block := raw[at : at+size]
			at += size
			dataBlocks = append(dataBlocks, block)
			ecBlocks = append(ecBlocks, rsEncode(block, blocks.ecPerBlock))
		}
	}
	add(blocks.g1Blocks, blocks.g1Data)
	add(blocks.g2Blocks, blocks.g2Data)

	// Interleave: the first codeword of every block, then the second, and so
	// on, then the same across the error-correction blocks.
	out := make([]byte, 0, blocks.totalCodewords())
	maxData := blocks.g1Data
	if blocks.g2Data > maxData {
		maxData = blocks.g2Data
	}
	for i := 0; i < maxData; i++ {
		for _, block := range dataBlocks {
			if i < len(block) {
				out = append(out, block[i])
			}
		}
	}
	for i := 0; i < blocks.ecPerBlock; i++ {
		for _, block := range ecBlocks {
			out = append(out, block[i])
		}
	}
	return out
}

// ---------- bit writer ----------

type bitWriter struct {
	buf  []byte
	bits int
}

func newBitWriter() *bitWriter { return &bitWriter{} }

func (w *bitWriter) write(value uint, width int) {
	for i := width - 1; i >= 0; i-- {
		bit := (value>>uint(i))&1 == 1
		if w.bits%8 == 0 {
			w.buf = append(w.buf, 0)
		}
		if bit {
			w.buf[w.bits/8] |= 1 << uint(7-w.bits%8)
		}
		w.bits++
	}
}

func (w *bitWriter) padToByte() {
	for w.bits%8 != 0 {
		w.write(0, 1)
	}
}

func (w *bitWriter) length() int { return w.bits }
func (w *bitWriter) bytes() []byte {
	return w.buf
}

// ---------- Reed-Solomon over GF(256) ----------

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
			x ^= 0x11D // the primitive polynomial the standard specifies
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

// rsGenerator is the generator polynomial of degree n, coefficients highest
// power first: (x - a^0)(x - a^1)...(x - a^(n-1)).
func rsGenerator(n int) []byte {
	g := []byte{1}
	for i := 0; i < n; i++ {
		next := make([]byte, len(g)+1)
		for j, c := range g {
			next[j] ^= c
			next[j+1] ^= gfMul(c, gfExp[i])
		}
		g = next
	}
	return g
}

// rsEncode returns the n error-correction codewords for one data block.
func rsEncode(data []byte, n int) []byte {
	gen := rsGenerator(n)
	remainder := make([]byte, n)
	for _, d := range data {
		factor := d ^ remainder[0]
		copy(remainder, remainder[1:])
		remainder[n-1] = 0
		if factor != 0 {
			for i := 0; i < n; i++ {
				remainder[i] ^= gfMul(gen[i+1], factor)
			}
		}
	}
	return remainder
}

// ---------- the symbol ----------

// drawFunctionPatterns lays down everything that is not data and returns the
// map of modules the data must skip.
func (q *QR) drawFunctionPatterns() []bool {
	function := make([]bool, q.Size*q.Size)
	reserve := func(x, y int, dark bool) {
		if x < 0 || y < 0 || x >= q.Size || y >= q.Size {
			return
		}
		q.set(x, y, dark)
		function[y*q.Size+x] = true
	}

	// Three finder patterns with their separators.
	for _, corner := range [][2]int{{0, 0}, {q.Size - 7, 0}, {0, q.Size - 7}} {
		cx, cy := corner[0], corner[1]
		for dy := -1; dy <= 7; dy++ {
			for dx := -1; dx <= 7; dx++ {
				x, y := cx+dx, cy+dy
				if x < 0 || y < 0 || x >= q.Size || y >= q.Size {
					continue
				}
				inRing := dx >= 0 && dx <= 6 && dy >= 0 && dy <= 6 &&
					(dx == 0 || dx == 6 || dy == 0 || dy == 6)
				inCore := dx >= 2 && dx <= 4 && dy >= 2 && dy <= 4
				reserve(x, y, inRing || inCore)
			}
		}
	}

	// Timing patterns along row 6 and column 6.
	for i := 8; i < q.Size-8; i++ {
		dark := i%2 == 0
		reserve(i, 6, dark)
		reserve(6, i, dark)
	}

	// Alignment patterns, except where they would sit on a finder.
	centres := qrAlignment[q.Version]
	for _, cy := range centres {
		for _, cx := range centres {
			if (cx <= 8 && cy <= 8) || (cx <= 8 && cy >= q.Size-9) || (cx >= q.Size-9 && cy <= 8) {
				continue
			}
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					ring := dx == -2 || dx == 2 || dy == -2 || dy == 2
					reserve(cx+dx, cy+dy, ring || (dx == 0 && dy == 0))
				}
			}
		}
	}

	// The dark module, always set, just above the bottom-left finder.
	reserve(8, q.Size-8, true)

	// Reserve the two format-information areas.
	for i := 0; i < 9; i++ {
		reserve(i, 8, q.Dark(i, 8))
		reserve(8, i, q.Dark(8, i))
	}
	for i := 0; i < 8; i++ {
		reserve(q.Size-1-i, 8, false)
		reserve(8, q.Size-1-i, q.Dark(8, q.Size-1-i))
	}

	// Reserve the two version-information areas from version 7.
	if q.Version >= 7 {
		for i := 0; i < 6; i++ {
			for j := 0; j < 3; j++ {
				reserve(q.Size-11+j, i, false)
				reserve(i, q.Size-11+j, false)
			}
		}
	}
	return function
}

// placeCodewords walks the symbol in the standard zigzag — two columns at a
// time from the bottom right, upwards then downwards, skipping the vertical
// timing column — and drops the bit stream into every module that is not a
// function pattern.
func (q *QR) placeCodewords(codewords []byte, function []bool) {
	bit := 0
	total := len(codewords)*8 + qrRemainderBits(q.Version)
	next := func() bool {
		if bit >= total {
			return false
		}
		index, offset := bit/8, bit%8
		bit++
		if index >= len(codewords) {
			return false // the remainder bits are always light
		}
		return codewords[index]&(1<<uint(7-offset)) != 0
	}

	upward := true
	for right := q.Size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5 // column 6 is the timing pattern; shift the pair left
		}
		for i := 0; i < q.Size; i++ {
			y := i
			if upward {
				y = q.Size - 1 - i
			}
			for _, x := range [2]int{right, right - 1} {
				if function[y*q.Size+x] {
					continue
				}
				q.set(x, y, next())
			}
		}
		upward = !upward
	}
}

// maskBit is the mask condition: true means the module is inverted.
func maskBit(mask, x, y int) bool {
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
	}
	return false
}

// applyMask XORs the mask over every data module. Applying it twice undoes it.
func (q *QR) applyMask(mask int, function []bool) {
	for y := 0; y < q.Size; y++ {
		for x := 0; x < q.Size; x++ {
			if function[y*q.Size+x] {
				continue
			}
			if maskBit(mask, x, y) {
				q.set(x, y, !q.Dark(x, y))
			}
		}
	}
}

// writeFormatInfo writes the 15-bit BCH-protected format information into both
// of its copies.
func (q *QR) writeFormatInfo(mask int) {
	data := qrECLevelMBits<<3 | mask
	value := data << 10
	for i := 14; i >= 10; i-- {
		if value&(1<<uint(i)) != 0 {
			value ^= 0x537 << uint(i-10)
		}
	}
	format := (data<<10 | value) ^ 0x5412
	bitAt := func(i int) bool { return format&(1<<uint(i)) != 0 }

	// Copy one: around the top-left finder.
	for i := 0; i <= 5; i++ {
		q.set(8, i, bitAt(i))
	}
	q.set(8, 7, bitAt(6))
	q.set(8, 8, bitAt(7))
	q.set(7, 8, bitAt(8))
	for i := 9; i <= 14; i++ {
		q.set(14-i, 8, bitAt(i))
	}

	// Copy two: under the top-right finder and right of the bottom-left one.
	for i := 0; i <= 7; i++ {
		q.set(q.Size-1-i, 8, bitAt(i))
	}
	for i := 8; i <= 14; i++ {
		q.set(8, q.Size-15+i, bitAt(i))
	}
	q.set(8, q.Size-8, true) // the dark module is never overwritten
}

// writeVersionInfo writes the 18-bit version information, from version 7.
func (q *QR) writeVersionInfo() {
	if q.Version < 7 {
		return
	}
	value := q.Version << 12
	for i := 17; i >= 12; i-- {
		if value&(1<<uint(i)) != 0 {
			value ^= 0x1F25 << uint(i-12)
		}
	}
	version := q.Version<<12 | value
	for i := 0; i < 18; i++ {
		bit := version&(1<<uint(i)) != 0
		x, y := i/3, q.Size-11+i%3
		q.set(x, y, bit)
		q.set(y, x, bit)
	}
}

// penalty scores a masked symbol by the four published rules; the lowest total
// wins.
func (q *QR) penalty() int {
	score := 0
	// Rule 1: runs of five or more of the same colour in a row or column.
	for i := 0; i < q.Size; i++ {
		score += lineRunPenalty(q, i, true)
		score += lineRunPenalty(q, i, false)
	}
	// Rule 2: every 2x2 block of one colour.
	for y := 0; y < q.Size-1; y++ {
		for x := 0; x < q.Size-1; x++ {
			c := q.Dark(x, y)
			if q.Dark(x+1, y) == c && q.Dark(x, y+1) == c && q.Dark(x+1, y+1) == c {
				score += 3
			}
		}
	}
	// Rule 3: the 1:1:3:1:1 finder-like pattern with four light modules on
	// either side, in any row or column.
	pattern := []bool{true, false, true, true, true, false, true}
	light4 := []bool{false, false, false, false}
	matches := func(get func(int) bool, start int, want []bool) bool {
		for i, w := range want {
			if start+i < 0 || start+i >= q.Size || get(start+i) != w {
				return false
			}
		}
		return true
	}
	for i := 0; i < q.Size; i++ {
		row := func(j int) bool { return q.Dark(j, i) }
		col := func(j int) bool { return q.Dark(i, j) }
		for _, get := range []func(int) bool{row, col} {
			for j := 0; j < q.Size; j++ {
				if !matches(get, j, pattern) {
					continue
				}
				if matches(get, j-4, light4) || matches(get, j+7, light4) {
					score += 40
				}
			}
		}
	}
	// Rule 4: deviation of the dark-module proportion from one half.
	dark := 0
	for _, m := range q.modules {
		if m {
			dark++
		}
	}
	total := q.Size * q.Size
	percent := dark * 100 / total
	deviation := percent - 50
	if deviation < 0 {
		deviation = -deviation
	}
	score += (deviation / 5) * 10
	return score
}

func lineRunPenalty(q *QR, index int, horizontal bool) int {
	score, run := 0, 0
	var previous bool
	for i := 0; i < q.Size; i++ {
		var dark bool
		if horizontal {
			dark = q.Dark(i, index)
		} else {
			dark = q.Dark(index, i)
		}
		if i > 0 && dark == previous {
			run++
		} else {
			run = 1
		}
		previous = dark
		if run == 5 {
			score += 3
		} else if run > 5 {
			score++
		}
	}
	return score
}

// SVG renders the symbol as a standalone SVG fragment, with the four-module
// quiet zone the standard requires. It is drawn as one path of squares so it
// stays crisp at any size and prints as vector rather than as a bitmap.
func (q *QR) SVG(pixels int, title string) string {
	const quiet = 4
	span := q.Size + quiet*2
	var path strings.Builder
	for y := 0; y < q.Size; y++ {
		for x := 0; x < q.Size; x++ {
			if q.Dark(x, y) {
				fmt.Fprintf(&path, "M%d %dh1v1h-1z", x+quiet, y+quiet)
			}
		}
	}
	var out strings.Builder
	fmt.Fprintf(&out, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d" role="img" aria-label="%s" shape-rendering="crispEdges">`,
		pixels, pixels, span, span, escapeXML(title))
	fmt.Fprintf(&out, `<rect width="%d" height="%d" fill="#ffffff"/>`, span, span)
	fmt.Fprintf(&out, `<path d="%s" fill="#000000"/>`, path.String())
	out.WriteString(`</svg>`)
	return out.String()
}

func escapeXML(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;")
	return r.Replace(s)
}
