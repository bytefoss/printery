// Package testpage builds the one-page PDF printed by "Print test page".
package testpage

import (
	"bytes"
	"fmt"
	"strings"
	"time"
)

// PDF returns an A4 page with the app name, printer name, date and CMYK colour bars.
// It uses the built-in Helvetica font, so nothing is embedded and the file stays tiny.
func PDF(printerName string, now time.Time) []byte {
	var c bytes.Buffer
	text := func(size, y int, s string) {
		fmt.Fprintf(&c, "BT /F1 %d Tf 72 %d Td (%s) Tj ET\n", size, y, escape(s))
	}
	text(24, 760, "Printery test page")
	text(14, 725, "Printer: "+printerName)
	text(14, 705, now.Format("2006-01-02 15:04 MST"))
	text(11, 670, "If you can read this and the bars below show cyan, magenta,")
	text(11, 655, "yellow and black, printing works.")
	for i, cmyk := range []string{"1 0 0 0", "0 1 0 0", "0 0 1 0", "0 0 0 1"} {
		fmt.Fprintf(&c, "%s k %d 560 100 60 re f\n", cmyk, 72+i*112)
	}

	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", c.Len(), c.String()),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	return b.Bytes()
}

// escape makes s safe inside a PDF literal string; anything outside printable ASCII becomes '?'.
func escape(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\\' || r == '(' || r == ')':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < 0x20 || r > 0x7e:
			b.WriteByte('?')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
