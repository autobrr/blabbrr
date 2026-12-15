package history

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/klauspost/compress/zstd"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const (
	maxBlockRows   = 256
	maxBlockSize   = 64 << 10
	blockMagic     = "BLB\x01"
	maxFilterBytes = 2048
	minFilterBytes = 256
	byteFilterBits = 256
	filterGram     = 5
)

var (
	errBlock = errors.New("invalid history block")
	encoder  = sync.OnceValues(func() (*zstd.Encoder, error) {
		return zstd.NewWriter(nil, zstd.WithEncoderCRC(true), zstd.WithEncoderConcurrency(1), zstd.WithWindowSize(maxBlockSize), zstd.WithEncoderLevel(zstd.SpeedDefault))
	})
	decoder = sync.OnceValues(func() (*zstd.Decoder, error) {
		return zstd.NewReader(nil, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(groupBytes+4), zstd.WithDecoderMaxWindow(maxBlockSize), zstd.WithDecodeAllCapLimit(true))
	})
)

type blockLine struct {
	id          domain.MessageID
	text, style string
}

type compressedBlock struct {
	data   []byte
	filter []byte
	raw    int
}

func encodeBlock(lines []blockLine) (compressedBlock, error) {
	if len(lines) == 0 || len(lines) > maxBlockRows {
		return compressedBlock{}, errBlock
	}
	raw := make([]byte, 0, maxBlockSize)
	raw = append(raw, blockMagic...)
	raw = binary.AppendUvarint(raw, uint64(len(lines)))
	var last domain.MessageID
	for _, line := range lines {
		if line.id <= last || len(line.text)+len(line.style) > maxBlockSize {
			return compressedBlock{}, errBlock
		}
		raw = binary.AppendUvarint(raw, uint64(line.id-last))
		raw = binary.AppendUvarint(raw, uint64(len(line.text)))
		raw = append(raw, line.text...)
		raw = binary.AppendUvarint(raw, uint64(len(line.style)))
		raw = append(raw, line.style...)
		if len(raw) > maxBlockSize {
			return compressedBlock{}, errBlock
		}
		last = line.id
	}
	e, err := encoder()
	if err != nil {
		return compressedBlock{}, fmt.Errorf("open history encoder: %w", err)
	}
	data := e.EncodeAll(raw, nil)
	decoded, err := decodeBlock(data)
	if err != nil {
		return compressedBlock{}, err
	}
	if !slices.Equal(decoded, lines) {
		return compressedBlock{}, errBlock
	}
	return compressedBlock{data: data, filter: blockFilter(lines), raw: len(raw)}, nil
}

var blockScratch = sync.Pool{New: func() any { return new([maxBlockSize]byte) }}

func decodeBlock(data []byte) ([]blockLine, error) {
	var lines []blockLine
	err := walkBlock(data, func(count int, id domain.MessageID, text, style []byte) {
		if lines == nil {
			lines = make([]blockLine, 0, count)
		}
		lines = append(lines, blockLine{id: id, text: string(text), style: string(style)})
	})
	if err != nil {
		return nil, err
	}
	return lines, nil
}

func walkBlock(data []byte, visit func(int, domain.MessageID, []byte, []byte)) error {
	if len(data) == 0 || len(data) > maxBlockSize+1024 {
		return errBlock
	}
	d, err := decoder()
	if err != nil {
		return fmt.Errorf("open history decoder: %w", err)
	}
	buf := blockScratch.Get().(*[maxBlockSize]byte)
	defer blockScratch.Put(buf)
	raw, err := d.DecodeAll(data, buf[:0])
	defer clear(buf[:])
	if err != nil {
		return fmt.Errorf("%w: %w", errBlock, err)
	}
	if !bytes.HasPrefix(raw, []byte(blockMagic)) {
		return errBlock
	}
	raw = raw[len(blockMagic):]
	take := func() uint64 {
		n, k := binary.Uvarint(raw)
		if k <= 0 {
			return ^uint64(0)
		}
		raw = raw[k:]
		return n
	}
	field := func() ([]byte, bool) {
		n := take()
		if n > uint64(len(raw)) {
			return nil, false
		}
		b := raw[:n:n]
		raw = raw[n:]
		return b, true
	}
	count := take()
	if count == 0 || count > maxBlockRows {
		return errBlock
	}
	var last domain.MessageID
	for range count {
		delta := take()
		if delta == 0 || delta > uint64(newestPossibleID-last) {
			return errBlock
		}
		last += domain.MessageID(delta)
		text, ok := field()
		if !ok {
			return errBlock
		}
		style, ok := field()
		if !ok {
			return errBlock
		}
		visit(int(count), last, text, style)
	}
	if len(raw) != 0 {
		return errBlock
	}
	return nil
}

