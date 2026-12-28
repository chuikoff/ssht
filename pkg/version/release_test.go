package version

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestChecksumAndAssetName(t *testing.T) {
	text := "abc  ssht_v1.2.3_windows_amd64.zip\nzzz *other\n"
	if got := checksumFor(text, "ssht_v1.2.3_windows_amd64.zip"); got != "abc" {
		t.Fatalf("two spaces: %q", got)
	}
	text = "AbC *ssht_v1.2.3_linux_amd64.tar.gz\n"
	if got := checksumFor(text, "ssht_v1.2.3_linux_amd64.tar.gz"); got != "AbC" {
		t.Fatalf("star: %q", got)
	}
	if checksumFor("nope\n", "ssht.exe") != "" {
		t.Fatal("missing name matched")
	}

	name, err := assetName("v1.2.3", "windows", "amd64")
	if err != nil || name != "ssht_v1.2.3_windows_amd64.zip" {
		t.Fatalf("windows name: %q %v", name, err)
	}
	name, err = assetName("v1.2.3", "linux", "arm64")
	if err != nil || name != "ssht_v1.2.3_linux_arm64.tar.gz" {
		t.Fatalf("linux name: %q %v", name, err)
	}
	if _, err := assetName("v1.2.3", "windows", "386"); err == nil {
		t.Fatal("386 should be rejected")
	}
	if _, err := assetName("v1.2.3", "freebsd", "amd64"); err == nil {
		t.Fatal("freebsd should be rejected")
	}
}

func TestExtractZipIgnoresScriptAndSymlink(t *testing.T) {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	link := &zip.FileHeader{Name: "ssht.exe"}
	link.SetMode(os.ModeSymlink | 0777)
	f, err := w.CreateHeader(link)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(f, "evil.ps1"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Create("evil.ps1"); err != nil {
		t.Fatal(err)
	}
	real, err := w.Create("bundle/ssht.exe")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(real, "real-bin"); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	archive := filepath.Join(dir, "a.zip")
	if err := os.WriteFile(archive, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := extractBinary(archive)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "real-bin" {
		t.Fatalf("got %q", got)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("extract wrote extra files: %v %v", entries, err)
	}
}

func TestExtractTarIgnoresScript(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "ssht", Typeflag: tar.TypeSymlink, Linkname: "evil.sh"}); err != nil {
		t.Fatal(err)
	}
	script := []byte("rm -rf /")
	if err := tw.WriteHeader(&tar.Header{Name: "evil.sh", Typeflag: tar.TypeReg, Size: int64(len(script)), Mode: 0644}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(script); err != nil {
		t.Fatal(err)
	}
	body := []byte("real-bin")
	if err := tw.WriteHeader(&tar.Header{Name: "dir/ssht", Typeflag: tar.TypeReg, Size: int64(len(body)), Mode: 0755}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	archive := filepath.Join(dir, "a.tar.gz")
	if err := os.WriteFile(archive, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := extractBinary(archive)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "real-bin" {
		t.Fatalf("got %q", got)
	}
}

func TestInstallReleaseChecksHash(t *testing.T) {
	tag := "v1.2.3"
	name, err := assetName(tag, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("new-binary")
	var archive []byte
	if runtime.GOOS == "windows" {
		archive = testZip(t, "ssht.exe", payload)
	} else {
		archive = testTarGz(t, "ssht", payload)
	}
	sum := sha256.Sum256(archive)
	good := hex.EncodeToString(sum[:])
	bad := "ab"

	serve := func(sumText string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case len(r.URL.Path) >= len("/checksums.txt") && r.URL.Path[len(r.URL.Path)-len("checksums.txt"):] == "checksums.txt":
				fmt.Fprintf(w, "%s  %s\n", sumText, name)
			default:
				_, _ = w.Write(archive)
			}
		}))
	}
	badSrv := serve(bad)
	defer badSrv.Close()
	goodSrv := serve(good)
	defer goodSrv.Close()

	dir := t.TempDir()
	dst := filepath.Join(dir, "ssht.exe")
	if err := os.WriteFile(dst, []byte("old-binary"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := installRelease("1.2.3", dst, badSrv.URL); err == nil {
		t.Fatal("bad hash should fail")
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "old-binary" {
		t.Fatalf("dst changed on bad hash: %q %v", got, err)
	}
	if err := installRelease(tag, dst, goodSrv.URL); err != nil {
		t.Fatal(err)
	}
	got, err = os.ReadFile(dst)
	if err != nil || string(got) != "new-binary" {
		t.Fatalf("replaced: %q %v", got, err)
	}
}

func TestInstallReleaseRejectsBadTag(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("download started")
	}))
	defer srv.Close()
	dst := filepath.Join(t.TempDir(), "ssht.exe")
	if err := os.WriteFile(dst, []byte("old"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := installRelease("../v1", dst, srv.URL); err == nil {
		t.Fatal("expected tag error")
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "old" {
		t.Fatalf("dst changed: %q %v", got, err)
	}
}

func TestDownloadRejectsHTTPRedirectAndCap(t *testing.T) {
	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://example.com/ssht", http.StatusFound)
	}))
	defer redir.Close()
	path := filepath.Join(t.TempDir(), "f")
	if err := download(redir.URL, path, 100); err == nil {
		t.Fatal("expected redirect error")
	}

	big := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("0123456789"))
	}))
	defer big.Close()
	if err := download(big.URL, path, 4); err == nil {
		t.Fatal("expected size error")
	}
}

func TestReplaceExecutableRestores(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "ssht.exe")
	if err := os.WriteFile(dst, []byte("old"), 0755); err != nil {
		t.Fatal(err)
	}
	orig := openExecutable
	openExecutable = func(string) (*os.File, error) {
		return nil, fmt.Errorf("disk full")
	}
	t.Cleanup(func() { openExecutable = orig })

	if err := replaceExecutable(dst, []byte("new")); err == nil {
		t.Fatal("expected write error")
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "old" {
		t.Fatalf("old binary lost: %q %v", got, err)
	}
	left, err := filepath.Glob(dst + ".*.prev")
	if err != nil || len(left) != 0 {
		t.Fatalf("prev left behind: %v %v", left, err)
	}
}

func testZip(t *testing.T, name string, body []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	f, err := w.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func testTarGz(t *testing.T, name string, body []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Size: int64(len(body)), Mode: 0755}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
