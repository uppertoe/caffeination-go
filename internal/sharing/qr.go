package sharing

// This file ports the QR Code encoder of the Python library segno
// (segno/encoder.py, segno/utils.py matrix_to_lines and the path writer in
// segno/writers.py write_svg) so that a join URL gives exactly the matrix and
// SVG path the Python app gives. It covers what the app needs: QR Code
// versions 1 to 40, a single byte-mode segment in ISO-8859-1, no ECI, no
// Structured Append, error level M boosted as segno boosts it, and automatic
// mask selection with segno's own penalty scoring. The port is literal,
// quirks included, and tools/parity/gen_qr_cases.py records the cases that
// qr_test.go checks it against.

import (
	"errors"
	"strconv"
	"strings"
)

// QR is a QR code's modules: Modules[row][col] is true for a dark module, without the quiet zone.
type QR struct {
	Modules [][]bool
}

// Size is the number of modules along one side.
func (q QR) Size() int { return len(q.Modules) }

// segno's error level constants.
const (
	errorLevelM = 0
	errorLevelL = 1
	errorLevelH = 2
	errorLevelQ = 3
)

type ecBlock struct {
	numBlocks, numTotal, numData int
}

// EncodeQR encodes text as segno.make(text, error="m") does.
//
// It accepts only text that segno would encode as a single byte-mode segment
// in a normal QR Code: ASCII that is neither all digits nor all alphanumeric
// (in the QR sense), and too long for a Micro QR Code.
func EncodeQR(text string) (QR, error) {
	data := []byte(text)
	if len(data) == 0 {
		return QR{}, errors.New("qr: empty text")
	}
	for _, b := range data {
		if b >= 0x80 {
			return QR{}, errors.New("qr: text is not ASCII")
		}
	}
	if isDigits(data) || isAlphanumeric(data) {
		return QR{}, errors.New("qr: text would not be encoded in byte mode")
	}
	// segno tries Micro QR Codes first. Byte mode in M4 costs a 3-bit mode
	// indicator and a 5-bit character count, and M4 holds more than M3.
	if 3+5+8*len(data) <= microM4CapacityM {
		return QR{}, errors.New("qr: text is short enough for a Micro QR Code")
	}

	bitLength := func(version int) int {
		return 4 + byteCharCountBits[versionRange(version)] + 8*len(data)
	}
	version := 0
	for v := 1; v <= 40; v++ {
		if symbolCapacity[v][errorLevelM] >= bitLength(v) {
			version = v
			break
		}
	}
	if version == 0 {
		return QR{}, errors.New("qr: data too large")
	}
	errLevel := boostErrorLevel(version, errorLevelM, bitLength(version))

	// Data bit stream.
	var buff []uint8
	buff = appendBits(buff, modeByte, 4)
	buff = appendBits(buff, len(data), byteCharCountBits[versionRange(version)])
	for _, b := range data {
		buff = appendBits(buff, int(b), 8)
	}
	capacity := symbolCapacity[version][errLevel]
	// write_terminator
	buff = appendZeros(buff, min(capacity-len(buff), terminatorLength))
	// write_padding_bits: always adds 8 - (len % 8) bits, a whole byte when aligned.
	buff = appendZeros(buff, 8-(len(buff)%8))
	// write_pad_codewords
	padCodewords := [2][8]uint8{{1, 1, 1, 0, 1, 1, 0, 0}, {0, 0, 0, 1, 0, 0, 0, 1}}
	length := len(buff)
	for i := 0; i < capacity/8-length/8; i++ {
		buff = append(buff, padCodewords[i%2][:]...)
	}

	final := makeFinalMessage(version, errLevel, buff)

	size := version*4 + 17
	matrix := makeMatrix(size)
	addFinderPatterns(matrix)
	addAlignmentPatterns(matrix)
	addCodewords(matrix, final)
	mask, matrix := findAndApplyBestMask(matrix)
	addFormatInfo(matrix, errLevel, mask)
	addVersionInfo(matrix, version)

	modules := make([][]bool, size)
	for i, row := range matrix {
		modules[i] = make([]bool, size)
		for j, v := range row {
			modules[i][j] = v != 0
		}
	}
	return QR{Modules: modules}, nil
}

func isDigits(data []byte) bool {
	for _, b := range data {
		if b < '0' || b > '9' {
			return false
		}
	}
	return len(data) > 0
}

func isAlphanumeric(data []byte) bool {
	const chars = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ $%*+-./:"
	for _, b := range data {
		if strings.IndexByte(chars, b) < 0 {
			return false
		}
	}
	return len(data) > 0
}

func versionRange(version int) int {
	switch {
	case version < 10:
		return 1
	case version < 27:
		return 2
	default:
		return 3
	}
}

// boostErrorLevel is segno's boost_error_level for a single segment.
func boostErrorLevel(version, errLevel, dataLength int) int {
	if errLevel == errorLevelH {
		return errLevel
	}
	levels := []int{errorLevelL, errorLevelM, errorLevelQ, errorLevelH}
	start := 0
	for i, l := range levels {
		if l == errLevel {
			start = i + 1
		}
	}
	for _, l := range levels[start:] {
		if symbolCapacity[version][l] >= dataLength {
			errLevel = l
		} else {
			break
		}
	}
	return errLevel
}

