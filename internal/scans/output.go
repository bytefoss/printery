// Package scans runs scan sessions: pages from a scanner, kept until the user saves them as one file.
package scans

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"time"
)

type pageFile struct {
	Path          string
	Width, Height int // pixels
	DPI           int
	BW            bool // convert to 1-bit
}

// write builds the result and returns its extension: "pdf", "jpg", "png" or "zip".
func write(ctx context.Context, w io.Writer, format, base string, pages []pageFile) (ext string, err error) {
	if format == "pdf" {
		return "pdf", writePDF(ctx, w, pages)
	}
	if len(pages) == 1 {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		ext = imageExt(format, pages[0])
		return ext, writeImage(w, ext, pages[0])
	}
	z := zip.NewWriter(w)
	for i, p := range pages {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		ext := imageExt(format, p)
		f, err := z.CreateHeader(&zip.FileHeader{
			Name: fmt.Sprintf("%s-%02d.%s", base, i+1, ext), Method: zip.Store, Modified: time.Now(), // images don't compress further
		})
		if err != nil {
			return "", err
		}
		if err := writeImage(f, ext, p); err != nil {
			return "", err
		}
	}
	return "zip", z.Close()
}

// imageExt keeps black and white out of JPEG, which would blur it into grey.
func imageExt(format string, p pageFile) string {
	if format == "jpeg" && !p.BW {
		return "jpg"
	}
	return "png"
}

func writeImage(w io.Writer, ext string, p pageFile) error {
	if ext == "jpg" {
		return copyFile(w, p.Path)
	}
	img, err := decode(p.Path)
	if err != nil {
		return err
	}
	if p.BW {
		g := luma(img)
		b := g.Bounds()
		bw := image.NewPaletted(b, color.Palette{color.Black, color.White}) // two colours: a 1-bit PNG
		for y := range b.Dy() {
			row := g.Pix[y*g.Stride:]
			for x := range b.Dx() {
				if row[x] >= threshold {
					bw.Pix[y*bw.Stride+x] = 1
				}
			}
		}
		img = bw
	}
	return png.Encode(w, img)
}

func copyFile(w io.Writer, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(w, f)
	return err
}

func decode(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return jpeg.Decode(f)
}

// shortcut: fixed threshold, use an adaptive one if faint pencil gets lost
const threshold = 128

func luma(img image.Image) *image.Gray {
	switch m := img.(type) {
	case *image.Gray:
		return m
	case *image.YCbCr:
		return &image.Gray{Pix: m.Y, Stride: m.YStride, Rect: m.Rect}
	}
	g := image.NewGray(img.Bounds())
	draw.Draw(g, g.Rect, img, g.Rect.Min, draw.Src)
	return g
}

// counter knows how far into the file we are, for the cross-reference table. The first error sticks.
type counter struct {
	w   io.Writer
	n   int64
	err error
}

func (c *counter) Write(p []byte) (n int, err error) {
	if c.err != nil {
		return 0, c.err
	}
	n, c.err = c.w.Write(p)
	c.n += int64(n)
	return n, c.err
}

// writePDF puts each page's image on a page of its real size. JPEGs are embedded as they are.
func writePDF(ctx context.Context, dst io.Writer, pages []pageFile) error {
	w := &counter{w: dst}
	var offsets []int64
	obj := func(format string, a ...any) error {
		offsets = append(offsets, w.n)
		_, err := fmt.Fprintf(w, "%d 0 obj\n"+format, append([]any{len(offsets)}, a...)...)
		return err
	}
	if _, err := io.WriteString(w, "%PDF-1.4\n"); err != nil {
		return err
	}
	if err := obj("<< /Type /Catalog /Pages 2 0 R >>\nendobj\n"); err != nil {
		return err
	}
	var kids bytes.Buffer
	for i := range pages {
		fmt.Fprintf(&kids, "%d 0 R ", 3+3*i)
	}
	if err := obj("<< /Type /Pages /Kids [%s] /Count %d >>\nendobj\n", kids.String(), len(pages)); err != nil {
		return err
	}
	for i, p := range pages {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := 3 + 3*i // page, its content, its image
		pw, ph := float64(p.Width)*72/float64(p.DPI), float64(p.Height)*72/float64(p.DPI)
		if err := obj("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.2f %.2f] /Resources << /XObject << /I %d 0 R >> >> /Contents %d 0 R >>\nendobj\n",
			pw, ph, n+2, n+1); err != nil {
			return err
		}
		content := fmt.Sprintf("q %.2f 0 0 %.2f 0 0 cm /I Do Q\n", pw, ph)
		if err := obj("<< /Length %d >>\nstream\n%sendstream\nendobj\n", len(content), content); err != nil {
			return err
		}
		if err := writePDFImage(w, obj, p); err != nil {
			return err
		}
		if _, err := io.WriteString(w, "\nendstream\nendobj\n"); err != nil {
			return err
		}
	}
	xref := w.n
	fmt.Fprintf(w, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, off := range offsets {
		fmt.Fprintf(w, "%010d 00000 n \n", off)
	}
	_, err := fmt.Fprintf(w, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xref)
	return err
}

// writePDFImage writes the image object up to the end of its data.
func writePDFImage(w io.Writer, obj func(string, ...any) error, p pageFile) error {
	const head = "<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /%s /BitsPerComponent %d /Filter /%s /Length %d >>\nstream\n"
	if p.BW {
		img, err := decode(p.Path)
		if err != nil {
			return err
		}
		g := luma(img)
		b := g.Bounds()
		var data bytes.Buffer // a page of 1-bit pixels is small once packed
		z := zlib.NewWriter(&data)
		line := make([]byte, (b.Dx()+7)/8)
		for y := range b.Dy() {
			clear(line)
			for x, v := range g.Pix[y*g.Stride:][:b.Dx()] {
				if v >= threshold {
					line[x/8] |= 0x80 >> (x % 8)
				}
			}
			if _, err := z.Write(line); err != nil {
				return err
			}
		}
		if err := z.Close(); err != nil {
			return err
		}
		if err := obj(head, b.Dx(), b.Dy(), "DeviceGray", 1, "FlateDecode", data.Len()); err != nil {
			return err
		}
		_, err = data.WriteTo(w)
		return err
	}
	f, err := os.Open(p.Path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	cfg, err := jpeg.DecodeConfig(f)
	if err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	space := "DeviceRGB"
	if cfg.ColorModel == color.GrayModel {
		space = "DeviceGray"
	}
	if err := obj(head, cfg.Width, cfg.Height, space, 8, "DCTDecode", st.Size()); err != nil {
		return err
	}
	_, err = io.Copy(w, f)
	return err
}
