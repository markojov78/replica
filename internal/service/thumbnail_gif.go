package service

import (
	"bytes"
	"encoding/binary"
	"io"
)

// DecodeAll retains every paletted frame until compositing. Count descriptors
// and palettes first: encoded length alone doesn't bound an animation's RAM.
func checkGIFFrames(data []byte, allowance int64) error {
	r := bytes.NewReader(data)
	skip := func(n int) bool {
		if n > r.Len() {
			return false
		}
		_, err := r.Seek(int64(n), io.SeekCurrent)
		return err == nil
	}
	palette := func(packed byte) bool {
		return packed&0x80 == 0 || skip(3<<((packed&7)+1))
	}
	if len(data) < 13 || !skip(13) || !palette(data[10]) {
		return io.ErrUnexpectedEOF
	}
	for {
		block, err := r.ReadByte()
		if err != nil {
			return io.ErrUnexpectedEOF
		}
		switch block {
		case 0x3b:
			return nil // trailer
		case 0x21: // extension label followed by sub-blocks
			if !skip(1) {
				return io.ErrUnexpectedEOF
			}
		case 0x2c:
			var descriptor [9]byte
			if _, err := io.ReadFull(r, descriptor[:]); err != nil {
				return err
			}
			w := int64(binary.LittleEndian.Uint16(descriptor[4:6]))
			h := int64(binary.LittleEndian.Uint16(descriptor[6:8]))
			allowance -= w*h + 16*1024 // frame, palette, disposal and slice overhead
			if allowance < 0 {
				return errThumbnailTooLarge
			}
			if !palette(descriptor[8]) || !skip(1) {
				return io.ErrUnexpectedEOF
			}
		default:
			return ErrThumbnailImageGeneration
		}
		for {
			n, err := r.ReadByte()
			if err != nil || !skip(int(n)) {
				return io.ErrUnexpectedEOF
			}
			if n == 0 {
				break
			}
		}
	}
}