func appendBits(buff []uint8, val, length int) []uint8 {
	for i := length - 1; i >= 0; i-- {
		buff = append(buff, uint8((val>>i)&1))
	}
	return buff
}

func appendZeros(buff []uint8, n int) []uint8 {
	for ; n > 0; n-- {
		buff = append(buff, 0)
	}
	return buff
}

// makeFinalMessage is segno's make_final_message and make_blocks.
func makeFinalMessage(version, errLevel int, buff []uint8) []uint8 {
	// Buffer.toints: groups of 8 bits, the last padded with zeros.
	codewords := make([]int, 0, (len(buff)+7)/8)
	for i := 0; i < len(buff); i += 8 {
		v := 0
		for k := 0; k < 8; k++ {
			v <<= 1
			if i+k < len(buff) {
				v |= int(buff[i+k])
			}
		}
		codewords = append(codewords, v)
	}
	next := 0
	var dataBlocks, errorBlocks [][]int
	for _, info := range ecc[version][errLevel] {
		numErrorWords := info.numTotal - info.numData
		gen := genPoly[numErrorWords]
		for i := 0; i < info.numBlocks; i++ {
			// islice(codewords, num_data) consumes the generator in order.
			end := min(next+info.numData, len(codewords))
			block := append([]int(nil), codewords[next:end]...)
			next = end
			dataBlocks = append(dataBlocks, block)
			lenData := len(block)
			errorBlock := make([]int, lenData+numErrorWords)
			copy(errorBlock, block)
			for k := 0; k < lenData; k++ {
				coef := errorBlock[k]
				if coef != 0 {
					lcoef := galoisLog[coef]
					for n := 0; n < numErrorWords; n++ {
						errorBlock[k+n+1] ^= galoisExp[lcoef+gen[n]]
					}
				}
			}
			errorBlocks = append(errorBlocks, errorBlock[lenData:])
		}
	}
	var res []uint8
	interleave := func(blocks [][]int) {
		longest := 0
		for _, b := range blocks {
			longest = max(longest, len(b))
		}
		for k := 0; k < longest; k++ {
			for _, b := range blocks {
				if k < len(b) {
					res = appendBits(res, b[k], 8)
				}
			}
		}
	}
	interleave(dataBlocks)
	interleave(errorBlocks)
	remainder := 0
	switch {
	case version >= 2 && version <= 6:
		remainder = 7
	case (version >= 14 && version <= 20) || (version >= 28 && version <= 34):
		remainder = 3
	case version >= 21 && version <= 27:
		remainder = 4
	}
	return appendZeros(res, remainder)
}

// at returns the row Python's matrix[i] would, so negative indices count from the end.
func at(m [][]uint8, i int) []uint8 {
	if i < 0 {
		i += len(m)
	}
	return m[i]
}

// set assigns row[j] with Python's negative indexing.
func set(row []uint8, j int, v uint8) {
	if j < 0 {
		j += len(row)
	}
	row[j] = v
}

// makeMatrix is segno's make_matrix for a QR Code: every module 0x2, the
// format and version areas reserved as 0x0, and the timing pattern added.
func makeMatrix(size int) [][]uint8 {
	m := make([][]uint8, size)
	for i := range m {
		m[i] = make([]uint8, size)
		for j := range m[i] {
			m[i][j] = 0x2
		}
	}
	if size > 41 {
		for i := 0; i < 6; i++ {
			row := m[i]
			set(row, -11, 0)
			set(row, -10, 0)
			set(row, -9, 0)
			at(m, -11)[i] = 0
			at(m, -10)[i] = 0
			at(m, -9)[i] = 0
		}
	}
	rowEight := m[8]
	for i := 0; i < 9; i++ {
		m[i][8] = 0
		rowEight[i] = 0
		at(m, -i)[8] = 0 // matrix[-0] is row 0
		set(rowEight, -i, 0)
	}
	// add_timing_pattern
	col := m[6]
	bit := uint8(1)
	for i := 8; i < size-8; i++ {
		m[i][6] = bit
		col[i] = bit
		bit ^= 1
	}
	return m
}

var finderPattern = [9][9]uint8{
	{0, 0, 0, 0, 0, 0, 0, 0, 0},
	{0, 1, 1, 1, 1, 1, 1, 1, 0},
	{0, 1, 0, 0, 0, 0, 0, 1, 0},
	{0, 1, 0, 1, 1, 1, 0, 1, 0},
	{0, 1, 0, 1, 1, 1, 0, 1, 0},
	{0, 1, 0, 1, 1, 1, 0, 1, 0},
	{0, 1, 0, 0, 0, 0, 0, 1, 0},
	{0, 1, 1, 1, 1, 1, 1, 1, 0},
	{0, 0, 0, 0, 0, 0, 0, 0, 0},
}

