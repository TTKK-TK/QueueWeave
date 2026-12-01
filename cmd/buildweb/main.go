// Build the browser module and copy the matching Go runtime under its upstream license.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

func build() error {
	if _, err := os.Stat("go.mod"); err != nil {
		return fmt.Errorf("run from the QueueWeave repository root: %w", err)
	}
	if err := os.MkdirAll(filepath.Join("web", "go"), 0755); err != nil {
		return err
	}
	bin := "go"
	if runtime.GOOS == "windows" {
		bin = "go.exe"
	}
	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", bin), "build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w -buildid=", "-o", filepath.Join("web", "queueweave.wasm"), "./cmd/wasm")
	cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm", "CGO_ENABLED=0")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return err
	}
	for name, source := range map[string]string{"wasm_exec.js": filepath.Join(runtime.GOROOT(), "lib", "wasm", "wasm_exec.js"), "LICENSE": filepath.Join(runtime.GOROOT(), "LICENSE")} {
		data, err := os.ReadFile(source)
		if err != nil {
			return err
		}
		if err = os.WriteFile(filepath.Join("web", "go", name), data, 0644); err != nil {
			return err
		}
	}
	return nil
}
func main() {
	if err := build(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
