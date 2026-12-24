//go:build ignore

// Regenerates the fixtures in this directory: go run gen.go (from this directory).
package main

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

func pdf(pages int) []byte {
	var b bytes.Buffer
	var offs []int
	obj := func(s string) {
		offs = append(offs, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", len(offs), s)
	}
	b.WriteString("%PDF-1.4\n")
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	kids := ""
	for i := 0; i < pages; i++ {
		kids += fmt.Sprintf("%d 0 R ", 3+i)
	}
	obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids, pages))
	for i := 0; i < pages; i++ {
		obj("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>")
	}
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offs)+1)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offs)+1, x)
	return b.Bytes()
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func main() {
	api.DisableConfigDir()
	p3 := pdf(3)
	must(os.WriteFile("one.pdf", pdf(1), 0o644))
	must(os.WriteFile("three.pdf", p3, 0o644))
	must(os.WriteFile("truncated.pdf", p3[:len(p3)/2], 0o644))
	conf := model.NewDefaultConfiguration()
	conf.UserPW, conf.OwnerPW = "user", "owner"
	must(api.EncryptFile(context.Background(), "three.pdf", "encrypted.pdf", conf))

	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for i := range img.Pix {
		img.Pix[i] = 200
	}
	img.Set(1, 1, color.RGBA{255, 0, 0, 255})
	var jb, pb bytes.Buffer
	must(jpeg.Encode(&jb, img, nil))
	must(png.Encode(&pb, img))
	must(os.WriteFile("tiny.jpg", jb.Bytes(), 0o644))
	must(os.WriteFile("tiny.png", pb.Bytes(), 0o644))
	must(os.WriteFile("hello.txt", []byte("Hello, wörld\nsecond line\n"), 0o644))

	var zb bytes.Buffer
	zw := zip.NewWriter(&zb)
	f, _ := zw.Create("a.txt")
	f.Write([]byte("zip"))
	must(zw.Close())
	must(os.WriteFile("zip-as.pdf", zb.Bytes(), 0o644))
}
