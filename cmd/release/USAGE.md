# QueueWeave · portable queue simulator

Extract every file into a folder. Open a terminal in that folder. Go, Python and
a network connection are optional for running the simulator.

## Windows PowerShell

```powershell
.\queueweave.exe --version
.\queueweave.exe simulate --input sample.json
```

## macOS and Linux

```sh
./queueweave --version
./queueweave simulate --input sample.json
```

If your ZIP extractor cleared the executable bit, run `chmod +x ./queueweave`.

## Try another counter

The sample has two tickets that arrive together. Each needs 1,000 milliseconds.
With one counter the simulation reports `served: 2` and `mean_wait_ms: 500`.
Open `sample.json` in a text editor, change `"servers": 1` to `"servers": 2`,
save it, and run the same command. The mean wait becomes zero.

## Use a CSV

`two-tickets.csv` contains the same arrival and service records. To inspect the
scenario produced by the importer, run:

```sh
./queueweave import-csv --input two-tickets.csv --horizon-ms 10000
```

On Windows use `.\queueweave.exe` as the command name. Run the executable with
`--help` to list the other commands. Each invocation reads local input and writes
its results to the terminal.