func gramPositions(text string, size int, yield func(uint16) bool) bool {
	pairBits := uint32(min(2048, size*2))
	offset := uint16(byteFilterBits + pairBits)
	span := uint64(size*8 - int(offset))
	var word uint64
	for i := range len(text) {
		b := text[i]
		if !yield(uint16(b)) {
			return false
		}
		word = (word<<8 | uint64(b)) & ((1 << (8 * filterGram)) - 1)
		if i >= 1 {
			h := uint32(uint16(word)) * 0x9E3779B1
			if !yield(byteFilterBits + uint16((uint64(h)*uint64(pairBits))>>32)) {
				return false
			}
		}
		if i < filterGram-1 {
			continue
		}
		h := word * 0x9E3779B185EBCA87
		h ^= h >> 29
		h *= 0xC2B2AE3D27D4EB4F
		a, bits := uint64(uint32(h)), h>>32
		if !yield(offset+uint16((a*span)>>32)) || !yield(offset+uint16((bits*span)>>32)) {
			return false
		}
	}
	return true
}

const summaryVersion = 1

func wordPositions(text string, size int, yield func(uint16) bool) bool {
	offset := uint16((size - size/8) * 8)
	span := uint64(size / 8 * 8)
	for token := range strings.FieldsFuncSeq(text, func(r rune) bool { return !wordRune(r) }) {
		h := uint64(14695981039346656037)
		for i := range len(token) {
			h = (h ^ uint64(token[i])) * 1099511628211
		}
		h ^= h >> 31
		h *= 0xC2B2AE3D27D4EB4F
		a, b := uint64(uint32(h)), h>>32
		if !yield(offset+uint16((a*span)>>32)) || !yield(offset+uint16((b*span)>>32)) {
			return false
		}
	}
	return true
}

func blockFilter(lines []blockLine) []byte {
	size := 0
	for _, line := range lines {
		size += len(line.text)
	}
	size = min(maxFilterBytes, max(minFilterBytes, (size+7)/8))
	data := make([]byte, size+1, size+5)
	data[0] = summaryVersion
	bits := data[1:]
	add := func(i uint16) bool { bits[i/8] |= 1 << (i % 8); return true }
	for _, line := range lines {
		folded := strings.ToLower(line.text)
		gramPositions(folded, size-size/8, add)
		wordPositions(folded, size, add)
	}
	return binary.LittleEndian.AppendUint32(data, crc32.ChecksumIEEE(data))
}

func filterMayMatch(filter []byte, terms, words []string) bool {
	size := len(filter) - 5
	if size < minFilterBytes || size > maxFilterBytes || filter[0] != summaryVersion || crc32.ChecksumIEEE(filter[:size+1]) != binary.LittleEndian.Uint32(filter[size+1:]) {
		return true
	}
	bits := filter[1 : size+1]
	contains := func(i uint16) bool { return bits[i/8]&(1<<(i%8)) != 0 }
	for _, term := range terms {
		if utf8.ValidString(term) && !gramPositions(strings.ToLower(term), size-size/8, contains) {
			return false
		}
	}
	for _, text := range words {
		if !wordPositions(strings.ToLower(text), size, contains) {
			return false
		}
	}
	return true
}

func uncompressedSize(lines []blockLine) int {
	unsigned := func(x uint64) int {
		var buf [binary.MaxVarintLen64]byte
		return binary.PutUvarint(buf[:], x)
	}
	size := len(blockMagic) + unsigned(uint64(len(lines)))
	var last domain.MessageID
	for _, line := range lines {
		size += unsigned(uint64(line.id-last)) + unsigned(uint64(len(line.text))) + len(line.text) + unsigned(uint64(len(line.style))) + len(line.style)
		last = line.id
	}
	return size
}
