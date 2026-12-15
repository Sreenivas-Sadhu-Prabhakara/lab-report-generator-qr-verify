package lab

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

// The QR encoder is the one part of this tool that is useless if it is merely
// plausible: a symbol that does not scan is a report nobody can verify. So it
// is checked three ways.
//
//  1. The codeword tables are cross-checked against the module geometry. The
//     block structure comes from the standard's tables and the geometry comes
//     from the pattern layout; they are independent, so if the two agree for
//     every version, both are right.
//  2. Every symbol the tests produce is read back by a decoder written here,
//     from the standard's rules, rather than by running the encoder backwards:
//     it reads the format information from the SECOND copy (the encoder is
//     then disagreeing with itself if the copies differ), rebuilds the
//     function-module map, un-masks, de-interleaves and parses.
//  3. Every block is checked as a Reed-Solomon codeword: all syndromes must be
//     zero. That tests the error-correction codewords against the definition of
//     the code rather than against the encoder that produced them.

// TestQRCodewordTablesMatchTheGeometry recomputes, for every supported version,
// how many modules are actually available for data, and checks the codeword
// table fills them exactly.
func TestQRCodewordTablesMatchTheGeometry(t *testing.T) {
	for version := 1; version <= 20; version++ {
		q := &QR{Version: version, Size: version*4 + 17}
		q.modules = make([]bool, q.Size*q.Size)
		function := q.drawFunctionPatterns()
		q.writeVersionInfo()

		free := 0
		for _, reserved := range function {
			if !reserved {
				free++
			}
		}
		blocks := qrBlockTable[version]
		want := blocks.totalCodewords()*8 + qrRemainderBits(version)
		if free != want {
			t.Errorf("version %d: %d data modules available but the codeword table wants %d (%d codewords plus %d remainder bits)",
				version, free, want, blocks.totalCodewords(), qrRemainderBits(version))
		}
	}
}

// TestQRStructuralPatterns checks the fixed furniture a scanner looks for first.
func TestQRStructuralPatterns(t *testing.T) {
	q, err := EncodeQR([]byte("https://lab.example/r/LAB-2026-00001?s=signature"))
	if err != nil {
		t.Fatal(err)
	}

	for _, corner := range [][2]int{{0, 0}, {q.Size - 7, 0}, {0, q.Size - 7}} {
		cx, cy := corner[0], corner[1]
		for dy := 0; dy < 7; dy++ {
			for dx := 0; dx < 7; dx++ {
				ring := dx == 0 || dx == 6 || dy == 0 || dy == 6
				core := dx >= 2 && dx <= 4 && dy >= 2 && dy <= 4
				if got := q.Dark(cx+dx, cy+dy); got != (ring || core) {
					t.Fatalf("finder at (%d,%d): module (%d,%d) = %v", cx, cy, dx, dy, got)
				}
			}
		}
	}

	for i := 8; i < q.Size-8; i++ {
		if q.Dark(i, 6) != (i%2 == 0) || q.Dark(6, i) != (i%2 == 0) {
			t.Fatalf("timing pattern breaks at %d", i)
		}
	}

	if !q.Dark(8, q.Size-8) {
		t.Error("the dark module is not set")
	}
}

// TestQRRoundTripsEveryVersionItSupports encodes payloads sized to land on each
// version in turn and reads every one of them back.
func TestQRRoundTripsEveryVersionItSupports(t *testing.T) {
	for version := 1; version <= 20; version++ {
		capacity := qrBlockTable[version].totalData() - 1 - qrCountBits(version)/8
		payload := make([]byte, capacity)
		for i := range payload {
			payload[i] = byte('A' + (i+version)%26)
		}

		q, err := EncodeQR(payload)
		if err != nil {
			t.Fatalf("version %d: %v", version, err)
		}
		if q.Version != version {
			t.Fatalf("a %d-byte payload chose version %d, want %d", len(payload), q.Version, version)
		}
		decoded, mask, err := decodeQR(q)
		if err != nil {
			t.Fatalf("version %d: could not read the symbol back: %v", version, err)
		}
		if mask != q.Mask {
			t.Errorf("version %d: the format information says mask %d, the encoder chose %d", version, mask, q.Mask)
		}
		if !bytes.Equal(decoded, payload) {
			t.Errorf("version %d: read back %d bytes, want %d", version, len(decoded), len(payload))
		}
	}
}

// TestQRRoundTripsRealVerificationURLs uses the payloads this tool actually
// produces, including the long-domain case.
func TestQRRoundTripsRealVerificationURLs(t *testing.T) {
	payloads := []string{
		"http://127.0.0.1:8080/r/LAB-2026-00001?s=" + strings.Repeat("A", 86),
		"https://reports.a-rather-long-diagnostic-centre-name.co.in/r/ARLDC-2026-01234?s=" + strings.Repeat("x", 86),
		"https://lab.ph/r/L-2026-00001?s=" + strings.Repeat("-", 86),
		"x",
	}
	for _, payload := range payloads {
		q, err := EncodeQR([]byte(payload))
		if err != nil {
			t.Fatalf("%q: %v", payload, err)
		}
		decoded, _, err := decodeQR(q)
		if err != nil {
			t.Fatalf("%q (version %d): %v", payload, q.Version, err)
		}
		if string(decoded) != payload {
			t.Errorf("read back %q, want %q", decoded, payload)
		}
	}
}