func addFinderPatterns(m [][]uint8) {
	corners := [3][2]int{{0, 0}, {0, len(m) - 8}, {-8, 0}}
	for _, c := range corners {
		i, j := c[0], c[1]
		offset := 0
		if i == 0 {
			offset = 1
		}
		sepoffset := 0
		if j == 0 {
			sepoffset = 1
		}
		for r := 0; r < 8; r++ {
			copy(at(m, i+r)[j:j+8], finderPattern[offset+r][sepoffset:sepoffset+8])
		}
	}
}

func addAlignmentPatterns(m [][]uint8) {
	version := (len(m) - 17) / 4
	if version < 2 {
		return
	}
	pattern := [5][5]uint8{
		{1, 1, 1, 1, 1},
		{1, 0, 0, 0, 1},
		{1, 0, 1, 0, 1},
		{1, 0, 0, 0, 1},
		{1, 1, 1, 1, 1},
	}
	positions := alignmentPos[version-2]
	minPos, maxPos := positions[0], positions[len(positions)-1]
	for _, x := range positions {
		for _, y := range positions {
			if (x == minPos && y == minPos) || (x == minPos && y == maxPos) || (x == maxPos && y == minPos) {
				continue
			}
			i, j := x-2, y-2
			for r := 0; r < 5; r++ {
				copy(m[i+r][j:j+5], pattern[r][:])
			}
		}
	}
}

func addCodewords(m [][]uint8, codewords []uint8) {
	size := len(m)
	idx := 0
	for right := size - 1; right > 0; right -= 2 {
		r := right
		if r <= 6 {
			r--
		}
		for vertical := 0; vertical < size; vertical++ {
			for z := 0; z < 2; z++ {
				j := r - z
				upwards := (r & 2) == 0
				upwards = upwards != (j < 6)
				i := vertical
				if upwards {
					i = size - 1 - vertical
				}
				row := m[i]
				if row[j] == 0x2 && idx < len(codewords) {
					row[j] = codewords[idx]
					idx++
				}
			}
		}
	}
	if idx != len(codewords) {
		panic("qr: internal error adding codewords to the matrix")
	}
}

var maskFunctions = [8]func(i, j int) bool{
	func(i, j int) bool { return (i+j)&1 == 0 },
	func(i, j int) bool { return i&1 == 0 },
	func(i, j int) bool { return j%3 == 0 },
	func(i, j int) bool { return (i+j)%3 == 0 },
	func(i, j int) bool { return (i/2+j/3)&1 == 0 },
	func(i, j int) bool { t := i * j; return (t&1)+(t%3) == 0 },
	func(i, j int) bool { t := i * j; return ((t&1)+(t%3))&1 == 0 },
	func(i, j int) bool { return (((i+j)&1)+(i*j)%3)&1 == 0 },
}

// findAndApplyBestMask tries every mask and keeps the first with the lowest score.
func findAndApplyBestMask(m [][]uint8) (int, [][]uint8) {
	size := len(m)
	fn := makeMatrix(size)
	addFinderPatterns(fn)
	addAlignmentPatterns(fn)
	at(fn, -8)[8] = 0x1
	bestScore := int(^uint(0) >> 1)
	bestPattern := 0
	var bestMatrix [][]uint8
	for maskNumber, pattern := range maskFunctions {
		c := make([][]uint8, size)
		for i := range m {
			c[i] = append([]uint8(nil), m[i]...)
		}
		for i := 0; i < size; i++ {
			for j := 0; j < size; j++ {
				if fn[i][j] > 0x1 && pattern(i, j) {
					c[i][j] ^= 1
				}
			}
		}
		score := evaluateMask(c)
		if score < bestScore {
			bestScore = score
			bestPattern = maskNumber
			bestMatrix = c
		}
	}
	return bestPattern, bestMatrix
}

var n3Pattern = []uint8{1, 0, 1, 1, 1, 0, 1}

// findPattern is bytearray.find(n3Pattern, start).
func findPattern(seq []uint8, start int) int {
	for idx := max(start, 0); idx+len(n3Pattern) <= len(seq); idx++ {
		match := true
		for k, b := range n3Pattern {
			if seq[idx+k] != b {
				match = false
				break
			}
		}
		if match {
			return idx
		}
	}
	return -1
}

func anyNonZero(seq []uint8, from, to int) bool {
	for k := from; k < to && k < len(seq); k++ {
		if seq[k] != 0 {
			return true
		}
	}
	return false
}

