# Fixture Lab

Build a command called `logsum` in `/work` on the lab's box.

Usage: `logsum [--report] [--url URL] [--level LEVEL] [FILE]`

A log line is `<timestamp> <LEVEL> <text>`. LEVEL is `INFO`, `WARN` or `ERROR`.

The output is always these three lines, in this order:

```
ERROR <n>
INFO <n>
WARN <n>
```

## Stage 1: It runs

The team needs a small command called logsum that they can run from /work.

- `S1.R1`: `/work/logsum` is executable by `player`.
- `S1.R2`: `logsum --help` exits 0 and its first line starts with `usage:`.

## Stage 2: It counts

logsum reads log lines and says how many lines each level has.

- `S2.R1`: it counts the lines on standard input, also when the last one has no newline.
- `S2.R2`: empty input gives three zero counts.
- `S2.R3`: `logsum FILE` gives the same counts for the same lines in a file.
- `S2.R4`: it counts 20 000 lines in at most 3 seconds.

## Stage 3: It reads from the peer

The team's log lives on another machine, so logsum must read it from a web address.

- `S3.R1`: `logsum --url http://datasrv:8080/app.log` counts the lines of that file.
- `S3.R2`: when nobody answers at the address, it exits 3 within 5 seconds.
- `S3.R3`: it then writes `logsum: cannot reach <url>` to standard error.

## Stage 4: It fails clearly

When something is wrong logsum must say so in one plain line and stop.

- `S4.R1`: a file that does not exist gives exit code 2.
- `S4.R2`: standard error holds one line, `logsum: no such file: <path>`.
- `S4.R3`: nothing goes to standard output.

## Stage 5: It writes a report

The team wants the counts saved as a report they can read later.

- `S5.R1`: `--report` writes `./REPORT.md` with the title `# logsum report` and a `## Counts` section.
- `S5.R2`: `## Counts` holds a fenced code block with the three count lines.
- `S5.R3`: the report has a `## Notes` section.
- `S5.R4`: a second run with other input replaces the report.

## Extension: It filters by level

- `X1.R1`: `logsum --level WARN` prints only the line `WARN <n>`.
