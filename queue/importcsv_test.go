package queue

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"testing"
)

func TestReadJobsCSVOrderBOMQuotesAndEmptyOptions(t *testing.T) {
	data := "\ufeff\"SERVICE_MS\",id,deadline_ms,arrival_ms,priority,patience_ms\r\n" +
		"0,\"Ada, \"\"A\"\"\",0,0,-3,\r\n" +
		"2,\"分组\r\n乙\",,1,,0\r\n" +
		"4,last,,5,,\r\n"
	jobs, err := ReadJobsCSV(strings.NewReader(data))
	if err != nil || len(jobs) != 3 {
		t.Fatalf("jobs=%+v err=%v", jobs, err)
	}
	if jobs[0].ID != `Ada, "A"` || jobs[0].DeadlineMS == nil || *jobs[0].DeadlineMS != 0 || jobs[0].Priority != -3 {
		t.Fatalf("first row: %+v", jobs[0])
	}
	if jobs[1].ID != "分组\n乙" || jobs[1].PatienceMS == nil || *jobs[1].PatienceMS != 0 || jobs[1].Priority != 0 {
		t.Fatalf("second row: %+v", jobs[1])
	}
	if jobs[2].ArrivalMS != 5 || jobs[2].ServiceMS != 4 || jobs[2].PatienceMS != nil || jobs[2].DeadlineMS != nil {
		t.Fatalf("last row: %+v", jobs[2])
	}
	if err := Validate(Scenario{HorizonMS: 8, Servers: 1, Policy: PolicyFIFO, Jobs: jobs}); err != nil {
		t.Fatal(err)
	}
}

func TestReadJobsCSVBoundariesAndHeaderOnly(t *testing.T) {
	jobs, err := ReadJobsCSV(strings.NewReader("id,arrival_ms,service_ms\n\n"))
	if err != nil || jobs == nil || len(jobs) != 0 {
		t.Fatalf("jobs=%v err=%v", jobs, err)
	}
	data := fmt.Sprintf("id,arrival_ms,service_ms,priority\nA,%d,0,-1000000000\nB,0,%d,1000000000", MaxHorizonMS, MaxHorizonMS)
	if _, err := ReadJobsCSV(strings.NewReader(data)); err != nil {
		t.Fatal(err)
	}
}

func TestReadJobsCSVDiagnosticsWithPhysicalLines(t *testing.T) {
	head := "id,arrival_ms,service_ms\n"
	items := []struct{ input, cause string }{
		{"", "header is missing"},
		{"id,service_ms\n", "line 1: missing required column"},
		{"id,ID,arrival_ms,service_ms\n", "line 1: duplicate column"},
		{"id,arrival_ms,service_ms,extra\n", "line 1: unknown column"},
		{head + "a,0\n", "line 2"},
		{head + ",0,1\n", "line 2: id"},
		{head + "a,0,\n", "line 2: service_ms"},
		{head + "a,-1,1\n", "line 2: arrival_ms"},
		{head + "a,0,1.5\n", "line 2: service_ms"},
		{head + "a,1e2,1\n", "line 2: arrival_ms"},
		{head + "a,0,9223372036854775808\n", "line 2: service_ms"},
		{head + "a,0,1\n\"line\ntwo\",1,x\n", "line 4: service_ms"},
		{head + "\n\"a\nb\",0,1\n\n\"a\nb\",1,1\n", "line 6: duplicate id"},
		{head + "a,0,1\n" + string([]byte{0xff}) + ",2,3", "line 3: invalid UTF-8"},
		{head + "x,0,\"unterminated", "line 2"},
		{head + strings.Repeat("X", 257) + ",0,0", "at most 256 bytes"},
		{"id,arrival_ms,service_ms,priority\na,0,1,1000000001", "line 2: priority"},
		{"deadline_ms,id,service_ms,arrival_ms\n4,a,0,5", "line 2: deadline_ms"},
		{"patience_ms,id,service_ms,arrival_ms,deadline_ms\n0,a,0,0,0", "line 2: supply either"},
	}
	for _, tc := range items {
		jobs, err := ReadJobsCSV(strings.NewReader(tc.input))
		if jobs != nil || err == nil || !strings.Contains(err.Error(), tc.cause) {
			t.Errorf("%q: wanted %q, got jobs=%v err=%v", tc.input, tc.cause, jobs, err)
		}
	}
}

func TestReadJobsCSVLimits(t *testing.T) {
	if _, err := ReadJobsCSV(bytes.NewReader(make([]byte, MaxJobsCSVBytes+1))); err == nil || !strings.Contains(err.Error(), "8 MiB") {
		t.Fatalf("byte limit: %v", err)
	}
	head := "id,arrival_ms,service_ms\n"
	if _, err := ReadJobsCSV(strings.NewReader(head + strings.Repeat(",", maxCSVRecord+1))); err == nil || !strings.Contains(err.Error(), "64 KiB") {
		t.Fatalf("record limit: %v", err)
	}
	var data strings.Builder
	data.WriteString(head)
	for i := 0; i <= MaxJobs; i++ {
		data.WriteString(strconv.Itoa(i))
		data.WriteString(",0,1\n")
	}
	jobs, err := ReadJobsCSV(strings.NewReader(data.String()))
	if jobs != nil || err == nil || !strings.Contains(err.Error(), fmt.Sprintf("line %d: job limit", MaxJobs+2)) {
		t.Fatalf("job limit: %v", err)
	}
}

type csvIOFailure struct{}

func (csvIOFailure) Read([]byte) (int, error)  { return 0, io.ErrUnexpectedEOF }
func (csvIOFailure) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestCSVInputAndOutputErrors(t *testing.T) {
	if _, err := ReadJobsCSV(csvIOFailure{}); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("read failure = %v", err)
	}
	if err := WriteOutcomesCSV(csvIOFailure{}, Result{}); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("write failure = %v", err)
	}
}

func TestWriteOutcomesCSVProtectsSpreadsheetTextAndKeepsNullVsZero(t *testing.T) {
	zero := int64(0)
	server := 1
	res := Result{Outcomes: []Outcome{
		{ID: " \t=SUM(1,2)\"", Status: "served", Priority: -2, StartMS: &zero, EndMS: &zero, WaitMS: &zero, Server: &server},
		{ID: "＠test", Status: "+unsafe"},
		{ID: "\tplain", Status: "waiting"},
		{ID: "普通-甲", Status: "not_arrived"},
	}}
	var output bytes.Buffer
	if err := WriteOutcomesCSV(&output, res); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&output).ReadAll()
	if err != nil || len(rows) != 5 {
		t.Fatalf("rows=%v err=%v", rows, err)
	}
	if rows[1][0] != "' \t=SUM(1,2)\"" || rows[1][4] != "-2" || rows[1][6] != "0" || rows[1][9] != "1" {
		t.Fatalf("first row: %q", rows[1])
	}
	if rows[2][0] != "'＠test" || rows[2][1] != "'+unsafe" || rows[2][6] != "" || rows[2][9] != "" ||
		rows[3][0] != "'\tplain" || rows[4][0] != "普通-甲" {
		t.Fatalf("remaining rows: %q", rows[2:])
	}
}