// TestQRRefusesWhatItCannotHold states the limit rather than producing a
// symbol that drops bytes.
func TestQRRefusesWhatItCannotHold(t *testing.T) {
	if _, err := EncodeQR(nil); err == nil {
		t.Error("an empty payload was encoded")
	}
	if _, err := EncodeQR(make([]byte, 667)); err == nil {
		t.Error("667 bytes was accepted; the level-M version-20 limit is 666")
	}
	if _, err := EncodeQR(make([]byte, 666)); err != nil {
		t.Errorf("666 bytes was refused: %v", err)
	}
}

// TestQRSVGIsWellFormedAndEscapes checks the rendering, including that a title
// cannot inject markup into the page the symbol is drawn on.
func TestQRSVGIsWellFormedAndEscapes(t *testing.T) {
	q, err := EncodeQR([]byte("https://lab.example/r/X?s=y"))
	if err != nil {
		t.Fatal(err)
	}
	svg := q.SVG(220, `verify "<script>alert(1)</script>"`)
	if !strings.HasPrefix(svg, "<svg ") || !strings.HasSuffix(svg, "</svg>") {
		t.Error("the SVG is not a single well-formed element")
	}
	if strings.Contains(svg, "<script") {
		t.Error("the title was not escaped")
	}
	if !strings.Contains(svg, fmt.Sprintf(`viewBox="0 0 %d %d"`, q.Size+8, q.Size+8)) {
		t.Error("the four-module quiet zone is missing from the viewBox")
	}
	if strings.Count(svg, "<path") != 1 {
		t.Error("the modules should be drawn as one path")
	}
}

// TestReedSolomonGenerator checks the generator polynomial against the one
// property that defines it: a^i must be a root for every i below its degree.
func TestReedSolomonGenerator(t *testing.T) {
	for _, degree := range []int{7, 10, 13, 15, 16, 17, 18, 20, 22, 24, 26, 28, 30} {
		g := rsGenerator(degree)
		if len(g) != degree+1 {
			t.Fatalf("generator of degree %d has %d coefficients", degree, len(g))
		}
		if g[0] != 1 {
			t.Errorf("degree %d: leading coefficient is %d, want 1", degree, g[0])
		}
		for i := 0; i < degree; i++ {
			if value := evalGF(g, gfExp[i]); value != 0 {
				t.Errorf("degree %d: a^%d is not a root (got %d)", degree, i, value)
			}
		}
	}
}

// ---------- a reader, written from the standard rather than from the encoder ----------

// decodeQR reads a symbol back: format information from its second copy, the
// function map rebuilt here, the mask undone, the blocks de-interleaved and
// syndrome-checked, and the byte-mode segment parsed.
func decodeQR(q *QR) ([]byte, int, error) {
	mask, err := readFormatInfo(q)
	if err != nil {
		return nil, 0, err
	}

	reserved := reservedMap(q.Version, q.Size)

	// Walk the zigzag, undoing the mask as each module is read.
	var bits []bool
	upward := true
	for right := q.Size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for i := 0; i < q.Size; i++ {
			y := i
			if upward {
				y = q.Size - 1 - i
			}
			for _, x := range [2]int{right, right - 1} {
				if reserved[y*q.Size+x] {
					continue
				}
				dark := q.Dark(x, y)
				if maskBit(mask, x, y) {
					dark = !dark
				}
				bits = append(bits, dark)
			}
		}
		upward = !upward
	}

	blocks := qrBlockTable[q.Version]
	stream := make([]byte, blocks.totalCodewords())
	for i := range stream {
		var b byte
		for j := 0; j < 8; j++ {
			if bits[i*8+j] {
				b |= 1 << uint(7-j)
			}
		}
		stream[i] = b
	}

	// De-interleave into blocks.
	counts := make([]int, 0, blocks.g1Blocks+blocks.g2Blocks)
	for i := 0; i < blocks.g1Blocks; i++ {
		counts = append(counts, blocks.g1Data)
	}
	for i := 0; i < blocks.g2Blocks; i++ {
		counts = append(counts, blocks.g2Data)
	}
	dataBlocks := make([][]byte, len(counts))
	maxData := blocks.g1Data
	if blocks.g2Data > maxData {
		maxData = blocks.g2Data
	}
	at := 0
	for i := 0; i < maxData; i++ {
		for b := range dataBlocks {
			if i < counts[b] {
				dataBlocks[b] = append(dataBlocks[b], stream[at])
				at++
			}
		}
	}
	ecBlocks := make([][]byte, len(counts))
	for i := 0; i < blocks.ecPerBlock; i++ {
		for b := range ecBlocks {
			ecBlocks[b] = append(ecBlocks[b], stream[at])
			at++
		}
	}
	if at != len(stream) {
		return nil, 0, fmt.Errorf("de-interleaving used %d of %d codewords", at, len(stream))
	}

	// Every block must be a valid Reed-Solomon codeword: zero syndromes.
	for i := range dataBlocks {
		codeword := append(append([]byte{}, dataBlocks[i]...), ecBlocks[i]...)
		for s := 0; s < blocks.ecPerBlock; s++ {
			if value := evalGF(codeword, gfExp[s]); value != 0 {
				return nil, 0, fmt.Errorf("block %d fails syndrome %d (got %d)", i, s, value)
			}
		}
	}

	// Parse the one segment the encoder writes.
	var payload []byte
	for _, block := range dataBlocks {
		payload = append(payload, block...)
	}
	reader := &bitReader{data: payload}
	mode, err := reader.read(4)
	if err != nil {
		return nil, 0, err
	}
	if mode != 0b0100 {
		return nil, 0, fmt.Errorf("mode indicator is %04b, want 0100 (byte mode)", mode)
	}
	length, err := reader.read(qrCountBits(q.Version))
	if err != nil {
		return nil, 0, err
	}
	out := make([]byte, 0, length)
	for i := 0; i < length; i++ {
		b, err := reader.read(8)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, byte(b))
	}
	return out, mask, nil
}

