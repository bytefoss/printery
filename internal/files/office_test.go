package files

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// zipOf builds an archive; the first entry is written stored (like ODF's mimetype).
func zipOf(t *testing.T, entries ...[2]string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for i, e := range entries {
		h := &zip.FileHeader{Name: e[0], Method: zip.Deflate}
		if i == 0 {
			h.Method = zip.Store
		}
		f, err := w.CreateHeader(h)
		require.NoError(t, err)
		f.Write([]byte(e[1]))
	}
	require.NoError(t, w.Close())
	return b.Bytes()
}

func docx(t *testing.T) []byte {
	return zipOf(t, [2]string{"[Content_Types].xml", "<Types/>"}, [2]string{"word/document.xml", "<w/>"})
}

func TestOfficeZip(t *testing.T) {
	odf := func(kind string) []byte {
		return zipOf(t, [2]string{"mimetype", "application/vnd.oasis.opendocument." + kind}, [2]string{"content.xml", "<x/>"})
	}
	for name, c := range map[string]struct {
		data []byte
		want bool
	}{
		"docx":      {docx(t), true},
		"xlsx":      {zipOf(t, [2]string{"[Content_Types].xml", ""}, [2]string{"xl/workbook.xml", ""}), true},
		"pptx":      {zipOf(t, [2]string{"[Content_Types].xml", ""}, [2]string{"ppt/presentation.xml", ""}), true},
		"odt":       {odf("text"), true},
		"ods":       {odf("spreadsheet"), true},
		"odp":       {odf("presentation"), true},
		"plain zip": {zipOf(t, [2]string{"a.txt", "hi"}), false},
		"jar":       {zipOf(t, [2]string{"META-INF/MANIFEST.MF", "x"}), false},
		"huge mime": {zipOf(t, [2]string{"mimetype", "application/vnd.oasis.opendocument.text" + strings.Repeat(" ", 10<<10)}), false},
		"not a zip": {[]byte("PK\x03\x04garbage"), false},
	} {
		p := filepath.Join(t.TempDir(), "f")
		require.NoError(t, os.WriteFile(p, c.data, 0o600))
		require.Equal(t, c.want, officeZip(p), name)
	}
}

func TestSaveOfficeRules(t *testing.T) {
	s := newStore(t)
	_, err := s.Save(context.Background(), 1, "report.docx", bytes.NewReader(docx(t)))
	require.ErrorIs(t, err, ErrNeedsFull)
	requireEmptyDir(t, s)
	_, err = s.Save(context.Background(), 1, "notes.rtf", strings.NewReader(`{\rtf1 hi}`))
	require.ErrorIs(t, err, ErrNeedsFull)
	_, err = s.Save(context.Background(), 1, "a.zip", bytes.NewReader(zipOf(t, [2]string{"a.txt", "hi"})))
	require.ErrorIs(t, err, ErrUnsupported)

	s.Office = func(_ context.Context, src, dst string) error {
		require.True(t, strings.HasPrefix(src, s.Dir))
		return os.WriteFile(dst, fixture(t, "three.pdf"), 0o644)
	}
	f, err := s.Save(context.Background(), 1, "report.docx", bytes.NewReader(docx(t)))
	require.NoError(t, err)
	require.Equal(t, KindOffice, f.Kind)
	require.Equal(t, 3, f.Pages)
	require.True(t, strings.HasSuffix(f.PrintPath, ".pdf"))

	s2 := newStore(t)
	s2.Office = func(_ context.Context, _, dst string) error {
		os.WriteFile(dst, []byte("partial"), 0o644)
		return errors.New("soffice: exit status 1")
	}
	_, err = s2.Save(context.Background(), 1, "report.docx", bytes.NewReader(docx(t)))
	require.ErrorIs(t, err, ErrConvert)
	requireEmptyDir(t, s2)
}

func TestOfficeUploadAPI(t *testing.T) {
	s, h, _, bob := newAPI(t)
	w := post(h, bob, upload{"report.docx", docx(t)})
	require.Equal(t, 415, w.Code)
	require.Contains(t, w.Body.String(), "Office documents (Word, Excel, PowerPoint, OpenDocument, RTF) need the full image")

	s.Office = func(context.Context, string, string) error { return errors.New("boom") }
	w = post(h, bob, upload{"report.docx", docx(t)})
	require.Equal(t, 422, w.Code)
	require.Contains(t, w.Body.String(), "couldn't convert report.docx to PDF")

	s.Office = func(_ context.Context, _, dst string) error { return os.WriteFile(dst, fixture(t, "one.pdf"), 0o644) }
	w = post(h, bob, upload{"report.docx", docx(t)})
	require.Equal(t, 201, w.Code, w.Body.String())
	id := w.Body.String()[strings.Index(w.Body.String(), `"id":"`)+6:]
	id = id[:strings.IndexByte(id, '"')]
	w = get(h, bob, "/api/v1/files/"+id+"/content")
	require.Equal(t, 200, w.Code)
	require.Equal(t, "application/pdf", w.Header().Get("Content-Type"))
}

