package version

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const maxReleaseBytes int64 = 64 << 20

const releaseDownloadRoot = "https://github.com/" + repo + "/releases/download"

var releaseTagRe = regexp.MustCompile(`^v\d+(\.\d+){0,2}$`)

var releaseClient = &http.Client{CheckRedirect: releaseRedirect}

// openExecutable creates the replacement binary. Tests swap it to fail the copy.
var openExecutable = func(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)
}

func releaseRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return fmt.Errorf("слишком много редиректов")
	}
	if req.URL.Scheme == "https" {
		return nil
	}
	host := req.URL.Hostname()
	if req.URL.Scheme == "http" && (host == "127.0.0.1" || host == "::1" || host == "localhost") {
		return nil
	}
	return fmt.Errorf("редирект не на https")
}

// InstallRelease downloads the tagged GitHub asset, checks sha256, and replaces this executable.
// It does not run an installer script.
func InstallRelease(version string) error {
	exe, err := currentExecutable()
	if err != nil {
		return err
	}
	return installRelease(version, exe, releaseDownloadRoot)
}

func currentExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		return resolved, nil
	}
	return exe, nil
}

func installRelease(version, dst, root string) error {
	tag := strings.TrimSpace(version)
	if !strings.HasPrefix(tag, "v") {
		tag = "v" + tag
	}
	if !releaseTagRe.MatchString(tag) {
		return fmt.Errorf("некорректный номер релиза")
	}
	name, err := assetName(tag, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return err
	}

	dir, err := os.MkdirTemp("", "ssht-update-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	sumURL, err := url.JoinPath(root, tag, "checksums.txt")
	if err != nil {
		return err
	}
	assetURL, err := url.JoinPath(root, tag, name)
	if err != nil {
		return err
	}
	sumPath := filepath.Join(dir, "checksums.txt")
	assetPath := filepath.Join(dir, name)
	if err := download(sumURL, sumPath, maxReleaseBytes); err != nil {
		return err
	}
	if err := download(assetURL, assetPath, maxReleaseBytes); err != nil {
		return err
	}

	sums, err := os.ReadFile(sumPath)
	if err != nil {
		return err
	}
	want := checksumFor(string(sums), name)
	if want == "" {
		return fmt.Errorf("в checksums.txt нет записи для %s", name)
	}
	got, err := fileSHA256(assetPath)
	if err != nil {
		return err
	}
	if !strings.EqualFold(got, want) {
		return fmt.Errorf("sha256 не совпала")
	}

	bin, err := extractBinary(assetPath)
	if err != nil {
		return err
	}
	return replaceExecutable(dst, bin)
}

func assetName(tag, goos, goarch string) (string, error) {
	if goarch != "amd64" && goarch != "arm64" {
		return "", fmt.Errorf("архитектура %s не поддерживается", goarch)
	}
	switch goos {
	case "windows":
		return fmt.Sprintf("ssht_%s_windows_%s.zip", tag, goarch), nil
	case "linux", "darwin":
		return fmt.Sprintf("ssht_%s_%s_%s.tar.gz", tag, goos, goarch), nil
	default:
		return "", fmt.Errorf("система %s не поддерживается", goos)
	}
}

func checksumFor(text, name string) string {
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		file := strings.TrimPrefix(fields[1], "*")
		if file == name {
			return fields[0]
		}
	}
	return ""
}

func download(rawURL, path string, limit int64) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "ssht")

	resp, err := releaseClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("скачивание: %s", resp.Status)
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(resp.Body, limit+1))
	if err != nil {
		_ = f.Close()
		return err
	}
	if n > limit {
		_ = f.Close()
		return fmt.Errorf("файл больше %d байт", limit)
	}
	return f.Close()
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func extractBinary(archivePath string) ([]byte, error) {
	switch {
	case strings.HasSuffix(archivePath, ".zip"):
		return extractZip(archivePath)
	case strings.HasSuffix(archivePath, ".tar.gz"):
		return extractTarGz(archivePath)
	default:
		return nil, fmt.Errorf("неизвестный архив")
	}
}

func isReleaseBinary(name string) bool {
	base := archiveBase(name)
	return base == "ssht" || base == "ssht.exe"
}

func archiveBase(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	return path.Base(name)
}

func extractZip(archivePath string) ([]byte, error) {
	r, err := zip.OpenReader(archivePath)
	if err != nil {
		return nil, err
	}
	defer r.Close()

	for _, f := range r.File {
		if !isReleaseBinary(f.Name) || !f.Mode().IsRegular() {
			continue
		}
		if f.UncompressedSize64 == 0 || f.UncompressedSize64 > uint64(maxReleaseBytes) {
			return nil, fmt.Errorf("в архиве нет подходящего ssht")
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		data, err := readLimited(rc)
		rc.Close()
		if err != nil {
			return nil, err
		}
		return data, nil
	}
	return nil, fmt.Errorf("в архиве нет ssht")
}

func extractTarGz(archivePath string) ([]byte, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if hdr.Size < 0 || hdr.Size > maxReleaseBytes {
			return nil, fmt.Errorf("файл в архиве больше 64 МиБ")
		}
		regular := hdr.Typeflag == tar.TypeReg || hdr.Typeflag == tar.TypeRegA
		if !regular || !isReleaseBinary(hdr.Name) {
			continue
		}
		if hdr.Size == 0 {
			return nil, fmt.Errorf("в архиве нет ssht")
		}
		return readLimited(tr)
	}
	return nil, fmt.Errorf("в архиве нет ssht")
}

func readLimited(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxReleaseBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxReleaseBytes {
		return nil, fmt.Errorf("бинарник больше 64 МиБ")
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("пустой бинарник")
	}
	return data, nil
}

func replaceExecutable(dst string, data []byte) error {
	if len(data) == 0 {
		return fmt.Errorf("пустой бинарник")
	}
	prev := fmt.Sprintf("%s.%d.prev", dst, time.Now().UnixNano())
	if err := os.Rename(dst, prev); err != nil {
		return err
	}
	restore := func(cause error) error {
		_ = os.Remove(dst)
		if rerr := os.Rename(prev, dst); rerr != nil {
			return fmt.Errorf("%w (резервная копия: %s)", cause, prev)
		}
		return cause
	}

	f, err := openExecutable(dst)
	if err != nil {
		return restore(err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return restore(err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return restore(err)
	}
	if err := f.Close(); err != nil {
		return restore(err)
	}
	// shortcut: Windows cannot delete the renamed exe while this process is running, remove leftover ssht.exe.*.prev on a later start if they pile up
	_ = os.Remove(prev)
	return nil
}
