package files

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

var defaultOfficeSlot = make(chan struct{}, 1)

// convertOffice runs one conversion at a time; others wait their turn instead of failing.
func (s *Store) convertOffice(ctx context.Context, src, dst string) error {
	slot := s.OfficeSlot
	if slot == nil {
		slot = defaultOfficeSlot
	}
	select {
	case slot <- struct{}{}:
		defer func() { <-slot }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := s.Office(ctx, src, dst); err != nil {
		return fmt.Errorf("%w: %v", ErrConvert, err)
	}
	return nil
}

var odfTypes = map[string]bool{
	"application/vnd.oasis.opendocument.text":         true,
	"application/vnd.oasis.opendocument.spreadsheet":  true,
	"application/vnd.oasis.opendocument.presentation": true,
}

// officeZip tells OOXML and ODF documents from other zips. It reads only the central
// directory and, for ODF, at most 100 bytes of the mimetype entry; nothing is extracted.
func officeZip(path string) bool {
	z, err := zip.OpenReader(path)
	if err != nil {
		return false
	}
	defer z.Close()
	if len(z.File) > 0 && z.File[0].Name == "mimetype" {
		rc, err := z.File[0].Open()
		if err != nil {
			return false
		}
		b, _ := io.ReadAll(io.LimitReader(rc, 101))
		rc.Close()
		return len(b) <= 100 && odfTypes[string(b)]
	}
	types, part := false, false
	for _, f := range z.File {
		types = types || f.Name == "[Content_Types].xml"
		part = part || strings.HasPrefix(f.Name, "word/") || strings.HasPrefix(f.Name, "xl/") || strings.HasPrefix(f.Name, "ppt/")
	}
	return types && part
}

// SofficeToPDF converts with LibreOffice in a throwaway work dir (profile, a copy of the
// upload, output), killing the whole process group when it runs past timeout. As root it runs
// LibreOffice as nobody, so a hostile document can't reach the database or other uploads.
func SofficeToPDF(timeout time.Duration) func(ctx context.Context, src, dst string) error {
	return func(ctx context.Context, src, dst string) error {
		work, err := os.MkdirTemp("", "soffice-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(work)
		profile, out := filepath.Join(work, "profile"), filepath.Join(work, "out")
		in := filepath.Join(work, filepath.Base(src))
		for _, d := range []string{profile, out} {
			if err := os.Mkdir(d, 0o700); err != nil {
				return err
			}
		}
		if err := copyFile(src, in); err != nil {
			return err
		}

		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, "soffice", "--headless", "--norestore", "--convert-to", "pdf",
			"--outdir", out, "-env:UserInstallation=file://"+filepath.ToSlash(profile), in)
		killGroup(cmd)
		if err := unprivileged(cmd, work); err != nil {
			return err
		}
		cmd.WaitDelay = 2 * time.Second
		if b, err := cmd.CombinedOutput(); err != nil {
			if ctx.Err() != nil {
				return fmt.Errorf("soffice timed out after %s", timeout)
			}
			return fmt.Errorf("soffice: %w: %s", err, strings.TrimSpace(string(b)))
		}
		base := strings.TrimSuffix(filepath.Base(src), filepath.Ext(src))
		if err := copyFile(filepath.Join(out, base+".pdf"), dst); err != nil { // the work dir may be on another disk
			return fmt.Errorf("soffice produced no PDF: %w", err)
		}
		return nil
	}
}

func copyFile(src, dst string) error {
	r, err := os.Open(src)
	if err != nil {
		return err
	}
	defer r.Close()
	w, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(w, r); err != nil {
		w.Close()
		os.Remove(dst)
		return err
	}
	return w.Close()
}