// evaluateMask is the sum of segno's mask_scores (N1, N2, N3, N4).
func evaluateMask(m [][]uint8) int {
	qrSize := len(m)
	n3Occurrences := func(seq []uint8) int {
		count := 0
		idx := findPattern(seq, 0)
		for idx != -1 {
			offset := idx + 7
			if idx == 0 || idx == qrSize-7 ||
				!anyNonZero(seq, max(idx-4, 0), min(idx, qrSize)) ||
				!anyNonZero(seq, max(offset, 0), min(offset+4, qrSize)) {
				count += 40
			} else {
				offset = idx + 4
			}
			idx = findPattern(seq, offset)
		}
		return count
	}
	scoreN1, scoreN2, scoreN3 := 0, 0, 0
	dark := 0
	var lastRow []uint8
	n3Column := make([]uint8, qrSize)
	for i := 0; i < qrSize; i++ {
		row := m[i]
		rowPrev, colPrev := -1, -1
		n1Row, n1Col := 0, 0
		for j := 0; j < qrSize; j++ {
			rowCur := int(row[j])
			colCur := int(m[j][i])
			n3Column[j] = m[j][i]
			dark += rowCur
			if rowCur == rowPrev {
				n1Row++
			} else {
				if n1Row >= 5 {
					scoreN1 += n1Row - 2
				}
				n1Row = 1
			}
			if colCur == colPrev {
				n1Col++
			} else {
				if n1Col >= 5 {
					scoreN1 += n1Col - 2
				}
				n1Col = 1
			}
			if lastRow != nil && j > 0 && rowCur == rowPrev && rowPrev == int(lastRow[j]) && int(lastRow[j]) == int(lastRow[j-1]) {
				scoreN2 += 3
			}
			rowPrev = rowCur
			colPrev = colCur
		}
		lastRow = row
		scoreN3 += n3Occurrences(row)
		scoreN3 += n3Occurrences(n3Column)
		if n1Row >= 5 {
			scoreN1 += n1Row - 2
		}
		if n1Col >= 5 {
			scoreN1 += n1Col - 2
		}
	}
	percent := float64(dark) / float64(qrSize*qrSize)
	diff := percent*100 - 50
	if diff < 0 {
		diff = -diff
	}
	scoreN4 := 10 * int(diff/5)
	return scoreN1 + scoreN2 + scoreN3 + scoreN4
}

func addFormatInfo(m [][]uint8, errLevel, mask int) {
	fmtIdx := mask
	switch errLevel {
	case errorLevelL:
		fmtIdx += 0x08
	case errorLevelH:
		fmtIdx += 0x10
	case errorLevelQ:
		fmtIdx += 0x18
	}
	info := formatInfo[fmtIdx]
	voffset, hoffset := 0, 0
	rowEight := m[8]
	for i := 0; i < 8; i++ {
		vbit := uint8((info >> i) & 1)
		hbit := uint8((info >> (14 - i)) & 1)
		if i == 6 {
			voffset++
			hoffset = 1
		}
		m[i+voffset][8] = vbit
		rowEight[i+hoffset] = hbit
		set(rowEight, -1-i, vbit)
		at(m, -1-i)[8] = hbit
	}
	at(m, -8)[8] = 0x1
}

func addVersionInfo(m [][]uint8, version int) {
	if version < 7 {
		return
	}
	info := versionInfo[version-7]
	for i := 0; i < 6; i++ {
		bit1 := uint8((info >> (i * 3)) & 1)
		bit2 := uint8((info >> (i*3 + 1)) & 1)
		bit3 := uint8((info >> (i*3 + 2)) & 1)
		at(m, -11)[i] = bit1
		at(m, -10)[i] = bit2
		at(m, -9)[i] = bit3
		row := m[i]
		set(row, -11, bit1)
		set(row, -10, bit2)
		set(row, -9, bit3)
	}
}

// SVGPath is the d attribute of segno's dark path for a border of `border` modules
// (segno's matrix_to_lines plus the relative path writer in write_svg): "M2 2.5h7m2 0h1...".
func (q QR) SVGPath(border int) string {
	var sb strings.Builder
	// matrix_to_lines(matrix, border, border + .5)
	x := border
	y := float64(border) + 0.5 - 1
	lastBit := true
	prevX, prevY := 0, 0.0
	n := 0
	emit := func(x1, x2 int, y1 float64) {
		if n > 0 {
			sb.WriteByte('m')
		} else {
			sb.WriteByte('M')
		}
		n++
		sb.WriteString(strconv.Itoa(x1 - prevX))
		sb.WriteByte(' ')
		dy := y1 - prevY
		if dy == float64(int(dy)) {
			sb.WriteString(strconv.Itoa(int(dy)))
		} else {
			sb.WriteString(strconv.FormatFloat(dy, 'f', -1, 64))
		}
		sb.WriteByte('h')
		sb.WriteString(strconv.Itoa(x2 - x1))
		prevX, prevY = x2, y1
	}
	for _, row := range q.Modules {
		x1, x2 := x, x
		y++
		for _, bit := range row {
			if lastBit != bit && !bit {
				emit(x1, x2, y)
				x1 = x2
			}
			x2++
			if !bit {
				x1++
			}
			lastBit = bit
		}
		if lastBit {
			emit(x1, x2, y)
			lastBit = false
		}
	}
	return sb.String()
}

