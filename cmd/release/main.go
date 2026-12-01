// Command release assembles the six native QueueWeave ZIPs and SHA256SUMS.
package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

//go:embed USAGE.md
var usage []byte

var stableVersion = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
var platforms = []struct{ os, arch string }{
	{"darwin", "amd64"}, {"darwin", "arm64"}, {"linux", "amd64"},
	{"linux", "arm64"}, {"windows", "amd64"}, {"windows", "arm64"},
}

type entry struct {
	name string
	mode os.FileMode
	data []byte
}

// ZIP's earliest DOS timestamp is representable identically on every host.
var archiveTime = time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)

func writeArchive(out io.Writer, entries []entry) error {
	archive := zip.NewWriter(out)
	for _, e := range entries {
		header := &zip.FileHeader{Name: e.name, Method: zip.Deflate, Modified: archiveTime}
		header.SetMode(e.mode)
		file, err := archive.CreateHeader(header)
		if err != nil {
			return err
		}
		if _, err := file.Write(e.data); err != nil {
			return err
		}
	}
	return archive.Close()
}

func packageZip(path string, entries []entry) (string, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	writeErr := writeArchive(io.MultiWriter(file, hash), entries)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x  %s\n", hash.Sum(nil), filepath.Base(path)), nil
}

type compiler func(ctx context.Context, root, out, goos, arch, version string) error

func build(ctx context.Context, root, out, goos, arch, version string) error {
	goBin := "go"
	if runtime.GOOS == "windows" {
		goBin += ".exe"
	}
	cmd := exec.CommandContext(ctx, filepath.Join(runtime.GOROOT(), "bin", goBin),
		"build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w -buildid= -X main.version="+version,
		"-o", out, "./cmd/queueweave")
	cmd.Dir = root
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	cmd.Env = append(os.Environ(),
		"GOOS="+goos, "GOARCH="+arch, "CGO_ENABLED=0", "GOFLAGS=", "GOENV=off",
		"GOROOT="+runtime.GOROOT(), "GOTOOLCHAIN=local", "GOEXPERIMENT=", "GOWORK=off",
		"GOAMD64=v1", "GOARM64=v8.0", "GOFIPS140=off", "GODEBUG=", "GOPROXY=off")
	return cmd.Run()
}

func assemble(ctx context.Context, root, dest, version string, compile compiler) error {
	if len(version) > 64 || !stableVersion.MatchString(version) {
		return errors.New("version must be a stable vMAJOR.MINOR.PATCH tag, e.g. v0.1.0")
	}
	dest, err := filepath.Abs(dest)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(dest); err == nil {
		return fmt.Errorf("output directory already exists: %s", dest)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	common := []entry{{"USAGE.md", 0644, bytes.ReplaceAll(usage, []byte("\r\n"), []byte("\n"))}}
	license, err := os.ReadFile(filepath.Join(runtime.GOROOT(), "LICENSE"))
	if err != nil {
		return err
	}
	common = append(common, entry{"GO-LICENSE.txt", 0644, bytes.ReplaceAll(license, []byte("\r\n"), []byte("\n"))})
	for _, sample := range []struct{ src, name string }{{"two-tickets.json", "sample.json"}, {"two-tickets.csv", "two-tickets.csv"}} {
		data, err := os.ReadFile(filepath.Join(root, "examples", sample.src))
		if err != nil {
			return err
		}
		common = append(common, entry{sample.name, 0644, bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))})
	}
	parent := filepath.Dir(dest)
	if err := os.MkdirAll(parent, 0755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(parent, ".queueweave-release-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	binaryPath := filepath.Join(stage, "binary")
	var sums strings.Builder
	for _, p := range platforms {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := compile(ctx, root, binaryPath, p.os, p.arch, version); err != nil {
			return fmt.Errorf("build %s/%s: %w", p.os, p.arch, err)
		}
		binary, err := os.ReadFile(binaryPath)
		if err != nil {
			return err
		}
		exe := "queueweave"
		if p.os == "windows" {
			exe += ".exe"
		}
		name := fmt.Sprintf("queueweave_%s_%s_%s.zip", version, p.os, p.arch)
		line, err := packageZip(filepath.Join(stage, name), append([]entry{{exe, 0755, binary}}, common...))
		if err != nil {
			return err
		}
		sums.WriteString(line)
	}
	if err := os.Remove(binaryPath); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(stage, "SHA256SUMS"), []byte(sums.String()), 0644); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(stage, dest)
}

func main() {
	version := flag.String("version", "", "stable release tag (required, e.g. v0.1.0)")
	dest := flag.String("out", "dist", "new directory for ZIPs and SHA256SUMS")
	check := flag.String("verify", "", "verify an existing release directory and run this host's packaged CLI")
	flag.Parse()
	if flag.NArg() != 0 || *dest == "" {
		flag.Usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if *check != "" {
		if err := verify(ctx, *check, *version); err != nil {
			fmt.Fprintln(os.Stderr, "verify:", err)
			os.Exit(1)
		}
		return
	}
	if err := assemble(ctx, ".", *dest, *version, build); err != nil {
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
	fmt.Printf("Wrote %d archives and SHA256SUMS to %s\n", len(platforms), *dest)
}
