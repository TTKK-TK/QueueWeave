package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func fixture(root string) compiler {
	return func(ctx context.Context, dir, out, osName, arch, version string) error {
		if dir != root {
			return errors.New("wrong module")
		}
		return os.WriteFile(out, []byte(osName+"/"+arch+" "+version), 0644)
	}
}

func fixtureRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "examples"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"two-tickets.csv", "two-tickets.json"} {
		if err := os.WriteFile(filepath.Join(root, "examples", name), []byte(name+"\r\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestReproducibleReleaseContentsAndDigests(t *testing.T) {
	root := fixtureRoot(t)
	a := filepath.Join(root, "first")
	b := filepath.Join(root, "second")
	for _, out := range []string{a, b} {
		if err := assemble(context.Background(), root, out, "v1.2.3", fixture(root)); err != nil {
			t.Fatal(err)
		}
		if err := verifySums(out, "v1.2.3"); err != nil {
			t.Fatal(err)
		}
	}
	var sums strings.Builder
	for _, osName := range []string{"darwin", "linux", "windows"} {
		for _, arch := range []string{"amd64", "arm64"} {
			name := "queueweave_v1.2.3_" + osName + "_" + arch + ".zip"
			first := read(t, filepath.Join(a, name))
			if !bytes.Equal(first, read(t, filepath.Join(b, name))) {
				t.Fatal("different bytes", name)
			}
			fmt.Fprintf(&sums, "%x  %s\n", sha256.Sum256(first), name)
			exe := "queueweave"
			if osName == "windows" {
				exe += ".exe"
			}
			z, err := zip.NewReader(bytes.NewReader(first), int64(len(first)))
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, f := range z.File {
				names = append(names, f.Name)
				if !f.Modified.Equal(archiveTime) {
					t.Fatal("unfixed ZIP timestamp", f.Modified)
				}
			}
			if !reflect.DeepEqual(names, []string{exe, "USAGE.md", "GO-LICENSE.txt", "sample.json", "two-tickets.csv"}) {
				t.Fatal("archive entry order", names)
			}
			extracted := t.TempDir()
			if err := unpackNative(filepath.Join(a, name), extracted, exe); err != nil {
				t.Fatal(err)
			}
			if string(read(t, filepath.Join(extracted, exe))) != osName+"/"+arch+" v1.2.3" ||
				string(read(t, filepath.Join(extracted, "sample.json"))) != "two-tickets.json\n" {
				t.Fatal("incorrect target or line endings", name)
			}
		}
	}
	if string(read(t, filepath.Join(a, "SHA256SUMS"))) != sums.String() {
		t.Fatal("manifest mismatch")
	}
	if err := os.WriteFile(filepath.Join(a, "queueweave_v1.2.3_linux_arm64.zip"), []byte("changed"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := verifySums(a, "v1.2.3"); err == nil {
		t.Fatal("accepted changed archive")
	}
}

func TestInterruptedAndFailedBuildsLeaveNoPartialDestination(t *testing.T) {
	root := fixtureRoot(t)
	out := filepath.Join(root, "out")
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	build := func(ctx context.Context, dir, path, osName, arch, version string) error {
		calls++
		if calls == 2 {
			cancel()
		}
		return fixture(root)(ctx, dir, path, osName, arch, version)
	}
	if err := assemble(ctx, root, out, "v0.1.0", build); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	failure := errors.New("compiler error")
	broken := func(context.Context, string, string, string, string, string) error { return failure }
	if err := assemble(context.Background(), root, out, "v0.1.0", broken); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 || entries[0].Name() != "examples" {
		t.Fatal("partial output left behind", entries, err)
	}
}

func TestExistingDestinationAndMalformedVersion(t *testing.T) {
	root := fixtureRoot(t)
	for _, version := range []string{"latest", "1.0.0", "v00.1.2", "v1.0.0-beta", "v1.0.0\n", "v1.0.0/../../x"} {
		if err := assemble(context.Background(), root, filepath.Join(root, "new"), version, nil); err == nil {
			t.Fatal("accepted", version)
		}
	}
	if err := assemble(context.Background(), root, root, "v1.0.0", nil); err == nil {
		t.Fatal("existing output should remain intact")
	}
}

func TestUnpackRejectsUnexpectedNamesAndDuplicateEntries(t *testing.T) {
	for _, extra := range []string{"../outside", "/absolute", "queueweave", "unknown.txt"} {
		dir := t.TempDir()
		path := filepath.Join(dir, "bad.zip")
		entries := []entry{{"queueweave", 0755, []byte("ok")}, {extra, 0644, []byte("bad")}}
		if _, err := packageZip(path, entries); err != nil {
			t.Fatal(err)
		}
		if err := unpackNative(path, dir, "queueweave"); err == nil {
			t.Fatal("unpacked unexpected file", extra)
		}
	}
}