// The tables below are printed from segno.consts by
// tools/parity/gen_qr_cases.py --tables; regenerate them rather than edit them.
// symbolCapacity[version][error] is the data capacity in bits (version 0 unused).
var symbolCapacity = [41][4]int{
	{},
	{128, 152, 72, 104},
	{224, 272, 128, 176},
	{352, 440, 208, 272},
	{512, 640, 288, 384},
	{688, 864, 368, 496},
	{864, 1088, 480, 608},
	{992, 1248, 528, 704},
	{1232, 1552, 688, 880},
	{1456, 1856, 800, 1056},
	{1728, 2192, 976, 1232},
	{2032, 2592, 1120, 1440},
	{2320, 2960, 1264, 1648},
	{2672, 3424, 1440, 1952},
	{2920, 3688, 1576, 2088},
	{3320, 4184, 1784, 2360},
	{3624, 4712, 2024, 2600},
	{4056, 5176, 2264, 2936},
	{4504, 5768, 2504, 3176},
	{5016, 6360, 2728, 3560},
	{5352, 6888, 3080, 3880},
	{5712, 7456, 3248, 4096},
	{6256, 8048, 3536, 4544},
	{6880, 8752, 3712, 4912},
	{7312, 9392, 4112, 5312},
	{8000, 10208, 4304, 5744},
	{8496, 10960, 4768, 6032},
	{9024, 11744, 5024, 6464},
	{9544, 12248, 5288, 6968},
	{10136, 13048, 5608, 7288},
	{10984, 13880, 5960, 7880},
	{11640, 14744, 6344, 8264},
	{12328, 15640, 6760, 8920},
	{13048, 16568, 7208, 9368},
	{13800, 17528, 7688, 9848},
	{14496, 18448, 7888, 10288},
	{15312, 19472, 8432, 10832},
	{15936, 20528, 8768, 11408},
	{16816, 21616, 9136, 12016},
	{17728, 22496, 9776, 12656},
	{18672, 23648, 10208, 13328},
}

// microM4CapacityM is SYMBOL_CAPACITY[VERSION_M4][ERROR_LEVEL_M].
const microM4CapacityM = 112

