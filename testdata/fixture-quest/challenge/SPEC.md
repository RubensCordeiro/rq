# Hello Counter

Build a small web app that counts hits.

The app listens on port 8000.

| Request | Answer |
|---|---|
| `GET /health` | 200 and the text `ok` |
| `GET /count` | 200 and JSON like `{"count": 0}` |
| `POST /hit` | 200 and JSON like `{"count": 1}`. Adds 1 to the count |

## Stage 1: It runs

- `S1.R1`: `GET /health` answers 200.
- `S1.R2`: `GET /count` answers 200 with an integer `count`.

## Stage 2: It counts

- `S2.R1`: `POST /hit` answers 200.
- `S2.R2`: three more hits raise `count` by exactly 3.
