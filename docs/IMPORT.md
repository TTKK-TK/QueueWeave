# Job CSV and outcome CSV

`queue.ReadJobsCSV(reader)` returns jobs in source order. The input is UTF-8 with an optional byte-order mark (BOM). A header-only table represents zero jobs. Both LF and CRLF inputs work. Fields containing commas, double quotes or line breaks use standard CSV quoting.

```csv
id,arrival_ms,service_ms,priority,patience_ms,deadline_ms
A,0,4,0,,
B,1,3,-2,,
C,2,5,,7,
D,7,1,,,11
```

| Column | Meaning |
| --- | --- |
| `id` | Required unique, nonblank ID, up to 256 UTF-8 bytes. ID whitespace is preserved. |
| `arrival_ms`, `service_ms` | Required non-negative decimal integers in milliseconds. Zero is valid. |
| `priority` | Optional integer from −1,000,000,000 to 1,000,000,000; an empty field means 0. |
| `patience_ms` | Optional waiting duration in milliseconds. Empty means no patience limit. |
| `deadline_ms` | Optional absolute deadline in milliseconds, at or after arrival. |

Columns may appear in any order. Optional columns may be left out entirely. Header names ignore surrounding whitespace and ASCII case. Unknown, repeated and missing required columns are errors. Each data row must have the same number of fields as its header. The two waiting-limit fields are mutually exclusive in each row. All times use the engine's 365-day ceiling. For FIFO, rows with the same arrival retain their ordering in the file.

The importer accepts at most 8 MiB and 100,000 jobs. Each logical CSV record, including any skipped blank lines before it, is limited to 64 KiB. An error returns no partial workload. Diagnostics identify physical lines, including the line on which a malformed numeric field starts in a quoted multiline record.

`queue.WriteOutcomesCSV(writer, result)` writes UTF-8 rows in result order. The columns are `id,status,arrival_ms,service_ms,priority,deadline_ms,start_ms,end_ms,wait_ms,server`. Missing times and unassigned servers are empty cells. Measured zero remains the numeric value 0. Both functions accept streams and leave filesystem and network decisions to the caller.

IDs and status labels that a spreadsheet could evaluate as formulas receive a leading apostrophe in the exported CSV. Numeric values, including negative priorities, are exported as numbers. CSV quoting preserves commas and quotes in text. The outcome CSV contains observed results and has a different schema from an input job table.
