package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func verifySums(dir, version string) error {
	if len(version) > 64 || !stableVersion.MatchString(version) {
		return errors.New("invalid stable version")
	}
	var lines strings.Builder
	for _, p := range platforms {
		name := fmt.Sprintf("queueweave_%s_%s_%s.zip", version, p.os, p.arch)
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		hash := sha256.New()
		_, err = io.Copy(hash, f)
		if err := errors.Join(err, f.Close()); err != nil {
			return err
		}
		fmt.Fprintf(&lines, "%x  %s\n", hash.Sum(nil), name)
	}
	sums, err := os.ReadFile(filepath.Join(dir, "SHA256SUMS"))
	if err != nil {
		return err
	}
	if string(sums) != lines.String() {
		return errors.New("SHA256SUMS must exactly match all six archives in sorted order")
	}
	return nil
}

func unpackNative(archive, dest, exe string) error {
	z, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer z.Close()
	expected := map[string]os.FileMode{exe: 0755, "USAGE.md": 0644, "GO-LICENSE.txt": 0644, "sample.json": 0644, "two-tickets.csv": 0644}
	for _, file := range z.File {
		mode, ok := expected[file.Name]
		if !ok || !file.Mode().IsRegular() || file.Mode().Perm() != mode || file.UncompressedSize64 > 32<<20 {
			return fmt.Errorf("unexpected archive entry or mode: %q", file.Name)
		}
		delete(expected, file.Name)
		stream, err := file.Open()
		if err != nil {
			return err
		}
		b, err := io.ReadAll(io.LimitReader(stream, 32<<20+1))
		if err := errors.Join(err, stream.Close()); err != nil {
			return err
		}
		if len(b) == 0 || len(b) > 32<<20 || uint64(len(b)) != file.UncompressedSize64 {
			return fmt.Errorf("unexpected size for %q", file.Name)
		}
		if err := os.WriteFile(filepath.Join(dest, file.Name), b, mode); err != nil {
			return err
		}
	}
	if len(expected) != 0 {
		return errors.New("archive is missing required files")
	}
	return nil
}

// verify runs the CLI from a freshly extracted archive built by this release task.
func verify(ctx context.Context, dir, version string) error {
	if err := verifySums(dir, version); err != nil {
		return err
	}
	work, err := os.MkdirTemp("", "queueweave-smoke-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	exe := "queueweave"
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	name := fmt.Sprintf("queueweave_%s_%s_%s.zip", version, runtime.GOOS, runtime.GOARCH)
	if err := unpackNative(filepath.Join(dir, name), work, exe); err != nil {
		return err
	}
	run := func(args ...string) ([]byte, error) {
		c := exec.CommandContext(ctx, filepath.Join(work, exe), args...)
		c.Dir, c.Stderr = work, os.Stderr
		return c.Output()
	}
	output, err := run("--version")
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(output)) != "queueweave "+version {
		return fmt.Errorf("unexpected executable version: %q", output)
	}
	scenario, err := run("import-csv", "--input", "two-tickets.csv", "--horizon-ms", "10000")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(work, "imported.json"), scenario, 0600); err != nil {
		return err
	}
	for _, source := range []string{"sample.json", "imported.json"} {
		result, err := run("simulate", "--input", source, "--compact")
		if err != nil {
			return err
		}
		var metrics struct {
			Summary struct {
				Served int     `json:"served"`
				Wait   float64 `json:"mean_wait_ms"`
			} `json:"summary"`
		}
		if err := json.Unmarshal(result, &metrics); err != nil {
			return err
		}
		if metrics.Summary.Served != 2 || metrics.Summary.Wait != 500 {
			return fmt.Errorf("%s: unexpected sample outcome: %s", source, bytes.TrimSpace(result))
		}
	}
	fmt.Printf("Verified SHA256SUMS and ran %s: both samples served 2, mean wait 500 ms.\n", name)
	return nil
}
