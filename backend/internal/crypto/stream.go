// SPDX-License-Identifier: AGPL-3.0-only

package crypto

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// Streaming encryption for large files (dumps), where Encrypt/Decrypt — which
// hold a whole value in memory — are not appropriate.
//
// Format: magic "FDE1" | 4-byte random nonce prefix | chunks.
// Each chunk: 4-byte big-endian ciphertext length | AES-GCM ciphertext.
// Chunk i uses nonce = prefix || uint64(i). The final chunk (which may carry
// zero bytes of data) is authenticated with additional data 0x01, every other
// chunk with 0x00. Reordering or dropping chunks changes a nonce, and cutting
// the file short removes the final-chunk marker, so both fail to decrypt
// instead of silently yielding a truncated plaintext.

const (
	streamMagic     = "FDE1"
	streamChunkSize = 64 * 1024
)

var ErrStreamCorrupt = errors.New("encrypted stream is corrupt, truncated or was not produced with this key")

type streamWriter struct {
	w       io.Writer
	box     *Box
	prefix  [4]byte
	counter uint64
	buf     []byte
	closed  bool
}

// EncryptWriter wraps w. The caller must Close the result to write the final chunk.
func (b *Box) EncryptWriter(w io.Writer) (io.WriteCloser, error) {
	sw := &streamWriter{w: w, box: b, buf: make([]byte, 0, streamChunkSize)}
	if _, err := io.ReadFull(rand.Reader, sw.prefix[:]); err != nil {
		return nil, fmt.Errorf("generating nonce prefix: %w", err)
	}
	if _, err := w.Write(append([]byte(streamMagic), sw.prefix[:]...)); err != nil {
		return nil, err
	}
	return sw, nil
}

func (s *streamWriter) nonce() []byte {
	n := make([]byte, 12)
	copy(n, s.prefix[:])
	binary.BigEndian.PutUint64(n[4:], s.counter)
	return n
}

func (s *streamWriter) flush(final bool) error {
	ad := []byte{0}
	if final {
		ad[0] = 1
	}
	ct := s.box.gcm.Seal(nil, s.nonce(), s.buf, ad)
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(ct)))
	if _, err := s.w.Write(hdr[:]); err != nil {
		return err
	}
	if _, err := s.w.Write(ct); err != nil {
		return err
	}
	s.counter++
	s.buf = s.buf[:0]
	return nil
}

func (s *streamWriter) Write(p []byte) (int, error) {
	if s.closed {
		return 0, errors.New("write to closed encrypted stream")
	}
	written := 0
	for len(p) > 0 {
		room := streamChunkSize - len(s.buf)
		n := len(p)
		if n > room {
			n = room
		}
		s.buf = append(s.buf, p[:n]...)
		p = p[n:]
		written += n
		// Only flush a full chunk when more data follows, so Close always has a
		// (possibly short or empty) final chunk to mark the end.
		if len(s.buf) == streamChunkSize && len(p) > 0 {
			if err := s.flush(false); err != nil {
				return written, err
			}
		}
	}
	return written, nil
}

func (s *streamWriter) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	return s.flush(true)
}

type streamReader struct {
	r       io.Reader
	box     *Box
	prefix  [4]byte
	counter uint64
	plain   []byte
	done    bool
}

// DecryptReader returns a reader of the plaintext. A read error of
// ErrStreamCorrupt means the data must not be trusted.
func (b *Box) DecryptReader(r io.Reader) (io.Reader, error) {
	hdr := make([]byte, len(streamMagic)+4)
	if _, err := io.ReadFull(r, hdr); err != nil || string(hdr[:4]) != streamMagic {
		return nil, ErrStreamCorrupt
	}
	sr := &streamReader{r: r, box: b}
	copy(sr.prefix[:], hdr[4:])
	return sr, nil
}

func (s *streamReader) Read(p []byte) (int, error) {
	for len(s.plain) == 0 {
		if s.done {
			return 0, io.EOF
		}
		var lenBuf [4]byte
		if _, err := io.ReadFull(s.r, lenBuf[:]); err != nil {
			return 0, ErrStreamCorrupt // ended without a final chunk
		}
		n := binary.BigEndian.Uint32(lenBuf[:])
		if n < uint32(s.box.gcm.Overhead()) || n > streamChunkSize+uint32(s.box.gcm.Overhead()) {
			return 0, ErrStreamCorrupt
		}
		ct := make([]byte, n)
		if _, err := io.ReadFull(s.r, ct); err != nil {
			return 0, ErrStreamCorrupt
		}
		nonce := make([]byte, 12)
		copy(nonce, s.prefix[:])
		binary.BigEndian.PutUint64(nonce[4:], s.counter)

		// Try as a non-final chunk first, then as the final one.
		pt, err := s.box.gcm.Open(nil, nonce, ct, []byte{0})
		if err != nil {
			pt, err = s.box.gcm.Open(nil, nonce, ct, []byte{1})
			if err != nil {
				return 0, ErrStreamCorrupt
			}
			s.done = true
		}
		s.counter++
		s.plain = pt
		if s.done && len(pt) == 0 {
			return 0, io.EOF
		}
	}
	n := copy(p, s.plain)
	s.plain = s.plain[n:]
	return n, nil
}
