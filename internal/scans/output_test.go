package scans

import (
	"archive/zip"
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/stretchr/testify/require"

	"github.com/bytefoss/printery/internal/escl/escltest"
)

func page(t *testing.T, w, h, dpi int, gray bool) (pageFile, []byte) {
	b := escltest.JPEG(w, h, gray)
	p := filepath.Join(t.TempDir(), "p.jpg")
	require.NoError(t, os.WriteFile(p, b, 0o600))
	return pageFile{Path: p, Width: w, Height: h, DPI: dpi}, b
}

func build(t *testing.T, format string, pages ...pageFile) ([]byte, string) {
	var b bytes.Buffer
	ext, err := write(context.Background(), &b, format, "Scan 1", pages)
	require.NoError(t, err)
	return b.Bytes(), ext
}

func validate(t *testing.T, pdf []byte) {
	require.NoError(t, api.Validate(t.Context(), bytes.NewReader(pdf), nil, nil))
}

func TestPDFKeepsJPEGBytes(t *testing.T) {
	a, ab := page(t, 100, 140, 100, false)
	b, bb := page(t, 120, 90, 100, true)
	pdf, ext := build(t, "pdf", a, b)
	require.Equal(t, "pdf", ext)
	validate(t, pdf)
	n, err := api.PageCount(t.Context(), bytes.NewReader(pdf), nil)
	require.NoError(t, err)
	require.Equal(t, 2, n)
	require.True(t, bytes.Contains(pdf, ab))
	require.True(t, bytes.Contains(pdf, bb))
}

func TestPDFPageSizes(t *testing.T) {
	a, _ := page(t, 2480, 3508, 300, true)
	b, _ := page(t, 825, 1275, 150, true)
	pdf, _ := build(t, "pdf", a, b)
	dims, err := api.PageDims(t.Context(), bytes.NewReader(pdf), nil)
	require.NoError(t, err)
	require.Len(t, dims, 2)
	require.InDelta(t, 595.2, dims[0].Width, 0.01)
	require.InDelta(t, 841.92, dims[0].Height, 0.01)
	require.InDelta(t, 396, dims[1].Width, 0.01)
	require.InDelta(t, 612, dims[1].Height, 0.01)
}

func TestPDFGrey(t *testing.T) {
	g, _ := page(t, 50, 50, 100, true)
	c, _ := page(t, 50, 50, 100, false)
	pdf, _ := build(t, "pdf", g)
	require.Contains(t, string(pdf), "/DeviceGray")
	pdf, _ = build(t, "pdf", c)
	require.Contains(t, string(pdf), "/DeviceRGB")
}

func TestPDFBlackAndWhite(t *testing.T) {
	for _, gray := range []bool{true, false} {
		p, src := page(t, 403, 500, 100, gray) // width not a multiple of 8
		p.BW = true
		pdf, _ := build(t, "pdf", p)
		validate(t, pdf)
		require.Contains(t, string(pdf), "/BitsPerComponent 1 ")
		require.Contains(t, string(pdf), "/FlateDecode")
		require.Less(t, len(pdf), len(src))
	}
}

func TestImages(t *testing.T) {
	a, ab := page(t, 60, 80, 100, false)
	b, bb := page(t, 60, 80, 100, true)
	out, ext := build(t, "jpeg", a)
	require.Equal(t, "jpg", ext)
	require.Equal(t, ab, out)

	out, ext = build(t, "png", a)
	require.Equal(t, "png", ext)
	img, err := png.Decode(bytes.NewReader(out))
	require.NoError(t, err)
	require.Equal(t, image.Pt(60, 80), img.Bounds().Size())

	out, ext = build(t, "jpeg", a, b)
	require.Equal(t, "zip", ext)
	z, err := zip.NewReader(bytes.NewReader(out), int64(len(out)))
	require.NoError(t, err)
	require.Len(t, z.File, 2)
	for i, want := range [][]byte{ab, bb} {
		require.Equal(t, []string{"Scan 1-01.jpg", "Scan 1-02.jpg"}[i], z.File[i].Name)
		r, err := z.File[i].Open()
		require.NoError(t, err)
		var got bytes.Buffer
		_, err = got.ReadFrom(r)
		require.NoError(t, err)
		require.Equal(t, want, got.Bytes())
	}
}

func TestBlackAndWhiteImageIsPNG(t *testing.T) {
	p, src := page(t, 60, 80, 100, true)
	p.BW = true
	out, ext := build(t, "jpeg", p)
	require.Equal(t, "png", ext)
	img, err := png.Decode(bytes.NewReader(out))
	require.NoError(t, err)
	orig, err := jpeg.Decode(bytes.NewReader(src))
	require.NoError(t, err)
	for _, y := range []int{5, 30, 70} { // white, the dark band, white
		r, _, _, _ := img.At(10, y).RGBA()
		o, _, _, _ := orig.At(10, y).RGBA()
		require.Equal(t, o >= 0x8000, r == 0xffff, y)
	}
}

func TestWriteStopsWhenCancelled(t *testing.T) {
	p, _ := page(t, 20, 20, 100, true)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, f := range []string{"pdf", "png", "jpeg"} {
		_, err := write(ctx, &bytes.Buffer{}, f, "x", []pageFile{p, p})
		require.ErrorIs(t, err, context.Canceled)
	}
}