func TestOfficeConversionsRunOneAtATime(t *testing.T) {
	s := newStore(t)
	var mu sync.Mutex
	running, maxRunning := 0, 0
	release := make(chan struct{})
	s.Office = func(_ context.Context, _, dst string) error {
		mu.Lock()
		running++
		maxRunning = max(maxRunning, running)
		mu.Unlock()
		<-release
		mu.Lock()
		running--
		mu.Unlock()
		return os.WriteFile(dst, fixture(t, "one.pdf"), 0o644)
	}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = s.Save(context.Background(), 1, "a.docx", bytes.NewReader(docx(t)))
		}()
	}
	time.Sleep(200 * time.Millisecond)
	release <- struct{}{}
	release <- struct{}{}
	wg.Wait()
	require.NoError(t, errs[0])
	require.NoError(t, errs[1])
	require.Equal(t, 1, maxRunning)
}

// fakeSoffice puts a shell script named soffice first on PATH, in a folder that
// nobody can enter and write to: as root, the converter runs as that user.
func fakeSoffice(t *testing.T, script string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX shell")
	}
	bin, err := os.MkdirTemp("", "fake-soffice-") // not t.TempDir: its parent is closed to nobody
	require.NoError(t, err)
	t.Cleanup(func() { os.RemoveAll(bin) })
	require.NoError(t, os.Chmod(bin, 0o777)) // chmod, because the umask trims the mode at creation
	exe := filepath.Join(bin, "soffice")
	require.NoError(t, os.WriteFile(exe, []byte("#!/bin/sh\n"+script), 0o755))
	require.NoError(t, os.Chmod(exe, 0o755))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return bin
}

func TestSofficeArgs(t *testing.T) {
	bin := fakeSoffice(t, `echo "$@" > "$(dirname "$0")/argv"
out=""; prev=""
for a in "$@"; do [ "$prev" = "--outdir" ] && out="$a"; prev="$a"; done
for a in "$@"; do last="$a"; done
cp "$(dirname "$0")/fixture.pdf" "$out/$(basename "$last").pdf"
`)
	pdf := filepath.Join(bin, "fixture.pdf")
	require.NoError(t, os.WriteFile(pdf, fixture(t, "one.pdf"), 0o644))
	require.NoError(t, os.Chmod(pdf, 0o644))
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "abc"), filepath.Join(dir, "abc.pdf")
	require.NoError(t, os.WriteFile(src, docx(t), 0o600))
	require.NoError(t, SofficeToPDF(30*time.Second)(context.Background(), src, dst))
	got, _ := os.ReadFile(dst)
	require.Equal(t, fixture(t, "one.pdf"), got)
	argv, _ := os.ReadFile(filepath.Join(bin, "argv"))
	for _, a := range []string{"--headless", "--convert-to pdf", "--outdir ", "-env:UserInstallation=file://"} {
		require.Contains(t, string(argv), a)
	}
	entries, _ := os.ReadDir(dir)
	require.Len(t, entries, 2, "the throwaway output dir is gone")
}

func TestSofficeTimeoutKillsAndCleansUp(t *testing.T) {
	bin := fakeSoffice(t, `sleep 60 &
echo $! > "$(dirname "$0")/child"
for a in "$@"; do case "$a" in -env:UserInstallation=file://*) echo "${a#-env:UserInstallation=file://}" > "$(dirname "$0")/profile";; esac; done
sleep 60
`)
	dir := t.TempDir()
	src := filepath.Join(dir, "abc")
	require.NoError(t, os.WriteFile(src, docx(t), 0o600))
	start := time.Now()
	err := SofficeToPDF(time.Second)(context.Background(), src, filepath.Join(dir, "abc.pdf"))
	require.Error(t, err)
	require.Less(t, time.Since(start), 5*time.Second)
	profile, _ := os.ReadFile(filepath.Join(bin, "profile"))
	_, statErr := os.Stat(strings.TrimSpace(string(profile)))
	require.True(t, os.IsNotExist(statErr), "profile dir removed")
	entries, _ := os.ReadDir(dir)
	require.Len(t, entries, 1, "only the source is left")
	childPid, _ := os.ReadFile(filepath.Join(bin, "child"))
	pid, _ := strconv.Atoi(strings.TrimSpace(string(childPid)))
	require.Eventually(t, func() bool { return dead(pid) }, 3*time.Second, 50*time.Millisecond, "the whole process group was killed")
}

// dead treats a zombie as dead: in a container without an init, nobody reaps the orphan.
func dead(pid int) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return exec.Command("kill", "-0", strconv.Itoa(pid)).Run() != nil
	}
	f := strings.Fields(string(b[strings.LastIndexByte(string(b), ')')+1:]))
	return len(f) > 0 && f[0] == "Z"
}

// As root, soffice runs as nobody on a private copy: it can't read the uploads dir or the database.
func TestSofficeRunsUnprivileged(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() != 0 {
		t.Skip("needs root on a POSIX system")
	}
	fakeSoffice(t, `out=""; prev=""
for a in "$@"; do [ "$prev" = "--outdir" ] && out="$a"; prev="$a"; last="$a"; done
{ id -u; cat "$last" >/dev/null && echo readable; } > "$out/$(basename "$last").pdf"
`)
	dir := t.TempDir() // 0700, root's: nobody can't reach the upload here
	src, dst := filepath.Join(dir, "abc"), filepath.Join(dir, "abc.pdf")
	require.NoError(t, os.WriteFile(src, docx(t), 0o600))
	require.NoError(t, SofficeToPDF(30*time.Second)(context.Background(), src, dst))
	got, _ := os.ReadFile(dst)
	require.Equal(t, "65534\nreadable\n", string(got))
}