// ecc[version][error] lists the block groups (num_blocks, num_total, num_data).
var ecc = [41][4][]ecBlock{
	{},
	{{{1, 26, 16}}, {{1, 26, 19}}, {{1, 26, 9}}, {{1, 26, 13}}},
	{{{1, 44, 28}}, {{1, 44, 34}}, {{1, 44, 16}}, {{1, 44, 22}}},
	{{{1, 70, 44}}, {{1, 70, 55}}, {{2, 35, 13}}, {{2, 35, 17}}},
	{{{2, 50, 32}}, {{1, 100, 80}}, {{4, 25, 9}}, {{2, 50, 24}}},
	{{{2, 67, 43}}, {{1, 134, 108}}, {{2, 33, 11}, {2, 34, 12}}, {{2, 33, 15}, {2, 34, 16}}},
	{{{4, 43, 27}}, {{2, 86, 68}}, {{4, 43, 15}}, {{4, 43, 19}}},
	{{{4, 49, 31}}, {{2, 98, 78}}, {{4, 39, 13}, {1, 40, 14}}, {{2, 32, 14}, {4, 33, 15}}},
	{{{2, 60, 38}, {2, 61, 39}}, {{2, 121, 97}}, {{4, 40, 14}, {2, 41, 15}}, {{4, 40, 18}, {2, 41, 19}}},
	{{{3, 58, 36}, {2, 59, 37}}, {{2, 146, 116}}, {{4, 36, 12}, {4, 37, 13}}, {{4, 36, 16}, {4, 37, 17}}},
	{{{4, 69, 43}, {1, 70, 44}}, {{2, 86, 68}, {2, 87, 69}}, {{6, 43, 15}, {2, 44, 16}}, {{6, 43, 19}, {2, 44, 20}}},
	{{{1, 80, 50}, {4, 81, 51}}, {{4, 101, 81}}, {{3, 36, 12}, {8, 37, 13}}, {{4, 50, 22}, {4, 51, 23}}},
	{{{6, 58, 36}, {2, 59, 37}}, {{2, 116, 92}, {2, 117, 93}}, {{7, 42, 14}, {4, 43, 15}}, {{4, 46, 20}, {6, 47, 21}}},
	{{{8, 59, 37}, {1, 60, 38}}, {{4, 133, 107}}, {{12, 33, 11}, {4, 34, 12}}, {{8, 44, 20}, {4, 45, 21}}},
	{{{4, 64, 40}, {5, 65, 41}}, {{3, 145, 115}, {1, 146, 116}}, {{11, 36, 12}, {5, 37, 13}}, {{11, 36, 16}, {5, 37, 17}}},
	{{{5, 65, 41}, {5, 66, 42}}, {{5, 109, 87}, {1, 110, 88}}, {{11, 36, 12}, {7, 37, 13}}, {{5, 54, 24}, {7, 55, 25}}},
	{{{7, 73, 45}, {3, 74, 46}}, {{5, 122, 98}, {1, 123, 99}}, {{3, 45, 15}, {13, 46, 16}}, {{15, 43, 19}, {2, 44, 20}}},
	{{{10, 74, 46}, {1, 75, 47}}, {{1, 135, 107}, {5, 136, 108}}, {{2, 42, 14}, {17, 43, 15}}, {{1, 50, 22}, {15, 51, 23}}},
	{{{9, 69, 43}, {4, 70, 44}}, {{5, 150, 120}, {1, 151, 121}}, {{2, 42, 14}, {19, 43, 15}}, {{17, 50, 22}, {1, 51, 23}}},
	{{{3, 70, 44}, {11, 71, 45}}, {{3, 141, 113}, {4, 142, 114}}, {{9, 39, 13}, {16, 40, 14}}, {{17, 47, 21}, {4, 48, 22}}},
	{{{3, 67, 41}, {13, 68, 42}}, {{3, 135, 107}, {5, 136, 108}}, {{15, 43, 15}, {10, 44, 16}}, {{15, 54, 24}, {5, 55, 25}}},
	{{{17, 68, 42}}, {{4, 144, 116}, {4, 145, 117}}, {{19, 46, 16}, {6, 47, 17}}, {{17, 50, 22}, {6, 51, 23}}},
	{{{17, 74, 46}}, {{2, 139, 111}, {7, 140, 112}}, {{34, 37, 13}}, {{7, 54, 24}, {16, 55, 25}}},
	{{{4, 75, 47}, {14, 76, 48}}, {{4, 151, 121}, {5, 152, 122}}, {{16, 45, 15}, {14, 46, 16}}, {{11, 54, 24}, {14, 55, 25}}},
	{{{6, 73, 45}, {14, 74, 46}}, {{6, 147, 117}, {4, 148, 118}}, {{30, 46, 16}, {2, 47, 17}}, {{11, 54, 24}, {16, 55, 25}}},
	{{{8, 75, 47}, {13, 76, 48}}, {{8, 132, 106}, {4, 133, 107}}, {{22, 45, 15}, {13, 46, 16}}, {{7, 54, 24}, {22, 55, 25}}},
	{{{19, 74, 46}, {4, 75, 47}}, {{10, 142, 114}, {2, 143, 115}}, {{33, 46, 16}, {4, 47, 17}}, {{28, 50, 22}, {6, 51, 23}}},
	{{{22, 73, 45}, {3, 74, 46}}, {{8, 152, 122}, {4, 153, 123}}, {{12, 45, 15}, {28, 46, 16}}, {{8, 53, 23}, {26, 54, 24}}},
	{{{3, 73, 45}, {23, 74, 46}}, {{3, 147, 117}, {10, 148, 118}}, {{11, 45, 15}, {31, 46, 16}}, {{4, 54, 24}, {31, 55, 25}}},
	{{{21, 73, 45}, {7, 74, 46}}, {{7, 146, 116}, {7, 147, 117}}, {{19, 45, 15}, {26, 46, 16}}, {{1, 53, 23}, {37, 54, 24}}},
	{{{19, 75, 47}, {10, 76, 48}}, {{5, 145, 115}, {10, 146, 116}}, {{23, 45, 15}, {25, 46, 16}}, {{15, 54, 24}, {25, 55, 25}}},
	{{{2, 74, 46}, {29, 75, 47}}, {{13, 145, 115}, {3, 146, 116}}, {{23, 45, 15}, {28, 46, 16}}, {{42, 54, 24}, {1, 55, 25}}},
	{{{10, 74, 46}, {23, 75, 47}}, {{17, 145, 115}}, {{19, 45, 15}, {35, 46, 16}}, {{10, 54, 24}, {35, 55, 25}}},
	{{{14, 74, 46}, {21, 75, 47}}, {{17, 145, 115}, {1, 146, 116}}, {{11, 45, 15}, {46, 46, 16}}, {{29, 54, 24}, {19, 55, 25}}},
	{{{14, 74, 46}, {23, 75, 47}}, {{13, 145, 115}, {6, 146, 116}}, {{59, 46, 16}, {1, 47, 17}}, {{44, 54, 24}, {7, 55, 25}}},
	{{{12, 75, 47}, {26, 76, 48}}, {{12, 151, 121}, {7, 152, 122}}, {{22, 45, 15}, {41, 46, 16}}, {{39, 54, 24}, {14, 55, 25}}},
	{{{6, 75, 47}, {34, 76, 48}}, {{6, 151, 121}, {14, 152, 122}}, {{2, 45, 15}, {64, 46, 16}}, {{46, 54, 24}, {10, 55, 25}}},
	{{{29, 74, 46}, {14, 75, 47}}, {{17, 152, 122}, {4, 153, 123}}, {{24, 45, 15}, {46, 46, 16}}, {{49, 54, 24}, {10, 55, 25}}},
	{{{13, 74, 46}, {32, 75, 47}}, {{4, 152, 122}, {18, 153, 123}}, {{42, 45, 15}, {32, 46, 16}}, {{48, 54, 24}, {14, 55, 25}}},
	{{{40, 75, 47}, {7, 76, 48}}, {{20, 147, 117}, {4, 148, 118}}, {{10, 45, 15}, {67, 46, 16}}, {{43, 54, 24}, {22, 55, 25}}},
	{{{18, 75, 47}, {31, 76, 48}}, {{19, 148, 118}, {6, 149, 119}}, {{20, 45, 15}, {61, 46, 16}}, {{34, 54, 24}, {34, 55, 25}}},
}

