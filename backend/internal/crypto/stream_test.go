// SPDX-License-Identifier: AGPL-3.0-only

package crypto

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"testing"
)

func testBox(t *testing.T) *Box {
	t.Helper()
	key := make([]byte, 32)
	rand.Read(key)
	b, err := New(base64.StdEncoding.EncodeToString(key))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func encrypt(t *testing.T, b *Box, data []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	w, err := b.EncryptWriter(&out)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestStreamRoundTripSizes(t *testing.T) {
	b := testBox(t)
	// around the chunk boundary, where the "final chunk" logic is easiest to get wrong
	for _, size := range []int{0, 1, 100, streamChunkSize - 1, streamChunkSize, streamChunkSize + 1, 3*streamChunkSize + 7, 2 * streamChunkSize} {
		data := make([]byte, size)
		rand.Read(data)
		enc := encrypt(t, b, data)
		r, err := b.DecryptReader(bytes.NewReader(enc))
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(r)
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("size %d: err=%v equal=%v", size, err, bytes.Equal(got, data))
		}
	}
}

func TestStreamCiphertextHidesPlaintext(t *testing.T) {
	b := testBox(t)
	enc := encrypt(t, b, []byte("customer-iban-FR7612345"))
	if bytes.Contains(enc, []byte("customer-iban")) {
		t.Fatal("plaintext visible in ciphertext")
	}
}

func TestStreamTruncationDetected(t *testing.T) {
	b := testBox(t)
	data := make([]byte, 3*streamChunkSize)
	rand.Read(data)
	enc := encrypt(t, b, data)
	// cut exactly after a complete non-final chunk: the dangerous case, since every
	// remaining chunk still authenticates on its own
	cut := len(streamMagic) + 4 + 4 + streamChunkSize + b.gcm.Overhead()
	r, _ := b.DecryptReader(bytes.NewReader(enc[:cut]))
	if _, err := io.ReadAll(r); !errors.Is(err, ErrStreamCorrupt) {
		t.Fatalf("truncation at chunk boundary not detected: %v", err)
	}
	r, _ = b.DecryptReader(bytes.NewReader(enc[:len(enc)-5]))
	if _, err := io.ReadAll(r); !errors.Is(err, ErrStreamCorrupt) {
		t.Fatalf("mid-chunk truncation not detected: %v", err)
	}
}

func TestStreamTamperAndWrongKey(t *testing.T) {
	b := testBox(t)
	enc := encrypt(t, b, bytes.Repeat([]byte("x"), 1000))
	bad := append([]byte(nil), enc...)
	bad[len(bad)-3] ^= 0xff
	r, _ := b.DecryptReader(bytes.NewReader(bad))
	if _, err := io.ReadAll(r); !errors.Is(err, ErrStreamCorrupt) {
		t.Fatalf("tampering not detected: %v", err)
	}
	other := testBox(t)
	r, _ = other.DecryptReader(bytes.NewReader(enc))
	if _, err := io.ReadAll(r); !errors.Is(err, ErrStreamCorrupt) {
		t.Fatalf("wrong key not detected: %v", err)
	}
}

func TestStreamReorderedChunksDetected(t *testing.T) {
	b := testBox(t)
	data := make([]byte, 3*streamChunkSize)
	rand.Read(data)
	enc := encrypt(t, b, data)
	hdr := len(streamMagic) + 4
	chunk := 4 + streamChunkSize + b.gcm.Overhead()
	swapped := append([]byte(nil), enc...)
	copy(swapped[hdr:], enc[hdr+chunk:hdr+2*chunk])
	copy(swapped[hdr+chunk:], enc[hdr:hdr+chunk])
	r, _ := b.DecryptReader(bytes.NewReader(swapped))
	if _, err := io.ReadAll(r); !errors.Is(err, ErrStreamCorrupt) {
		t.Fatalf("reordering not detected: %v", err)
	}
}
