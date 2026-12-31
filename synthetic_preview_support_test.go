//go:build linux || darwin

package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"

	"filippo.io/age"
)

// TEST ONLY. No CLI, real source paths, Hub startup, or activation entrypoint.
const previewMagic = "OMANEST-SYNTHETIC-ONLY\x00\x01"
const previewMaxPlain = 1 << 20
const previewMaxCipher = 2 << 20

var errPreviewRejected = errors.New("synthetic preview rejected")

// Bounds apply to actual bytes as well as the authenticated declared length.
// This tiny fixed frame deliberately has no extensible manifest fields.
func previewEncrypt(dst io.Writer, src io.Reader, n int64, recipient *age.X25519Recipient) error {
	if n < 1 || n > previewMaxPlain || recipient == nil {
		return errPreviewRejected
	}
	w, err := age.Encrypt(&previewBudgetWriter{dst: dst, remaining: previewMaxCipher}, recipient)
	if err != nil {
		return errPreviewRejected
	}
	header := binary.BigEndian.AppendUint32([]byte(previewMagic), uint32(n))
	if _, err = w.Write(header); err != nil {
		return errPreviewRejected
	}
	if copied, err := io.CopyN(w, src, n); err != nil || copied != n {
		return errPreviewRejected
	}
	var extra [1]byte
	if count, err := io.ReadFull(src, extra[:]); count != 0 || err != io.EOF {
		return errPreviewRejected
	}
	if err := w.Close(); err != nil {
		return errPreviewRejected
	}
	return nil
}

// dst MUST be disposable private quarantine: age can release authenticated
// prefixes before final authentication. No successful result precedes EOF.
func previewDecrypt(dst io.Writer, src io.Reader, id *age.X25519Identity) error {
	if id == nil {
		return errPreviewRejected
	}
	bounded := &io.LimitedReader{R: src, N: previewMaxCipher + 1}
	r, err := age.Decrypt(bounded, id)
	if err != nil {
		return errPreviewRejected
	}
	header := make([]byte, len(previewMagic)+4)
	if _, err := io.ReadFull(r, header); err != nil || !bytes.Equal(header[:len(previewMagic)], []byte(previewMagic)) {
		return errPreviewRejected
	}
	n := binary.BigEndian.Uint32(header[len(previewMagic):])
	if n < 1 || n > previewMaxPlain {
		return errPreviewRejected
	}
	if copied, err := io.CopyN(dst, r, int64(n)); err != nil || copied != int64(n) {
		return errPreviewRejected
	}
	var extra [1]byte
	if count, err := io.ReadFull(r, extra[:]); count != 0 || err != io.EOF || bounded.N <= 0 {
		return errPreviewRejected
	}
	return nil
}

type previewBudgetWriter struct {
	dst       io.Writer
	remaining int
}

func (w *previewBudgetWriter) Write(p []byte) (int, error) {
	if len(p) > w.remaining {
		return 0, errPreviewRejected
	}
	n, err := w.dst.Write(p)
	w.remaining -= n
	if err == nil && n != len(p) {
		return n, errPreviewRejected
	}
	return n, err
}