// genPoly[n] is the generator polynomial for n error correction codewords.
var genPoly = map[int][]int{
	2:  {25, 1},
	5:  {113, 164, 166, 119, 10},
	6:  {166, 0, 134, 5, 176, 15},
	7:  {87, 229, 146, 149, 238, 102, 21},
	8:  {175, 238, 208, 249, 215, 252, 196, 28},
	10: {251, 67, 46, 61, 118, 70, 64, 94, 32, 45},
	13: {74, 152, 176, 100, 86, 100, 106, 104, 130, 218, 206, 140, 78},
	14: {199, 249, 155, 48, 190, 124, 218, 137, 216, 87, 207, 59, 22, 91},
	15: {8, 183, 61, 91, 202, 37, 51, 58, 58, 237, 140, 124, 5, 99, 105},
	16: {120, 104, 107, 109, 102, 161, 76, 3, 91, 191, 147, 169, 182, 194, 225, 120},
	17: {43, 139, 206, 78, 43, 239, 123, 206, 214, 147, 24, 99, 150, 39, 243, 163, 136},
	18: {215, 234, 158, 94, 184, 97, 118, 170, 79, 187, 152, 148, 252, 179, 5, 98, 96, 153},
	20: {17, 60, 79, 50, 61, 163, 26, 187, 202, 180, 221, 225, 83, 239, 156, 164, 212, 212, 188, 190},
	22: {210, 171, 247, 242, 93, 230, 14, 109, 221, 53, 200, 74, 8, 172, 98, 80, 219, 134, 160, 105, 165, 231},
	24: {229, 121, 135, 48, 211, 117, 251, 126, 159, 180, 169, 152, 192, 226, 228, 218, 111, 0, 117, 232, 87, 96, 227, 21},
	26: {173, 125, 158, 2, 103, 182, 118, 17, 145, 201, 111, 28, 165, 53, 161, 21, 245, 142, 13, 102, 48, 227, 153, 145, 218, 70},
	28: {168, 223, 200, 104, 224, 234, 108, 180, 110, 190, 195, 147, 205, 27, 232, 201, 21, 43, 245, 87, 42, 195, 212, 119, 242, 37, 9, 123},
	30: {41, 173, 145, 152, 216, 31, 179, 182, 50, 48, 110, 86, 239, 96, 222, 125, 42, 173, 226, 193, 224, 130, 156, 37, 251, 216, 238, 40, 192, 180},
}

var galoisLog = [256]int{
	0, 0, 1, 25, 2, 50, 26, 198, 3, 223, 51, 238, 27, 104, 199, 75,
	4, 100, 224, 14, 52, 141, 239, 129, 28, 193, 105, 248, 200, 8, 76, 113,
	5, 138, 101, 47, 225, 36, 15, 33, 53, 147, 142, 218, 240, 18, 130, 69,
	29, 181, 194, 125, 106, 39, 249, 185, 201, 154, 9, 120, 77, 228, 114, 166,
	6, 191, 139, 98, 102, 221, 48, 253, 226, 152, 37, 179, 16, 145, 34, 136,
	54, 208, 148, 206, 143, 150, 219, 189, 241, 210, 19, 92, 131, 56, 70, 64,
	30, 66, 182, 163, 195, 72, 126, 110, 107, 58, 40, 84, 250, 133, 186, 61,
	202, 94, 155, 159, 10, 21, 121, 43, 78, 212, 229, 172, 115, 243, 167, 87,
	7, 112, 192, 247, 140, 128, 99, 13, 103, 74, 222, 237, 49, 197, 254, 24,
	227, 165, 153, 119, 38, 184, 180, 124, 17, 68, 146, 217, 35, 32, 137, 46,
	55, 63, 209, 91, 149, 188, 207, 205, 144, 135, 151, 178, 220, 252, 190, 97,
	242, 86, 211, 171, 20, 42, 93, 158, 132, 60, 57, 83, 71, 109, 65, 162,
	31, 45, 67, 216, 183, 123, 164, 118, 196, 23, 73, 236, 127, 12, 111, 246,
	108, 161, 59, 82, 41, 157, 85, 170, 251, 96, 134, 177, 187, 204, 62, 90,
	203, 89, 95, 176, 156, 169, 160, 81, 11, 245, 22, 235, 122, 117, 44, 215,
	79, 174, 213, 233, 230, 231, 173, 232, 116, 214, 244, 234, 168, 80, 88, 175,
}