// readFormatInfo reads the SECOND copy of the format information, checks its
// BCH code and returns the mask.
func readFormatInfo(q *QR) (int, error) {
	format := 0
	for i := 0; i <= 7; i++ {
		if q.Dark(q.Size-1-i, 8) {
			format |= 1 << uint(i)
		}
	}
	for i := 8; i <= 14; i++ {
		if q.Dark(8, q.Size-15+i) {
			format |= 1 << uint(i)
		}
	}
	unmasked := format ^ 0x5412

	// The 15 bits must be a multiple of the BCH generator 0x537.
	remainder := unmasked
	for i := 14; i >= 10; i-- {
		if remainder&(1<<uint(i)) != 0 {
			remainder ^= 0x537 << uint(i-10)
		}
	}
	if remainder != 0 {
		return 0, fmt.Errorf("the format information fails its BCH check")
	}
	data := unmasked >> 10
	if ec := data >> 3; ec != qrECLevelMBits {
		return 0, fmt.Errorf("error-correction level bits are %02b, want %02b", ec, qrECLevelMBits)
	}
	return data & 7, nil
}

// reservedMap rebuilds the map of modules that carry no data, from the layout
// rules rather than from the encoder.
func reservedMap(version, size int) []bool {
	reserved := make([]bool, size*size)
	mark := func(x, y int) {
		if x >= 0 && y >= 0 && x < size && y < size {
			reserved[y*size+x] = true
		}
	}
	for _, corner := range [][2]int{{0, 0}, {size - 7, 0}, {0, size - 7}} {
		for dy := -1; dy <= 7; dy++ {
			for dx := -1; dx <= 7; dx++ {
				mark(corner[0]+dx, corner[1]+dy)
			}
		}
	}
	for i := 0; i < size; i++ {
		mark(i, 6)
		mark(6, i)
	}
	centres := qrAlignment[version]
	for _, cy := range centres {
		for _, cx := range centres {
			if (cx <= 8 && cy <= 8) || (cx <= 8 && cy >= size-9) || (cx >= size-9 && cy <= 8) {
				continue
			}
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					mark(cx+dx, cy+dy)
				}
			}
		}
	}
	for i := 0; i < 9; i++ {
		mark(i, 8)
		mark(8, i)
	}
	for i := 0; i < 8; i++ {
		mark(size-1-i, 8)
		mark(8, size-1-i)
	}
	if version >= 7 {
		for i := 0; i < 6; i++ {
			for j := 0; j < 3; j++ {
				mark(size-11+j, i)
				mark(i, size-11+j)
			}
		}
	}
	return reserved
}

type bitReader struct {
	data []byte
	at   int
}

func (r *bitReader) read(width int) (int, error) {
	value := 0
	for i := 0; i < width; i++ {
		if r.at >= len(r.data)*8 {
			return 0, fmt.Errorf("ran off the end of the data")
		}
		if r.data[r.at/8]&(1<<uint(7-r.at%8)) != 0 {
			value |= 1 << uint(width-1-i)
		}
		r.at++
	}
	return value, nil
}

// evalGF evaluates a polynomial, highest power first, at x in GF(256).
func evalGF(poly []byte, x byte) byte {
	var result byte
	for _, coefficient := range poly {
		result = gfMul(result, x) ^ coefficient
	}
	return result
}
