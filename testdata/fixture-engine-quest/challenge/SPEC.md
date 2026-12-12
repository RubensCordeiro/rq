# Fixture Engine

Make the `hello` service run from the Compose file in `challenge/starter/`, then make its image small, fast to rebuild and clean.

The service is a small program that answers `GET /` with `hello`. The folder `app/` holds the program and a notes file. `deps.txt` lists the packages the image needs.

## Stage 1: It runs

The team needs the hello service to run from one Compose file.

- `S1.R1`: `docker compose up` starts the service `hello` from `challenge/starter/compose.yml`.
- `S1.R2`: `GET /` on the service answers 200 and `hello`.
- `S1.R3`: the answer carries the header `X-Hello` with the value `engine`.

## Stage 2: It is lean and safe

The image must be small, run as an ordinary user and say what it is.

- `S2.R1`: the image does not run as root.
- `S2.R2`: the image is under 20 MB.
- `S2.R3`: the image has the label `org.opencontainers.image.title`.

## Stage 3: It rebuilds fast

After a small change to the program the build must reuse the earlier layers.

- `S3.R1`: after one line is added to `app/notes.txt`, the build reuses every layer before the one that copies `app/`.

## Stage 4: It passes a scan

The image must carry no fixable critical or high problems.

- `S4.R1`: the scan of the image reports no fixable critical or high finding.
