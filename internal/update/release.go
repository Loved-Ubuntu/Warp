// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

package update

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	maxSums   = 64 << 10  // SHA256SUMS is a few lines
	maxBinary = 256 << 20 // generous; warp is under 10 MB
)

// ReleaseURL turns a GitHub repository URL into the URL of its rolling
// "latest" release, where CI publishes the binaries.
func ReleaseURL(repo string) (string, error) {
	u := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(repo), "/"), ".git")
	const gh = "https://github.com/"
	rest := strings.TrimPrefix(u, gh)
	if !strings.HasPrefix(u, gh) || strings.Count(rest, "/") != 1 || strings.HasSuffix(rest, "/") || strings.HasPrefix(rest, "/") {
		return "", fmt.Errorf("downloading a release needs a https://github.com/<owner>/<repo> repository (got %q); update from source instead", repo)
	}
	return u + "/releases/download/latest", nil
}

// runRelease downloads the latest release binary, verifies it and replaces exe.
func runRelease(o Options, exe string) (Result, error) {
	var res Result
	out := o.Out
	if runtime.GOOS != "linux" || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		return res, fmt.Errorf("no release binary for %s/%s; update from source instead", runtime.GOOS, runtime.GOARCH)
	}
	base := o.ReleaseURL
	if base == "" {
		var err error
		if base, err = ReleaseURL(o.RepoURL); err != nil {
			return res, err
		}
	}
	asset := "warp-linux-" + runtime.GOARCH

	fmt.Fprintf(out, "Checking %s\n", base)
	sums, err := fetch(base+"/SHA256SUMS", maxSums)
	if err != nil {
		return res, err
	}
	want, err := findSum(sums, asset)
	if err != nil {
		return res, err
	}

	if have, err := fileSHA256(exe); err == nil && have == want {
		res.UpToDate, res.Binary = true, exe
		fmt.Fprintln(out, "Already up to date.")
		return res, nil
	}

	dir := filepath.Dir(exe)
	writable := dirWritable(dir)
	tmpDir := dir // same filesystem, so the final rename is atomic
	if !writable {
		tmpDir = ""
	}
	f, err := os.CreateTemp(tmpDir, ".warp-update-*")
	if err != nil {
		return res, err
	}
	tmp := f.Name()
	keep := false
	defer func() {
		if !keep {
			os.Remove(tmp)
		}
	}()

	fmt.Fprintf(out, "Downloading %s\n", asset)
	got, err := download(base+"/"+asset, f, maxBinary)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return res, err
	}
	if got != want {
		return res, fmt.Errorf("checksum mismatch for %s (want %s, got %s): the download is damaged or was tampered with; nothing was changed", asset, want[:12], got[:12])
	}
	fmt.Fprintln(out, "Checksum OK")
	if err := os.Chmod(tmp, 0o755); err != nil {
		return res, err
	}
	// Running it proves it works on this machine before it replaces anything.
	if res.Version, err = binaryVersion(tmp); err != nil {
		return res, fmt.Errorf("the downloaded binary does not run here: %w; nothing was changed", err)
	}

	if !writable {
		keep = true
		res.Binary = tmp
		return res, fmt.Errorf("downloaded %s (%s), but %s is not writable. Install it with:\n  sudo install -m 755 %s %s",
			asset, res.Version, dir, tmp, exe)
	}
	if err := os.Rename(tmp, exe); err != nil {
		return res, err
	}
	keep = true
	res.Binary, res.Installed = exe, true
	fmt.Fprintf(out, "\nInstalled %s (%s)\n", exe, res.Version)
	return res, nil
}

var client = &http.Client{Timeout: 5 * time.Minute}

func get(url string) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "warp-updater")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("download %s: %s", url, resp.Status)
	}
	return resp, nil
}

func fetch(url string, limit int64) ([]byte, error) {
	resp, err := get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("download %s: larger than expected", url)
	}
	return data, nil
}

// download streams url into w and returns the SHA-256 of what was written.
func download(url string, w io.Writer, limit int64) (string, error) {
	resp, err := get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, h), io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return "", err
	}
	if n > limit {
		return "", fmt.Errorf("download %s: larger than expected", url)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// findSum returns the checksum for name from a sha256sum-style file.
func findSum(sums []byte, name string) (string, error) {
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == name {
			sum := strings.ToLower(fields[0])
			if _, err := hex.DecodeString(sum); err != nil || len(sum) != 64 {
				return "", fmt.Errorf("SHA256SUMS: bad checksum for %s", name)
			}
			return sum, nil
		}
	}
	return "", fmt.Errorf("SHA256SUMS has no entry for %s", name)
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

// binaryVersion runs "<bin> version" and returns the version it reports.
func binaryVersion(bin string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "version")
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "WARP_") { // never let it act as an askpass helper
			env = append(env, kv)
		}
	}
	cmd.Env = env
	outb, err := cmd.Output()
	if err != nil {
		return "", err
	}
	first, _, _ := strings.Cut(string(outb), "\n")
	v, ok := strings.CutPrefix(strings.TrimSpace(first), "warp ")
	if !ok || v == "" {
		return "", errors.New("unexpected output from 'warp version'")
	}
	return v, nil
}
