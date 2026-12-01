package queue

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const MaxJobsCSVBytes = 8 * 1024 * 1024
const maxCSVRecord = 64 * 1024

var errLongRecord = errors.New("CSV record exceeds 64 KiB")

// csv.Reader buffers some bytes of the next record. A moving window relative
// to InputOffset bounds even a single highly fragmented quoted record.
type csvWindow struct {
	data []byte
	pos  int
	end  int
}

func (r *csvWindow) Read(p []byte) (int, error) {
	if r.pos == len(r.data) {
		return 0, io.EOF
	}
	if r.pos >= r.end {
		return 0, errLongRecord
	}
	n := copy(p, r.data[r.pos:min(r.end, len(r.data))])
	r.pos += n
	return n, nil
}

// ReadJobsCSV parses one UTF-8 job table, preserving file order for FIFO ties.
// On any error, it returns no partial workload.
func ReadJobsCSV(r io.Reader) ([]Job, error) {
	if r == nil {
		return nil, errors.New("missing CSV input")
	}
	data, err := io.ReadAll(io.LimitReader(r, MaxJobsCSVBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read CSV: %w", err)
	}
	if len(data) > MaxJobsCSVBytes {
		return nil, errors.New("CSV input exceeds 8 MiB")
	}
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	window := &csvWindow{data: data}
	reader := csv.NewReader(window)
	reader.ReuseRecord = true
	read := func() ([]string, error) {
		offset := int(reader.InputOffset())
		window.end = offset + maxCSVRecord + 1
		fields, err := reader.Read()
		if errors.Is(err, errLongRecord) || int(reader.InputOffset())-offset > maxCSVRecord {
			startLine := 1 + bytes.Count(data[:offset], []byte{'\n'})
			return nil, fmt.Errorf("CSV line %d: %w", startLine, errLongRecord)
		}
		if err != nil {
			return nil, err
		}
		for i, field := range fields {
			if !utf8.ValidString(field) {
				line, _ := reader.FieldPos(i)
				return nil, fmt.Errorf("CSV line %d: invalid UTF-8", line)
			}
		}
		return fields, nil
	}

	header, err := read()
	if errors.Is(err, io.EOF) {
		return nil, errors.New("CSV header is missing")
	}
	if err != nil {
		return nil, err
	}
	columns := make(map[string]int)
	for i, field := range header {
		column := strings.ToLower(strings.TrimSpace(field))
		line, _ := reader.FieldPos(i)
		switch column {
		case "id", "arrival_ms", "service_ms", "priority", "patience_ms", "deadline_ms":
		default:
			return nil, fmt.Errorf("CSV line %d: unknown column %q", line, field)
		}
		if _, exists := columns[column]; exists {
			return nil, fmt.Errorf("CSV line %d: duplicate column %q", line, column)
		}
		columns[column] = i
	}
	for _, required := range []string{"id", "arrival_ms", "service_ms"} {
		if _, ok := columns[required]; !ok {
			line, _ := reader.FieldPos(0)
			return nil, fmt.Errorf("CSV line %d: missing required column %q", line, required)
		}
	}

	jobs := make([]Job, 0)
	seen := make(map[string]int)
	for {
		fields, err := read()
		if errors.Is(err, io.EOF) {
			return jobs, nil
		}
		if err != nil {
			return nil, err
		}
		line, _ := reader.FieldPos(0)
		if len(jobs) >= MaxJobs {
			return nil, fmt.Errorf("CSV line %d: job limit %d exceeded", line, MaxJobs)
		}
		value := func(field string) string {
			if i, ok := columns[field]; ok {
				return fields[i]
			}
			return ""
		}
		job := Job{ID: value("id")}
		if strings.TrimSpace(job.ID) == "" || len(job.ID) > 256 {
			return nil, fmt.Errorf("CSV line %d: id must be nonempty and at most 256 bytes", line)
		}
		if first, exists := seen[job.ID]; exists {
			return nil, fmt.Errorf("CSV line %d: duplicate id %q (first seen on line %d)", line, job.ID, first)
		}
		seen[job.ID] = line
		for _, name := range []string{"arrival_ms", "service_ms", "priority", "patience_ms", "deadline_ms"} {
			raw := strings.TrimSpace(value(name))
			if raw == "" && name != "arrival_ms" && name != "service_ms" {
				continue
			}
			low, high := int64(0), MaxHorizonMS
			if name == "priority" {
				low, high = -1_000_000_000, 1_000_000_000
			} else if name == "deadline_ms" {
				low = job.ArrivalMS
			}
			number, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || number < low || number > high {
				at, _ := reader.FieldPos(columns[name])
				return nil, fmt.Errorf("CSV line %d: %s must be a decimal integer in [%d,%d]", at, name, low, high)
			}
			switch name {
			case "arrival_ms":
				job.ArrivalMS = number
			case "service_ms":
				job.ServiceMS = number
			case "priority":
				job.Priority = int(number)
			case "patience_ms":
				job.PatienceMS = &number
			case "deadline_ms":
				job.DeadlineMS = &number
			}
		}
		if job.PatienceMS != nil && job.DeadlineMS != nil {
			return nil, fmt.Errorf("CSV line %d: supply either patience_ms or deadline_ms", line)
		}
		jobs = append(jobs, job)
	}
}

func csvText(s string) string {
	trimmed := strings.TrimLeftFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || r == '\ufeff' })
	if strings.HasPrefix(s, "\t") || strings.HasPrefix(s, "\r") || strings.HasPrefix(s, "\n") ||
		(strings.IndexAny(trimmed, "=+-@＝＋－＠") == 0) {
		return "'" + s
	}
	return s
}

func csvTime(v *int64) string {
	if v == nil {
		return ""
	}
	return strconv.FormatInt(*v, 10)
}

// WriteOutcomesCSV writes UTF-8 outcome rows in result order. Nullable times
// and server IDs remain blank; measured zeros and negative priorities are numeric.
func WriteOutcomesCSV(w io.Writer, result Result) error {
	if w == nil {
		return errors.New("missing CSV output writer")
	}
	writer := csv.NewWriter(w)
	if err := writer.Write([]string{"id", "status", "arrival_ms", "service_ms", "priority", "deadline_ms", "start_ms", "end_ms", "wait_ms", "server"}); err != nil {
		return err
	}
	for _, row := range result.Outcomes {
		server := ""
		if row.Server != nil {
			server = strconv.Itoa(*row.Server)
		}
		err := writer.Write([]string{csvText(row.ID), csvText(row.Status),
			strconv.FormatInt(row.ArrivalMS, 10), strconv.FormatInt(row.ServiceMS, 10),
			strconv.Itoa(row.Priority), csvTime(row.DeadlineMS), csvTime(row.StartMS),
			csvTime(row.EndMS), csvTime(row.WaitMS), server})
		if err != nil {
			return err
		}
	}
	writer.Flush()
	return writer.Error()
}
