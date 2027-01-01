package history

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"slices"
	"strings"
)

const (
	maxMaskSize   = 2304
	maxMaskBlocks = 2048
	maxMaskTerms  = 24
	maskPageBytes = 3952
)

type blockMasks struct {
	size, stride  int
	catalog, data []byte
}

func (m blockMasks) pageRows() int { return maskPageBytes / m.stride }

func prepareMasks(ctx context.Context, db queryer, stripe int64) (blockMasks, error) {
	var count, raw int
	if err := db.QueryRowContext(ctx, "SELECT count(*),coalesce(sum(raw_bytes),0) FROM history_blocks WHERE last_id>? AND last_id<=?", stripe*blockSpan, (stripe+1)*blockSpan).Scan(&count, &raw); err != nil {
		return blockMasks{}, fmt.Errorf("read search group size: %w", err)
	}
	return newMasks(count, raw), nil
}

func newMasks(count, raw int) blockMasks {
	if count < 24 || count > maxMaskBlocks {
		return blockMasks{}
	}
	size := min(maxMaskSize, (raw/count/3072)*256)
	if size < 1024 {
		return blockMasks{}
	}
	stride := (count + 7) / 8
	ids := make([]byte, 0, 2+8*count+4)
	return blockMasks{size: size, stride: stride, catalog: binary.LittleEndian.AppendUint16(ids, uint16(size)), data: make([]byte, 8*size*stride)}
}

func (m *blockMasks) add(id int64) func(uint16) bool {
	if m.stride == 0 {
		return nil
	}
	column := (len(m.catalog) - 2) / 8
	m.catalog = binary.LittleEndian.AppendUint64(m.catalog, uint64(id))
	return func(row uint16) bool {
		m.data[int(row)*m.stride+column/8] |= 1 << (column % 8)
		return true
	}
}

func maskCRC(stripe int64, page int, b []byte) uint32 {
	var k [12]byte
	binary.LittleEndian.PutUint64(k[:], uint64(stripe))
	binary.LittleEndian.PutUint32(k[8:], uint32(page))
	return crc32.Update(crc32.ChecksumIEEE(k[:]), crc32.IEEETable, b)
}

func (m blockMasks) page(stripe int64, n int) []byte {
	length := m.pageRows() * m.stride
	b := m.data[n*length : min(len(m.data), (n+1)*length)]
	return binary.LittleEndian.AppendUint32(b[:len(b):len(b)], maskCRC(stripe, n, b))
}

func (m blockMasks) save(ctx context.Context, tx *sql.Tx, stripe int64) error {
	if m.stride == 0 {
		return nil
	}
	put, err := tx.PrepareContext(ctx, "INSERT INTO history_block_masks(stripe,page,bits) VALUES(?,?,?)")
	if err != nil {
		return err
	}
	defer put.Close()
	for page := 0; page*m.pageRows() < 8*m.size; page++ {
		if _, err := put.ExecContext(ctx, stripe, page, m.page(stripe, page)); err != nil {
			return err
		}
	}
	return nil
}

func (m blockMasks) verify(ctx context.Context, db queryer, stripe int64) error {
	rows, err := db.QueryContext(ctx, "SELECT page,bits FROM history_block_masks WHERE stripe=? ORDER BY page", stripe)
	if err != nil {
		return err
	}
	defer rows.Close()
	next := 0
	for rows.Next() {
		var page int
		var b []byte
		if err := rows.Scan(&page, &b); err != nil {
			return err
		}
		if m.stride == 0 || page != next || next*m.pageRows() >= 8*m.size || !bytes.Equal(b, m.page(stripe, page)) {
			return errBlock
		}
		next++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if m.stride != 0 && next*m.pageRows() < 8*m.size {
		return errBlock
	}
	return nil
}

func (m blockMasks) rows(terms, words []string) []uint16 {
	var selected, short []uint16
	for _, word := range words {
		wordPositions(strings.ToLower(word), m.size, func(i uint16) bool {
			if len(selected) < maxMaskTerms && !slices.Contains(selected, i) {
				selected = append(selected, i)
			}
			return len(selected) < maxMaskTerms
		})
	}
	size := m.size - m.size/8
	grams := uint16(byteFilterBits + min(2048, size*2))
	for _, term := range terms {
		gramPositions(term, size, func(i uint16) bool {
			if i >= grams {
				if len(selected) < maxMaskTerms && !slices.Contains(selected, i) {
					selected = append(selected, i)
				}
			} else if len(short) < maxMaskTerms && !slices.Contains(short, i) {
				short = append(short, i)
			}
			return len(selected) < maxMaskTerms
		})
	}
	return append(selected, short[:min(len(short), maxMaskTerms-len(selected))]...)
}

func candidateBlocks(ctx context.Context, db queryer, stripe int64, raw []byte, terms, words []string) ([]int64, error) {
	if len(raw) < 14 || len(raw) > maxMaskBlocks*8+6 || (len(raw)-6)%8 != 0 {
		return nil, nil
	}
	b := raw[:len(raw)-4]
	if maskCRC(stripe, -1, b) != binary.LittleEndian.Uint32(raw[len(b):]) {
		return nil, nil
	}
	count := (len(b) - 2) / 8
	m := blockMasks{size: int(binary.LittleEndian.Uint16(b)), stride: (count + 7) / 8}
	if m.size < 1024 || m.size > maxMaskSize {
		return nil, nil
	}
	positions := m.rows(terms, words)
	if len(positions) == 0 {
		return nil, nil
	}
	survivors := bytes.Repeat([]byte{0xff}, m.stride)
	for len(positions) > 0 {
		n := int(positions[0]) / m.pageRows()
		var bits []byte
		err := db.QueryRowContext(ctx, "SELECT bits FROM history_block_masks WHERE stripe=? AND page=?", stripe, n).Scan(&bits)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("read search masks: %w", err)
		}
		size := min(m.pageRows(), 8*m.size-n*m.pageRows()) * m.stride
		if len(bits) != size+4 || maskCRC(stripe, n, bits[:size]) != binary.LittleEndian.Uint32(bits[size:]) {
			return nil, nil
		}
		positions = slices.DeleteFunc(positions, func(pos uint16) bool {
			if int(pos)/m.pageRows() != n {
				return false
			}
			at := (int(pos) % m.pageRows()) * m.stride
			for i := range survivors {
				survivors[i] &= bits[at+i]
			}
			return true
		})
		if !slices.ContainsFunc(survivors, func(v byte) bool { return v != 0 }) {
			return []int64{}, nil
		}
	}
	ids := []int64{}
	for i := range count {
		if survivors[i/8]&(1<<(i%8)) != 0 {
			ids = append(ids, int64(binary.LittleEndian.Uint64(b[2+i*8:])))
		}
	}
	return ids, nil
}
