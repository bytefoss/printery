package files

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSniff(t *testing.T) {
	for name, want := range map[string]Kind{
		"one.pdf": KindPDF, "encrypted.pdf": KindPDF, "tiny.jpg": KindJPEG,
		"tiny.png": KindPNG, "hello.txt": KindText,
	} {
		b, err := os.ReadFile("testdata/" + name)
		require.NoError(t, err)
		k, ok := Sniff(b[:min(len(b), 512)])
		require.True(t, ok, name)
		require.Equal(t, want, k, name)
	}
	b, _ := os.ReadFile("testdata/zip-as.pdf")
	k0, ok := Sniff(b)
	require.True(t, ok, "zip renamed .pdf")
	require.Equal(t, kindZip, k0, "a zip is only a candidate; Save decides whether it's an Office document")
	_, ok = Sniff([]byte("abc\x00def"))
	require.False(t, ok, "NUL")
	_, ok = Sniff([]byte{0xff, 0xfe, 'a'})
	require.False(t, ok, "invalid utf-8")
	_, ok = Sniff(nil)
	require.False(t, ok, "empty")
	// a multibyte rune cut by the 512-byte window is still text
	cut := append(make([]byte, 0, 512), bytesOf('a', 511)...)
	cut = append(cut, 0xc3) // first half of "ã"
	k, ok := Sniff(cut)
	require.True(t, ok)
	require.Equal(t, KindText, k)
}

func TestSniffOffice(t *testing.T) {
	for name, c := range map[string]struct {
		head []byte
		want Kind
	}{
		"ole":  {[]byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1, 0, 0}, KindOffice},
		"rtf":  {[]byte(`{\rtf1\ansi hello}`), KindOffice},
		"zip":  {[]byte("PK\x03\x04rest"), kindZip},
		"text": {[]byte("plain {rtf} words"), KindText},
	} {
		k, ok := Sniff(c.head)
		require.True(t, ok, name)
		require.Equal(t, c.want, k, name)
	}
}

func bytesOf(c byte, n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = c
	}
	return b
}
