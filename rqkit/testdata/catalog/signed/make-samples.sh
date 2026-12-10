#!/usr/bin/env bash
set -euo pipefail

minisign=${MINISIGN:-minisign}
here=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

catalog() {
  cat <<EOF
{
  "schema": 1,
  "sequence": $1,
  "generated_at": "2026-12-10T09:00:00Z",
  "rq_min_version": "0.1.0",
  "kits_base_url": "files/",
  "entries": [
    {
      "slug": "fixture/hello-counter",
      "kind": "quest",
      "challenge_version": "1.0.0",
      "kits": {
        "python-fastapi": {
          "sha256": "9f2c1b7a6e0d4c3b8a5f19e2d7c6b4a3f0e8d1c2b5a7968f4e3d2c1b0a9f8e7d",
          "size": 48213,
          "unpacked_bytes": 190442
        }
      },
      "images": [
        {
          "role": "tester",
          "ref": "127.0.0.1:5000/rq-fixture-hello-counter-tester@sha256:1111111111111111111111111111111111111111111111111111111111111111"
        }
      ]
    }
  ]
}
EOF
}

sign() {
  "$minisign" -S -s "$1" -m "$2" -x "$3" -t "$4" >/dev/null
}

"$minisign" -G -E -W -p "$work/test.pub" -s "$work/test.key" >/dev/null
"$minisign" -G -E -W -p "$work/other.pub" -s "$work/other.key" >/dev/null
"$minisign" -G -W -p "$work/slh-dsa.pub" -s "$work/slh-dsa.key" >/dev/null
cp "$work/test.pub" "$work/other.pub" "$work/slh-dsa.pub" "$here/"

rm -rf "$here/bad"
mkdir -p "$here/bad"
bad=$here/bad

catalog 7 >"$here/catalog.json"
sign "$work/test.key" "$here/catalog.json" "$here/catalog.json.minisig" "roadmap-quest catalog sequence=7"

sed 's/hello-counter"/hello-countes"/' "$here/catalog.json" >"$bad/flipped-byte.json"
cp "$here/catalog.json.minisig" "$bad/flipped-byte.json.minisig"

catalog 8 >"$bad/old-signature.json"
cp "$here/catalog.json.minisig" "$bad/old-signature.json.minisig"

cp "$here/catalog.json" "$bad/other-key.json"
sign "$work/other.key" "$bad/other-key.json" "$bad/other-key.json.minisig" "roadmap-quest catalog sequence=7"

cp "$here/catalog.json" "$bad/wrong-comment.json"
sign "$work/test.key" "$bad/wrong-comment.json" "$bad/wrong-comment.json.minisig" "roadmap-quest catalog seq=7"

cp "$here/catalog.json" "$bad/comment-not-number.json"
sign "$work/test.key" "$bad/comment-not-number.json" "$bad/comment-not-number.json.minisig" "roadmap-quest catalog sequence=seven"

cp "$here/catalog.json" "$bad/sequence-mismatch.json"
sign "$work/test.key" "$bad/sequence-mismatch.json" "$bad/sequence-mismatch.json.minisig" "roadmap-quest catalog sequence=8"

sed 's/-tester@sha256:[0-9a-f]*"/-tester:1.0.0"/' "$here/catalog.json" >"$bad/schema-invalid.json"
sign "$work/test.key" "$bad/schema-invalid.json" "$bad/schema-invalid.json.minisig" "roadmap-quest catalog sequence=7"

"$minisign" -Vm "$here/catalog.json" -p "$here/test.pub"