var galoisExp = [510]int{
	1, 2, 4, 8, 16, 32, 64, 128, 29, 58, 116, 232, 205, 135, 19, 38,
	76, 152, 45, 90, 180, 117, 234, 201, 143, 3, 6, 12, 24, 48, 96, 192,
	157, 39, 78, 156, 37, 74, 148, 53, 106, 212, 181, 119, 238, 193, 159, 35,
	70, 140, 5, 10, 20, 40, 80, 160, 93, 186, 105, 210, 185, 111, 222, 161,
	95, 190, 97, 194, 153, 47, 94, 188, 101, 202, 137, 15, 30, 60, 120, 240,
	253, 231, 211, 187, 107, 214, 177, 127, 254, 225, 223, 163, 91, 182, 113, 226,
	217, 175, 67, 134, 17, 34, 68, 136, 13, 26, 52, 104, 208, 189, 103, 206,
	129, 31, 62, 124, 248, 237, 199, 147, 59, 118, 236, 197, 151, 51, 102, 204,
	133, 23, 46, 92, 184, 109, 218, 169, 79, 158, 33, 66, 132, 21, 42, 84,
	168, 77, 154, 41, 82, 164, 85, 170, 73, 146, 57, 114, 228, 213, 183, 115,
	230, 209, 191, 99, 198, 145, 63, 126, 252, 229, 215, 179, 123, 246, 241, 255,
	227, 219, 171, 75, 150, 49, 98, 196, 149, 55, 110, 220, 165, 87, 174, 65,
	130, 25, 50, 100, 200, 141, 7, 14, 28, 56, 112, 224, 221, 167, 83, 166,
	81, 162, 89, 178, 121, 242, 249, 239, 195, 155, 43, 86, 172, 69, 138, 9,
	18, 36, 72, 144, 61, 122, 244, 245, 247, 243, 251, 235, 203, 139, 11, 22,
	44, 88, 176, 125, 250, 233, 207, 131, 27, 54, 108, 216, 173, 71, 142, 1,
	2, 4, 8, 16, 32, 64, 128, 29, 58, 116, 232, 205, 135, 19, 38, 76,
	152, 45, 90, 180, 117, 234, 201, 143, 3, 6, 12, 24, 48, 96, 192, 157,
	39, 78, 156, 37, 74, 148, 53, 106, 212, 181, 119, 238, 193, 159, 35, 70,
	140, 5, 10, 20, 40, 80, 160, 93, 186, 105, 210, 185, 111, 222, 161, 95,
	190, 97, 194, 153, 47, 94, 188, 101, 202, 137, 15, 30, 60, 120, 240, 253,
	231, 211, 187, 107, 214, 177, 127, 254, 225, 223, 163, 91, 182, 113, 226, 217,
	175, 67, 134, 17, 34, 68, 136, 13, 26, 52, 104, 208, 189, 103, 206, 129,
	31, 62, 124, 248, 237, 199, 147, 59, 118, 236, 197, 151, 51, 102, 204, 133,
	23, 46, 92, 184, 109, 218, 169, 79, 158, 33, 66, 132, 21, 42, 84, 168,
	77, 154, 41, 82, 164, 85, 170, 73, 146, 57, 114, 228, 213, 183, 115, 230,
	209, 191, 99, 198, 145, 63, 126, 252, 229, 215, 179, 123, 246, 241, 255, 227,
	219, 171, 75, 150, 49, 98, 196, 149, 55, 110, 220, 165, 87, 174, 65, 130,
	25, 50, 100, 200, 141, 7, 14, 28, 56, 112, 224, 221, 167, 83, 166, 81,
	162, 89, 178, 121, 242, 249, 239, 195, 155, 43, 86, 172, 69, 138, 9, 18,
	36, 72, 144, 61, 122, 244, 245, 247, 243, 251, 235, 203, 139, 11, 22, 44,
	88, 176, 125, 250, 233, 207, 131, 27, 54, 108, 216, 173, 71, 142,
}

var formatInfo = [32]int{
	21522, 20773, 24188, 23371, 17913, 16590, 20375, 19104, 30660, 29427, 32170, 30877, 26159, 25368, 27713, 26998,
	5769, 5054, 7399, 6608, 1890, 597, 3340, 2107, 13663, 12392, 16177, 14854, 9396, 8579, 11994, 11245,
}

var versionInfo = [34]int{
	31892, 34236, 39577, 42195, 48118, 51042, 55367, 58893, 63784, 68472, 70749, 76311, 79154, 84390, 87683, 92361,
	96236, 102084, 102881, 110507, 110734, 117786, 119615, 126325, 127568, 133589, 136944, 141498, 145311, 150283, 152622, 158308,
	161089, 167017,
}

// alignmentPos[version-2] lists the alignment pattern centres.
var alignmentPos = [][]int{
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
	{6, 28, 50, 72, 94},
	{6, 26, 50, 74, 98},
	{6, 30, 54, 78, 102},
	{6, 28, 54, 80, 106},
	{6, 32, 58, 84, 110},
	{6, 30, 58, 86, 114},
	{6, 34, 62, 90, 118},
	{6, 26, 50, 74, 98, 122},
	{6, 30, 54, 78, 102, 126},
	{6, 26, 52, 78, 104, 130},
	{6, 30, 56, 82, 108, 134},
	{6, 34, 60, 86, 112, 138},
	{6, 30, 58, 86, 114, 142},
	{6, 34, 62, 90, 118, 146},
	{6, 30, 54, 78, 102, 126, 150},
	{6, 24, 50, 76, 102, 128, 154},
	{6, 28, 54, 80, 106, 132, 158},
	{6, 32, 58, 84, 110, 136, 162},
	{6, 26, 54, 82, 110, 138, 166},
	{6, 30, 58, 86, 114, 142, 170},
}

// byteCharCountBits[range] is CHAR_COUNT_INDICATOR_LENGTH[MODE_BYTE] for the version ranges 1..3.
var byteCharCountBits = [4]int{0, 8, 16, 16}

const modeByte = 4
const terminatorLength = 4
