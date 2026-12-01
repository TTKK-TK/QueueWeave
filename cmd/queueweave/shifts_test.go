package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/TTKK-TK/QueueWeave/queue"
)

func TestShiftsCLI(t *testing.T) {
	var out, stderr bytes.Buffer
	code := run(context.Background(), []string{"shifts", "--compact", "--input", "../../examples/shifts.json"}, strings.NewReader(""), &out, &stderr)
	if code != 0 || stderr.Len() != 0 {
		t.Fatalf("exit %d error %q", code, stderr.String())
	}
	var result queue.ShiftResult
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Totals != (queue.DeskTime{ScheduledMS: 6840000, DrainingMS: 1020000, BusyMS: 7860000, QueueAreaMS: 7320000}) || len(result.Result.Outcomes) != 13 || len(result.Periods) != 4 {
		t.Fatal(result.Totals)
	}
	for _, bad := range []string{`[{}]`, `[{"at_ms":0}]`, `[{"open":0}]`, `[{"at_ms":null,"open":1}]`, `[{"at_ms":0,"open":1,"closed":2}]`} {
		out.Reset()
		stderr.Reset()
		source := `{"scenario":{"servers":2,"horizon_ms":4,"jobs":[]},"shifts":` + bad + "}"
		code = run(context.Background(), []string{"shifts"}, strings.NewReader(source), &out, &stderr)
		if code != 2 || out.Len() != 0 || stderr.Len() == 0 {
			t.Fatal(bad, code, out.String(), stderr.String())
		}
	}
}
