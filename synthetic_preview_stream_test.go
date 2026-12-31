//go:build linux || darwin

package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"strconv"
	"strings"
	"testing"

	"filippo.io/age"
)

func previewIdentity(t *testing.T) *age.X25519Identity {
	t.Helper()
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal("generate ephemeral identity")
	}
	return id
}

func previewEncrypted(t *testing.T, id *age.X25519Identity, plain []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	w, err := age.Encrypt(&b, id.Recipient())
	if err != nil {
		t.Fatal("age encrypt")
	}
	if _, err = w.Write(plain); err != nil {
		t.Fatal("age write")
	}
	if err = w.Close(); err != nil {
		t.Fatal("age finalize")
	}
	return b.Bytes()
}

func previewFrame(data []byte, n uint32) []byte {
	b := append([]byte(nil), previewMagic...)
	b = binary.BigEndian.AppendUint32(b, n)
	return append(b, data...)
}

func TestSyntheticPreviewStreamRoundTrip(t *testing.T) {
	id := previewIdentity(t)
	for _, n := range []int{1, 65535, 65536, 65537, previewMaxPlain - 1, previewMaxPlain} {
		t.Run(stringSize(n), func(t *testing.T) {
			plain := bytes.Repeat([]byte{42}, n)
			var encrypted, decrypted bytes.Buffer
			if err := previewEncrypt(&encrypted, bytes.NewReader(plain), int64(n), id.Recipient()); err != nil {
				t.Fatal("encrypt failed")
			}
			// Independently use age's public reader: this must be a native age stream.
			r, err := age.Decrypt(bytes.NewReader(encrypted.Bytes()), id)
			if err != nil {
				t.Fatal("not a native age stream")
			}
			got, err := io.ReadAll(r)
			if err != nil || !bytes.Equal(got, previewFrame(plain, uint32(n))) {
				t.Fatal("native age payload differs")
			}
			if err := previewDecrypt(&decrypted, bytes.NewReader(encrypted.Bytes()), id); err != nil || !bytes.Equal(decrypted.Bytes(), plain) {
				t.Fatal("round-trip differs")
			}
		})
	}
}

func stringSize(n int) string { return strconv.Itoa(n) }

func TestSyntheticPreviewStreamRejects(t *testing.T) {
	id, wrong := previewIdentity(t), previewIdentity(t)
	data := bytes.Repeat([]byte{42}, 65537)
	valid := previewEncrypted(t, id, previewFrame(data, uint32(len(data))))
	tamper := append([]byte(nil), valid...)
	tamper[len(tamper)-20] ^= 1
	badVersion := previewFrame(data, uint32(len(data)))
	badVersion[len(previewMagic)-1]++
	cases := map[string][]byte{
		"plaintext": data, "empty": nil, "tamper": tamper,
		"truncated-header": valid[:20], "truncated-chunk": valid[:len(valid)/2], "missing-final-byte": valid[:len(valid)-1],
		"appended-byte":   append(append([]byte(nil), valid...), 0),
		"appended-stream": append(append([]byte(nil), valid...), valid...),
		"unknown-version": previewEncrypted(t, id, badVersion),
		"unknown-field":   previewEncrypted(t, id, append(previewFrame(data, uint32(len(data))), []byte("unknown=1")...)),
		"duplicate-frame": previewEncrypted(t, id, append(previewFrame(data, uint32(len(data))), previewFrame(data, uint32(len(data)))...)),
		"zero-length":     previewEncrypted(t, id, previewFrame(nil, 0)),
		"short-length":    previewEncrypted(t, id, previewFrame(data, uint32(len(data)-1))),
		"long-length":     previewEncrypted(t, id, previewFrame(data, uint32(len(data)+1))),
		"over-limit":      previewEncrypted(t, id, previewFrame(nil, previewMaxPlain+1)),
		"overflow":        previewEncrypted(t, id, previewFrame(nil, ^uint32(0))),
		"oversize-header": append([]byte("age-encryption.org/v1\n-> X25519 "), bytes.Repeat([]byte("x"), previewMaxCipher+10)...),
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			err := previewDecrypt(io.Discard, bytes.NewReader(input), id)
			if !errors.Is(err, errPreviewRejected) || err.Error() != errPreviewRejected.Error() {
				t.Fatal("expected generic rejection")
			}
		})
	}
	for name, identity := range map[string]*age.X25519Identity{"wrong-identity": wrong, "missing-identity": nil} {
		t.Run(name, func(t *testing.T) {
			if err := previewDecrypt(io.Discard, bytes.NewReader(valid), identity); !errors.Is(err, errPreviewRejected) {
				t.Fatal("expected identity rejection")
			}
		})
	}
}

func TestSyntheticPreviewEncryptBoundsAndIO(t *testing.T) {
	id := previewIdentity(t)
	for _, n := range []int64{-1, 0, previewMaxPlain + 1, 1 << 40} {
		if err := previewEncrypt(io.Discard, strings.NewReader("x"), n, id.Recipient()); !errors.Is(err, errPreviewRejected) {
			t.Error("accepted invalid length")
		}
	}
	for _, input := range []string{"", "xx"} {
		if err := previewEncrypt(io.Discard, strings.NewReader(input), 1, id.Recipient()); !errors.Is(err, errPreviewRejected) {
			t.Error("accepted dishonest length")
		}
	}
	if err := previewEncrypt(previewBrokenWriter{}, strings.NewReader("x"), 1, id.Recipient()); !errors.Is(err, errPreviewRejected) {
		t.Error("ignored write failure")
	}
	if err := previewEncrypt(io.Discard, strings.NewReader("x"), 1, nil); !errors.Is(err, errPreviewRejected) {
		t.Error("accepted missing recipient")
	}
	valid := previewEncrypted(t, id, previewFrame([]byte("x"), 1))
	if err := previewDecrypt(previewBrokenWriter{}, bytes.NewReader(valid), id); !errors.Is(err, errPreviewRejected) {
		t.Error("ignored quarantine write failure")
	}
}

type previewBrokenWriter struct{}

func (previewBrokenWriter) Write([]byte) (int, error) {
	return 0, errors.New("fictional-sensitive-error")
}
