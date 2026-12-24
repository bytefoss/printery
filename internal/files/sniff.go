// Package files stores uploads, validating them by content.
package files

import (
	"bytes"
	"unicode/utf8"
)

type Kind string

const (
	KindPDF  Kind = "pdf"
	KindJPEG Kind = "jpeg"
	KindPNG  Kind = "png"
	KindText Kind = "text"
	// KindOffice is converted to PDF by LibreOffice, in the full image only.
	KindOffice Kind = "office"
	// kindZip is only a candidate: Save looks inside to tell an Office document from any other zip.
	kindZip Kind = "zip"
)

// Sniff detects the kind from the first (up to 512) bytes, never from a file name.
func Sniff(head []byte) (Kind, bool) {
	switch {
	case bytes.HasPrefix(head, []byte("%PDF-")):
		return KindPDF, true
	case bytes.HasPrefix(head, []byte{0xff, 0xd8, 0xff}):
		return KindJPEG, true
	case bytes.HasPrefix(head, []byte("\x89PNG\r\n\x1a\n")):
		return KindPNG, true
	case bytes.HasPrefix(head, []byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1}): // OLE: .doc .xls .ppt
		return KindOffice, true
	case bytes.HasPrefix(head, []byte(`{\rtf`)):
		return KindOffice, true
	case bytes.HasPrefix(head, []byte("PK\x03\x04")):
		return kindZip, true
	case len(head) == 0 || bytes.IndexByte(head, 0) >= 0:
		return "", false
	}
	// A rune cut by the sniff window is not invalid.
	if len(head) == 512 {
		for i := 1; i < utf8.UTFMax && i <= len(head); i++ {
			if r, _ := utf8.DecodeRune(head[len(head)-i:]); r == utf8.RuneError && !utf8.FullRune(head[len(head)-i:]) {
				head = head[:len(head)-i]
				break
			}
		}
	}
	if !utf8.Valid(head) {
		return "", false
	}
	return KindText, true
}
