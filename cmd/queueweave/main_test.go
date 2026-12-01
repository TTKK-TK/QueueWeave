package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestVersionAndHelp(t *testing.T) {
	for _, tc := range []struct {
		args     []string
		code     int
		contains string
	}{
		{[]string{"--version"}, 0, "queueweave " + version + "\n"},
		{[]string{"--version", "extra"}, 2, "--version does not take arguments"},
		{[]string{"--help"}, 0, "queueweave --version"},
	} {
		var out, errOut bytes.Buffer
		code := run(context.Background(), tc.args, strings.NewReader(""), &out, &errOut)
		if code != tc.code || !strings.Contains(out.String()+errOut.String(), tc.contains) {
			t.Fatalf("%v: code %d, stdout %q stderr %q", tc.args, code, out.String(), errOut.String())
		}
	}
}
